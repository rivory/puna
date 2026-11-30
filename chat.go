package puna

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"iter"
	"sync"
	"time"

	"github.com/rivory/cria"
)

const defaultCtx = 4096

// Chat is one conversation. It owns a cria context; concurrent use returns ErrBusy.
type Chat struct {
	*engine
	cfg  ChatConfig
	msgs []Message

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
	e, err := newEngine(m, n, cfg.Threads)
	if err != nil {
		return nil, fmt.Errorf("puna: new chat: %w", err)
	}
	c := &Chat{engine: e, cfg: cfg}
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
	return c.engine.close()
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
	reply := c.run(ctx, start, toks, o, yield)
	c.msgs = append(msgs, Assistant(reply))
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
