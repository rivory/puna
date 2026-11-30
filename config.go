package puna

import (
	"log/slog"

	"github.com/rivory/cria"
)

// ModelConfig configures Load. The zero value uses sensible defaults.
type ModelConfig struct {
	GPULayers int          // layers offloaded to GPU; 0 = none, negative = all
	Logger    *slog.Logger // nil = silent
}

// WindowPolicy decides what happens when the conversation exceeds the context window.
type WindowPolicy int

const (
	// WindowError returns ErrContextFull (default).
	WindowError WindowPolicy = iota
	// WindowDropOldest drops the oldest non-system messages until the prompt fits.
	WindowDropOldest
)

// ChatConfig configures a Chat. The zero value uses model-aware defaults.
type ChatConfig struct {
	System       string // optional system prompt; nothing is injected when empty
	ContextSize  int    // tokens; 0 = min(model training context, 4096)
	Window       WindowPolicy
	Template     string                               // chat template name or Jinja string; "" = model's own
	TemplateFunc func(msgs []Message) (string, error) // full override; takes precedence over Template
	Options      Options                              // default per-call options
	Threads      int                                  // 0 = cria default
}

// Options are per-call generation options; zero fields fall back to defaults.
type Options struct {
	MaxTokens int      // 0 = until end of generation or window is full
	Sampling  Sampling // zero = Balanced
	Seed      *uint32  // nil = random; set for deterministic runs

	// Structured output. At most one of Grammar and JSONSchema may be set.
	//
	// Grammar is a GBNF grammar (start rule "root", or GrammarRoot): the model can only
	// produce text the grammar accepts. Package grammar has ready-made ones.
	// JSONSchema is a JSON Schema document, converted with grammar.FromJSONSchema: the reply is
	// valid JSON for the schema (within what that function supports).
	//
	// Set MaxTokens high enough for the whole value: a reply cut by MaxTokens (FinishLength)
	// can be incomplete JSON.
	Grammar     string
	GrammarRoot string
	JSONSchema  string
}

// Sampling holds sampler parameters. Use a preset or set fields directly.
type Sampling struct {
	Temperature float32
	TopK        int
	TopP        float32
	MinP        float32
}

// Named sampling presets.
var (
	Precise  = Sampling{Temperature: 0.2, TopK: 20, TopP: 0.9, MinP: 0.05}
	Balanced = Sampling{Temperature: 0.7, TopK: 40, TopP: 0.95, MinP: 0.05}
	Creative = Sampling{Temperature: 1.0, TopK: 100, TopP: 1.0, MinP: 0.02}
)

func (s Sampling) orDefault() Sampling {
	if s == (Sampling{}) {
		return Balanced
	}
	return s
}

var _ = cria.DefaultSeed
