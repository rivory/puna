package puna

import (
	"context"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/rivory/cria"
	"github.com/rivory/puna/grammar"
)

// engine is the shared generation core behind Model.Generate and Chat: it owns one cria
// context and its KV cache (sequence 0), reuses the longest common token prefix between
// calls, and streams sampled text. It is not safe for concurrent use.
type engine struct {
	model  *Model
	ctx    *cria.Context
	batch  *cria.Batch
	mem    *cria.Memory
	nCtx   int
	cached []cria.Token // tokens currently in the KV cache

	thr, thrBatch       int // default thread counts of the context
	curThr, curThrBatch int // thread counts currently set
}

func newEngine(m *Model, nCtx, threads int) (*engine, error) {
	p := cria.DefaultContextParams()
	p.NCtx = uint32(nCtx)
	if threads > 0 {
		p.NThreads, p.NThreadsBatch = int32(threads), int32(threads)
	}
	cctx, err := cria.NewContext(m.m, p)
	if err != nil {
		return nil, err
	}
	b, err := cria.NewBatch(cctx)
	if err != nil {
		cctx.Close()
		return nil, err
	}
	mem, err := cctx.Memory()
	if err != nil {
		b.Close()
		cctx.Close()
		return nil, err
	}
	e := &engine{model: m, ctx: cctx, batch: b, mem: mem, nCtx: int(cctx.NCtx())}
	e.thr, e.thrBatch = cctx.NThreads(), cctx.NThreadsBatch()
	e.curThr, e.curThrBatch = e.thr, e.thrBatch
	return e, nil
}

func (e *engine) close() error {
	e.batch.Close()
	return e.ctx.Close()
}

// run decodes the prompt tokens (reusing the cache), then streams the completion through
// yield. It returns the text generated so far (also after errors or cancellation).
func (e *engine) run(ctx context.Context, start time.Time, toks []cria.Token, o Options, yield func(Chunk, error) bool) string {
	if len(toks) == 0 {
		yield(Chunk{}, ErrEmptyPrompt)
		return ""
	}
	smp, err := newSampler(e.model.vocab, e.model.sampling, o)
	if err != nil {
		yield(Chunk{}, err)
		return ""
	}
	defer smp.Close()

	// Per-call thread count (back to the context default when 0).
	thr, thrB := e.thr, e.thrBatch
	if o.Threads > 0 {
		thr, thrB = o.Threads, o.Threads
	}
	if thr != e.curThr || thrB != e.curThrBatch {
		e.ctx.SetNThreads(thr, thrB)
		e.curThr, e.curThrBatch = thr, thrB
	}

	// Let llama.cpp stop mid-decode (long prompts, slow models) as soon as ctx is cancelled.
	// Honored on the CPU backend; between tokens the loop below checks ctx as well.
	if err := e.ctx.SetAbortCallback(func() bool { return ctx.Err() != nil }); err == nil {
		defer e.ctx.SetAbortCallback(nil)
	}

	usage := Usage{PromptTokens: len(toks)}
	// Reuse the longest common prefix of the KV cache.
	n := 0
	for n < len(toks) && n < len(e.cached) && toks[n] == e.cached[n] {
		n++
	}
	if n == len(toks) { // always re-decode the last token to get logits
		n--
	}
	if n < len(e.cached) {
		if ok, err := e.mem.SeqRm(0, cria.Pos(n), -1); err != nil || !ok {
			// partial removal unsupported: start over
			e.mem.Clear(true)
			n = 0
		}
		e.cached = e.cached[:n]
	}
	usage.CachedTokens = n
	if err := e.decode(toks[n:], n); err != nil {
		// Part of the prompt may be in the KV cache: forget everything.
		e.cached = nil
		e.mem.Clear(true)
		if errors.Is(err, cria.ErrAborted) {
			usage.Duration = time.Since(start)
			yield(Chunk{Done: true, Finish: FinishCancelled, Usage: usage}, nil)
			return ""
		}
		yield(Chunk{}, fmt.Errorf("puna: decode prompt: %w", err))
		return ""
	}
	e.cached = append(e.cached[:n], toks[n:]...)

	var (
		reply   []byte
		pending []byte // incomplete UTF-8 tail
		finish  = FinishLength
	)
	filter := &outFilter{stops: o.Stop, reasoning: o.Reasoning}
	// emit sends the filtered pieces; it reports false when the consumer stopped iterating.
	emit := func(ans, rsn string, ntok int) bool {
		reply = append(reply, ans...)
		return yield(Chunk{Text: ans, Reasoning: rsn, Tokens: ntok}, nil)
	}
	for o.MaxTokens <= 0 || usage.CompletionTokens < o.MaxTokens {
		if ctx.Err() != nil {
			finish = FinishCancelled
			break
		}
		if len(e.cached) >= e.nCtx {
			finish = FinishLength
			break
		}
		tok, err := smp.Sample(e.ctx, -1)
		if err != nil {
			yield(Chunk{}, fmt.Errorf("puna: sample: %w", err))
			return string(reply)
		}
		if e.model.vocab.IsEOG(tok) {
			finish = FinishStop
			break
		}
		if usage.CompletionTokens == 0 {
			usage.TimeToFirstToken = time.Since(start)
		}
		usage.CompletionTokens++
		pending = append(pending, e.model.vocab.TokenToPiece(tok, 0, false)...)
		cut := validPrefix(pending)
		var text string
		if cut > 0 {
			text = string(pending[:cut])
			pending = append(pending[:0], pending[cut:]...)
		}
		ans, rsn, hit := filter.push(text)
		if !emit(ans, rsn, 1) {
			return string(reply) // the consumer stopped iterating: yield must not be called again
		}
		if hit {
			finish = FinishStop
			break
		}
		e.cached = append(e.cached, tok)
		if err := e.decode([]cria.Token{tok}, len(e.cached)-1); err != nil {
			if errors.Is(err, cria.ErrAborted) {
				// The token was never fully decoded: drop it from the cache bookkeeping.
				pos := len(e.cached) - 1
				e.cached = e.cached[:pos]
				if ok, err := e.mem.SeqRm(0, cria.Pos(pos), -1); err != nil || !ok {
					e.mem.Clear(true)
					e.cached = nil
				}
				finish = FinishCancelled
				break
			}
			yield(Chunk{}, fmt.Errorf("puna: decode: %w", err))
			return string(reply)
		}
	}
	if len(pending) > 0 { // leftovers of a cut-off multi-byte character
		ans, rsn, _ := filter.push(string(pending))
		if !emit(ans, rsn, 0) {
			return string(reply)
		}
	}
	if ans, rsn := filter.flush(); ans != "" || rsn != "" {
		if !emit(ans, rsn, 0) {
			return string(reply)
		}
	}
	usage.Duration = time.Since(start)
	yield(Chunk{Done: true, Finish: finish, Usage: usage}, nil)
	return string(reply)
}

// decode feeds tokens starting at position pos, in batches; logits only for the last one.
func (e *engine) decode(toks []cria.Token, pos int) error {
	nb := int(e.ctx.NBatch())
	for i := 0; i < len(toks); i += nb {
		end := min(i+nb, len(toks))
		e.batch.Clear()
		for j := i; j < end; j++ {
			if _, err := e.batch.Add(0, toks[j], cria.Pos(pos+j), j == len(toks)-1); err != nil {
				return err
			}
		}
		if err := e.ctx.Decode(e.batch); err != nil {
			return err
		}
	}
	return nil
}

// resolveGrammar returns the GBNF text and root rule requested by the options, or "".
func resolveGrammar(o Options) (string, string, error) {
	if o.Grammar != "" && o.JSONSchema != "" {
		return "", "", errors.New("puna: set only one of Options.Grammar and Options.JSONSchema")
	}
	root := o.GrammarRoot
	if root == "" {
		root = "root"
	}
	if o.JSONSchema != "" {
		g, err := grammar.FromJSONSchema(o.JSONSchema)
		if err != nil {
			return "", "", fmt.Errorf("puna: json schema: %w", err)
		}
		return g, "root", nil
	}
	return o.Grammar, root, nil
}

// newSampler builds the sampler chain: the grammar (if any) first, so it masks tokens before
// the other samplers choose among the rest.
func newSampler(vocab *cria.Vocab, def Sampling, o Options) (*cria.Sampler, error) {
	gram, root, err := resolveGrammar(o)
	if err != nil {
		return nil, err
	}
	chain, err := cria.NewSamplerChain(cria.DefaultSamplerChainParams())
	if err != nil {
		return nil, err
	}
	if gram != "" {
		g, err := cria.NewGrammarSampler(vocab, gram, root)
		if err != nil {
			chain.Close()
			return nil, fmt.Errorf("puna: grammar: %w", err)
		}
		if err := chain.Add(g); err != nil {
			g.Close()
			chain.Close()
			return nil, err
		}
	}
	if err := buildChain(chain, o.Sampling.orDefault(def), o.Seed); err != nil {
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
