package puna

import (
	"container/list"
	"context"
	"fmt"
	"iter"
	"runtime"
	"sync"
	"time"

	"github.com/rivory/cria"
)

// PoolConfig configures a Pool. The zero value gives a single worker.
type PoolConfig struct {
	// Size is the number of concurrent generations (workers). Each worker owns a native
	// context and its KV cache, so memory grows with Size. 0 = 1.
	Size int
	// ContextSize is the window of each worker in tokens; 0 = min(model training context, 4096).
	ContextSize int
	// QueueSize is how many requests may wait for a free worker before ErrQueueFull.
	// 0 = 2*Size; negative = no waiting (fail immediately when all workers are busy).
	QueueSize int
	// Threads per worker; 0 = max(1, NumCPU/Size) so workers do not oversubscribe the CPU.
	Threads int

	// Chat settings used by Pool.Chat: see ChatConfig.
	Template     string
	TemplateFunc func(msgs []Message) (string, error)
	Window       WindowPolicy
}

// PoolStats is a snapshot of a Pool.
type PoolStats struct {
	Size    int // workers
	Busy    int // workers currently generating
	Waiting int // requests queued for a worker
}

// Pool serves many independent requests from one Model with a bounded number of concurrent
// generations. It is meant for backends: requests are stateless (a prompt, or a full message
// list), queued fairly (FIFO) when all workers are busy, and cancelled through their context.
// A free worker is chosen by longest shared prompt prefix, so repeated system prompts reuse
// the KV cache. Safe for concurrent use.
type Pool struct {
	model *Model
	spec  promptSpec
	nCtx  int
	queue int // max waiters; <0 = none

	mu      sync.Mutex
	closed  bool
	idle    []*engine
	all     []*engine
	waiters list.List // of *waiter, FIFO
	busy    int
	wg      sync.WaitGroup // in-flight requests
}

type waiter struct {
	ch chan *engine // buffered(1): a released worker is handed over directly
}

// NewPool creates a Pool of cfg.Size workers on the model. Close it when done (closing the
// model also closes its pools).
func (m *Model) NewPool(cfg PoolConfig) (*Pool, error) {
	size := max(cfg.Size, 1)
	n := cfg.ContextSize
	if n <= 0 {
		n = min(m.m.NCtxTrain(), defaultCtx)
	}
	threads := cfg.Threads
	if threads <= 0 {
		threads = max(1, runtime.NumCPU()/size)
	}
	q := cfg.QueueSize
	if q == 0 {
		q = 2 * size
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, ErrClosed
	}
	p := &Pool{model: m, nCtx: n, queue: q,
		spec: promptSpec{cfg.Template, cfg.TemplateFunc, cfg.Window}}
	for range size {
		e, err := newEngine(m, n, threads)
		if err != nil {
			for _, w := range p.all {
				w.close()
			}
			return nil, fmt.Errorf("puna: new pool: %w", err)
		}
		p.all = append(p.all, e)
		p.idle = append(p.idle, e)
	}
	m.open[p] = struct{}{}
	return p, nil
}

func (*Pool) isModelResource() {}

// Stats returns a snapshot of the pool.
func (p *Pool) Stats() PoolStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	return PoolStats{Size: len(p.all), Busy: p.busy, Waiting: p.waiters.Len()}
}

// Generate streams a raw completion of prompt (no template), like Model.Generate but on a
// pool worker.
func (p *Pool) Generate(ctx context.Context, prompt string, opts ...Options) iter.Seq2[Chunk, error] {
	return func(yield func(Chunk, error) bool) {
		if prompt == "" {
			yield(Chunk{}, ErrEmptyPrompt)
			return
		}
		toks, err := p.model.vocab.Tokenize(prompt, p.model.vocab.AddBOS(), true)
		if err != nil {
			yield(Chunk{}, fmt.Errorf("puna: tokenize: %w", err))
			return
		}
		o := firstOptions(opts)
		if len(toks) >= p.nCtx {
			yield(Chunk{}, ErrContextFull)
			return
		}
		p.serve(ctx, toks, o, yield)
	}
}

// Chat streams the assistant reply to a complete message list, formatted with the chat
// template. It keeps no state between calls: send the whole conversation each time (the KV
// cache of a worker still makes shared prefixes cheap). Window applies when it does not fit.
func (p *Pool) Chat(ctx context.Context, msgs []Message, opts ...Options) iter.Seq2[Chunk, error] {
	return func(yield func(Chunk, error) bool) {
		if len(msgs) == 0 {
			yield(Chunk{}, ErrEmptyPrompt)
			return
		}
		o := firstOptions(opts)
		toks, _, err := p.model.fit(p.spec, msgs, o.MaxTokens, p.nCtx)
		if err != nil {
			yield(Chunk{}, err)
			return
		}
		p.serve(ctx, toks, o, yield)
	}
}

func firstOptions(opts []Options) Options {
	if len(opts) > 0 {
		return opts[0]
	}
	return Options{}
}

func (p *Pool) serve(ctx context.Context, toks []cria.Token, o Options, yield func(Chunk, error) bool) {
	queuedAt := time.Now()
	e, err := p.acquire(ctx, toks)
	if err != nil {
		yield(Chunk{}, err)
		return
	}
	defer p.release(e)
	queued := time.Since(queuedAt)
	e.run(ctx, time.Now(), toks, o, func(c Chunk, err error) bool {
		if c.Done {
			c.Usage.Queued = queued
		}
		return yield(c, err)
	})
}

// acquire returns a worker: an idle one with the longest shared prefix, or waits in FIFO order.
func (p *Pool) acquire(ctx context.Context, toks []cria.Token) (*engine, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, ErrClosed
	}
	if len(p.idle) > 0 {
		best, bestN := 0, -1
		for i, e := range p.idle {
			if n := commonPrefix(e.cached, toks); n > bestN {
				best, bestN = i, n
			}
		}
		e := p.idle[best]
		p.idle = append(p.idle[:best], p.idle[best+1:]...)
		p.busy++
		p.wg.Add(1)
		p.mu.Unlock()
		return e, nil
	}
	if p.queue < 0 || p.waiters.Len() >= p.queue {
		p.mu.Unlock()
		return nil, ErrQueueFull
	}
	w := &waiter{ch: make(chan *engine, 1)}
	el := p.waiters.PushBack(w)
	p.mu.Unlock()

	select {
	case e := <-w.ch:
		if e == nil {
			return nil, ErrClosed
		}
		return e, nil
	case <-ctx.Done():
		p.mu.Lock()
		if p.waiters.Remove(el) != nil { // still queued: leave cleanly
			p.mu.Unlock()
			return nil, ctx.Err()
		}
		p.mu.Unlock()
		// A worker was handed over (or the pool closed) at the same moment.
		if e := <-w.ch; e != nil {
			p.release(e)
		}
		return nil, ctx.Err()
	}
}

// release hands the worker to the oldest waiter, or marks it idle.
func (p *Pool) release(e *engine) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.closed {
		if front := p.waiters.Front(); front != nil {
			w := p.waiters.Remove(front).(*waiter)
			w.ch <- e // stays busy; wg count is transferred to the new owner
			return
		}
	}
	p.busy--
	p.idle = append(p.idle, e)
	p.wg.Done()
}

// Close rejects new and queued requests with ErrClosed, waits for requests in flight to
// finish (cancel their contexts to speed this up) and frees the workers.
func (p *Pool) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	for el := p.waiters.Front(); el != nil; el = p.waiters.Front() {
		w := p.waiters.Remove(el).(*waiter)
		w.ch <- nil
	}
	p.mu.Unlock()

	p.wg.Wait()
	p.model.mu.Lock()
	delete(p.model.open, p)
	p.model.mu.Unlock()
	var first error
	for _, e := range p.all {
		if err := e.close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func commonPrefix(a, b []cria.Token) int {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	return n
}
