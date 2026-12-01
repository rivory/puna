package puna

import (
	"log/slog"
	"strconv"
	"strings"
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
	Threads   int      // CPU threads for this call; 0 = the Chat/Pool/default setting

	// Stop ends generation as soon as one of these strings appears in the answer. The stop
	// sequence itself and anything after it are not returned (FinishStop).
	Stop []string
	// Reasoning splits <think>...</think> text out of the answer into Chunk.Reasoning. Off by
	// default: the text is then returned unchanged. The model must write the opening <think>
	// tag itself. Reasoning text is not kept in the Chat transcript.
	Reasoning bool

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
	// Greedy always picks the most likely token (deterministic). Note that the zero Sampling
	// means "use the default", so Sampling{Temperature: 0} is NOT greedy: use this.
	Greedy = Sampling{TopK: 1}
)

// orDefault returns s, or def when s was left at its zero value.
func (s Sampling) orDefault(def Sampling) Sampling {
	if s == (Sampling{}) {
		return def
	}
	return s
}

// samplingFromMeta builds the model's recommended sampling from its GGUF metadata
// (general.sampling.temp, top_k, top_p, min_p). Keys the model does not set keep the
// Balanced preset's value. ok is false when the model sets none of them.
func samplingFromMeta(get func(key string) (string, bool)) (Sampling, bool) {
	s := Balanced
	found := false
	f32 := func(key string, dst *float32) {
		if v, ok := get(key); ok {
			if x, err := strconv.ParseFloat(strings.TrimSpace(v), 32); err == nil && x >= 0 {
				*dst, found = float32(x), true
			}
		}
	}
	f32("general.sampling.temp", &s.Temperature)
	f32("general.sampling.top_p", &s.TopP)
	f32("general.sampling.min_p", &s.MinP)
	if v, ok := get("general.sampling.top_k"); ok {
		if x, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && x >= 0 {
			s.TopK, found = x, true
		}
	}
	return s, found
}
