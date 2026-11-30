package puna

import "github.com/rivory/cria"

// render turns messages into a prompt ending with the assistant generation prompt.
func (c *Chat) render(msgs []Message) (string, error) {
	if c.cfg.TemplateFunc != nil {
		return c.cfg.TemplateFunc(msgs)
	}
	tmpl := c.cfg.Template
	if tmpl == "" {
		t, ok := c.model.m.ChatTemplate("")
		if !ok || t == "" {
			return "", ErrNoTemplate
		}
		tmpl = t
	}
	cm := make([]cria.ChatMessage, len(msgs))
	for i, m := range msgs {
		cm[i] = cria.ChatMessage{Role: string(m.Role), Content: m.Content}
	}
	return cria.ChatApplyTemplate(tmpl, cm, true)
}
