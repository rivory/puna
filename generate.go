package puna

import (
	"context"
	"fmt"
	"iter"
	"time"
)

// Generate streams a raw text completion of prompt: no chat template, no history, no state
// kept after the call. It is the stateless entry point for scripts and one-shot tasks; use a
// Chat for conversations. The context is sized to the prompt plus Options.MaxTokens (or the
// default window when MaxTokens is 0). Safe for concurrent use.
//
//	text, _, err := puna.Collect(model.Generate(ctx, "The capital of France is", puna.Options{MaxTokens: 8}))
func (m *Model) Generate(ctx context.Context, prompt string, opts ...Options) iter.Seq2[Chunk, error] {
	return func(yield func(Chunk, error) bool) {
		start := time.Now()
		var o Options
		if len(opts) > 0 {
			o = opts[0]
		}
		if prompt == "" {
			yield(Chunk{}, ErrEmptyPrompt)
			return
		}
		m.mu.Lock()
		closed := m.closed
		m.mu.Unlock()
		if closed {
			yield(Chunk{}, ErrClosed)
			return
		}
		toks, err := m.vocab.Tokenize(prompt, m.vocab.AddBOS(), true)
		if err != nil {
			yield(Chunk{}, fmt.Errorf("puna: tokenize: %w", err))
			return
		}
		limit := min(m.m.NCtxTrain(), defaultCtx)
		n := limit
		if o.MaxTokens > 0 {
			n = min(len(toks)+o.MaxTokens, m.m.NCtxTrain())
		}
		if len(toks) >= n {
			yield(Chunk{}, ErrContextFull)
			return
		}
		e, err := newEngine(m, n, 0)
		if err != nil {
			yield(Chunk{}, fmt.Errorf("puna: generate: %w", err))
			return
		}
		defer e.close()
		e.run(ctx, start, toks, o, yield)
	}
}
