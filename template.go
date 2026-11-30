package puna

import (
	"fmt"

	"github.com/rivory/cria"
)

// promptSpec says how messages become a prompt: the chat template and the window policy.
type promptSpec struct {
	Template     string
	TemplateFunc func(msgs []Message) (string, error)
	Window       WindowPolicy
}

// render turns messages into a prompt ending with the assistant generation prompt.
func (m *Model) render(s promptSpec, msgs []Message) (string, error) {
	if s.TemplateFunc != nil {
		return s.TemplateFunc(msgs)
	}
	tmpl := s.Template
	if tmpl == "" {
		t, ok := m.m.ChatTemplate("")
		if !ok || t == "" {
			return "", ErrNoTemplate
		}
		tmpl = t
	}
	cm := make([]cria.ChatMessage, len(msgs))
	for i, msg := range msgs {
		cm[i] = cria.ChatMessage{Role: string(msg.Role), Content: msg.Content}
	}
	return cria.ChatApplyTemplate(tmpl, cm, true)
}

// fit renders and tokenizes msgs so that the prompt plus maxTokens fits nCtx, applying the
// window policy. It returns the tokens and the messages actually used.
func (m *Model) fit(s promptSpec, msgs []Message, maxTokens, nCtx int) ([]cria.Token, []Message, error) {
	reserve := max(maxTokens, 1)
	for {
		prompt, err := m.render(s, msgs)
		if err != nil {
			return nil, nil, err
		}
		toks, err := m.vocab.Tokenize(prompt, m.vocab.AddBOS(), true)
		if err != nil {
			return nil, nil, fmt.Errorf("puna: tokenize: %w", err)
		}
		if len(toks)+reserve <= nCtx {
			return toks, msgs, nil
		}
		if s.Window != WindowDropOldest {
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
