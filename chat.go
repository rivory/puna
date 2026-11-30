package puna

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"iter"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/rivory/cria"
)

const defaultCtx = 4096

// Chat is one conversation. It owns a cria context; concurrent use returns ErrBusy.
type Chat struct {
	model  *Model
	cfg    ChatConfig
	ctx    *cria.Context
	batch  *cria.Batch
	mem    *cria.Memory
	nCtx   int
	msgs   []Message
	cached []cria.Token // tokens currently in the KV cache (sequence 0)

	mu     sync.Mutex
	busy   bool
	closed bool
}

// NewChat creates a conversation on the model.
func (m *Model) NewChat(cfg ChatConfig) (*Chat, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, ErrClosed
	}
	n := cfg.ContextSize
	if n <= 0 {
		n = min(m.m.NCtxTrain(), defaultCtx)
	}
	p := cria.DefaultContextParams()
	p.NCtx = uint32(n)
	if cfg.Threads > 0 {
		p.NThreads, p.NThreadsBatch = int32(cfg.Threads), int32(cfg.Threads)
	}
	cctx, err := cria.NewContext(m.m, p)
	if err != nil {
		return nil, fmt.Errorf("puna: new chat: %w", err)
	}
	b, err := cria.NewBatch(cctx)
	if err != nil {
		cctx.Close()
		return nil, fmt.Errorf("puna: new chat: %w", err)
	}
	mem, err := cctx.Memory()
	if err != nil {
		b.Close()
		cctx.Close()
		return nil, fmt.Errorf("puna: new chat: %w", err)
	}
	c := &Chat{model: m, cfg: cfg, ctx: cctx, batch: b, mem: mem, nCtx: int(cctx.NCtx())}
	if cfg.System != "" {
		c.msgs = append(c.msgs, System(cfg.System))
	}
	m.chats[c] = struct{}{}
	return c, nil
}

// Messages returns a copy of the transcript.
func (c *Chat) Messages() []Message {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]Message(nil), c.msgs...)
}

// SaveTranscript writes the transcript as JSON.
func (c *Chat) SaveTranscript(w io.Writer) error {
	return json.NewEncoder(w).Encode(c.Messages())
}

// LoadTranscript replaces the transcript from JSON. The KV cache is rebuilt lazily.
func (c *Chat) LoadTranscript(r io.Reader) error {
	var msgs []Message
	if err := json.NewDecoder(r).Decode(&msgs); err != nil {
		return err
	}
	if err := c.acquire(); err != nil {
		return err
	}
	defer c.release()
	c.msgs = msgs
	return nil
}

func (c *Chat) acquire() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return ErrClosed
	}
	if c.busy {
		return ErrBusy
	}
	c.busy = true
	return nil
}

func (c *Chat) release() {
	c.mu.Lock()
	c.busy = false
	c.mu.Unlock()
}

// Close frees the chat's native resources. It returns ErrBusy if a response is streaming.
func (c *Chat) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	if c.busy {
		c.mu.Unlock()
		return ErrBusy
	}
	c.closed = true
	c.mu.Unlock()
	c.model.mu.Lock()
	delete(c.model.chats, c)
	c.model.mu.Unlock()
	c.batch.Close()
	return c.ctx.Close()
}

// Send appends a user message and streams the assistant reply. The reply is added to the
// transcript when the stream finishes (also on cancellation, with what was generated).
// Stop iterating early to cancel; the partial reply is kept.
func (c *Chat) Send(ctx context.Context, content string, opts ...Options) iter.Seq2[Chunk, error] {
	return func(yield func(Chunk, error) bool) {
		if err := c.acquire(); err != nil {
			yield(Chunk{}, err)
			return
		}
		defer c.release()
		var o Options
		if len(opts) > 0 {
			o = opts[0]
		} else {
			o = c.cfg.Options
		}
		c.generate(ctx, content, o, yield)
	}
}

func (c *Chat) generate(ctx context.Context, content string, o Options, yield func(Chunk, error) bool) {
	start := time.Now()
	if content == "" {
		yield(Chunk{}, ErrEmptyPrompt)
		return
	}
	msgs := append(append([]Message(nil), c.msgs...), User(content))
	toks, msgs, err := c.fit(msgs, o.MaxTokens)
	if err != nil {
		yield(Chunk{}, err)
		return
	}
	smp, err := newSampler(o)
	if err != nil {
		yield(Chunk{}, err)
		return
	}
	defer smp.Close()

	usage := Usage{PromptTokens: len(toks)}
	// Reuse the longest common prefix of the KV cache.
	n := 0
	for n < len(toks) && n < len(c.cached) && toks[n] == c.cached[n] {
		n++
	}
	if n == len(toks) { // always re-decode the last token to get logits
		n--
	}
	if n < len(c.cached) {
		if ok, err := c.mem.SeqRm(0, cria.Pos(n), -1); err != nil || !ok {
			// partial removal unsupported: start over
			c.mem.Clear(true)
			n = 0
		}
		c.cached = c.cached[:n]
	}
	usage.CachedTokens = n
	if err := c.decode(toks[n:], n); err != nil {
		c.cached = nil
		c.mem.Clear(true)
		yield(Chunk{}, fmt.Errorf("puna: decode prompt: %w", err))
		return
	}
	c.cached = append(c.cached[:n], toks[n:]...)

	var (
		reply   []byte
		pending []byte // incomplete UTF-8 tail
		finish  = FinishLength
		stopped bool
	)
	flush := func(text string, ntok int) bool {
		reply = append(reply, text...)
		return yield(Chunk{Text: text, Tokens: ntok}, nil)
	}
	for o.MaxTokens <= 0 || usage.CompletionTokens < o.MaxTokens {
		if ctx.Err() != nil {
			finish = FinishCancelled
			break
		}
		if len(c.cached) >= c.nCtx {
			finish = FinishLength
			break
		}
		tok, err := smp.Sample(c.ctx, -1)
		if err != nil {
			yield(Chunk{}, fmt.Errorf("puna: sample: %w", err))
			stopped = true
			break
		}
		if c.model.vocab.IsEOG(tok) {
			finish = FinishStop
			break
		}
		if usage.CompletionTokens == 0 {
			usage.TimeToFirstToken = time.Since(start)
		}
		usage.CompletionTokens++
		pending = append(pending, c.model.vocab.TokenToPiece(tok, 0, false)...)
		cut := validPrefix(pending)
		var text string
		if cut > 0 {
			text = string(pending[:cut])
			pending = append(pending[:0], pending[cut:]...)
		}
		if !flush(text, 1) {
			finish = FinishCancelled
			stopped = true
			break
		}
		c.cached = append(c.cached, tok)
		if err := c.decode([]cria.Token{tok}, len(c.cached)-1); err != nil {
			yield(Chunk{}, fmt.Errorf("puna: decode: %w", err))
			stopped = true
			break
		}
	}
	if len(pending) > 0 { // flush leftovers as replacement characters
		reply = append(reply, string(pending)...)
		if !stopped {
			yield(Chunk{Text: string(pending)}, nil)
		}
	}
	c.msgs = append(msgs, Assistant(string(reply)))
	usage.Duration = time.Since(start)
	if !stopped {
		yield(Chunk{Done: true, Finish: finish, Usage: usage}, nil)
	}
}

// fit renders and tokenizes msgs, applying the window policy.
func (c *Chat) fit(msgs []Message, maxTokens int) ([]cria.Token, []Message, error) {
	reserve := max(maxTokens, 1)
	for {
		prompt, err := c.render(msgs)
		if err != nil {
			return nil, nil, err
		}
		toks, err := c.model.vocab.Tokenize(prompt, c.model.vocab.AddBOS(), true)
		if err != nil {
			return nil, nil, fmt.Errorf("puna: tokenize: %w", err)
		}
		if len(toks)+reserve <= c.nCtx {
			return toks, msgs, nil
		}
		if c.cfg.Window != WindowDropOldest {
			return nil, nil, ErrContextFull
		}
		// drop the oldest non-system message (keep the final user message)
		i := 0
		if msgs[0].Role == RoleSystem {
			i = 1
		}
		if i >= len(msgs)-1 {
			return nil, nil, ErrContextFull
		}
		msgs = append(msgs[:i:i], msgs[i+1:]...)
	}
}

// decode feeds tokens starting at position pos, in batches; logits only for the last one.
func (c *Chat) decode(toks []cria.Token, pos int) error {
	nb := int(c.ctx.NBatch())
	for i := 0; i < len(toks); i += nb {
		end := min(i+nb, len(toks))
		c.batch.Clear()
		for j := i; j < end; j++ {
			if _, err := c.batch.Add(0, toks[j], cria.Pos(pos+j), j == len(toks)-1); err != nil {
				return err
			}
		}
		if err := c.ctx.Decode(c.batch); err != nil {
			return err
		}
	}
	return nil
}

func newSampler(o Options) (*cria.Sampler, error) {
	chain, err := cria.NewSamplerChain(cria.DefaultSamplerChainParams())
	if err != nil {
		return nil, err
	}
	if err := buildChain(chain, o.Sampling.orDefault(), o.Seed); err != nil {
		return nil, err
	}
	return chain, nil
}

func buildChain(chain *cria.Sampler, s Sampling, seed *uint32) error {
	steps := []func() (*cria.Sampler, error){}
	if s.TopK > 0 {
		steps = append(steps, func() (*cria.Sampler, error) { return cria.NewTopKSampler(s.TopK) })
	}
	if s.TopP > 0 && s.TopP < 1 {
		steps = append(steps, func() (*cria.Sampler, error) { return cria.NewTopPSampler(s.TopP, 1) })
	}
	if s.MinP > 0 {
		steps = append(steps, func() (*cria.Sampler, error) { return cria.NewMinPSampler(s.MinP, 1) })
	}
	if s.Temperature > 0 {
		steps = append(steps, func() (*cria.Sampler, error) { return cria.NewTempSampler(s.Temperature) })
		sd := uint32(cria.DefaultSeed)
		if seed != nil {
			sd = *seed
		}
		steps = append(steps, func() (*cria.Sampler, error) { return cria.NewDistSampler(sd) })
	} else {
		steps = append(steps, cria.NewGreedySampler)
	}
	for _, f := range steps {
		smp, err := f()
		if err != nil {
			chain.Close()
			return err
		}
		if err := chain.Add(smp); err != nil {
			chain.Close()
			return err
		}
	}
	return nil
}

// validPrefix returns the length of the longest prefix of b that does not end in a partial rune.
func validPrefix(b []byte) int {
	n := len(b)
	for i := 1; i <= utf8.UTFMax && i <= n; i++ {
		if utf8.RuneStart(b[n-i]) {
			if !utf8.FullRune(b[n-i:]) {
				return n - i
			}
			return n
		}
	}
	return n
}
