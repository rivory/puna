package puna

import (
	"fmt"
	"log/slog"
	"sync"

	"github.com/rivory/cria"
)

// resource is something created from a Model that Model.Close must close first: a *Chat or
// a *Pool. The unexported method keeps the set closed to this package.
type resource interface {
	Close() error
	isModelResource()
}

// Model is a loaded GGUF model. It is safe for concurrent use; create one Chat per conversation.
type Model struct {
	m     *cria.Model
	vocab *cria.Vocab
	log   *slog.Logger
	// sampling is used when a call sets none: the model's own recommendation from its
	// GGUF metadata when present, else the Balanced preset.
	sampling Sampling
	mu       sync.Mutex
	open     map[resource]struct{} // chats and pools, closed with the model
	closed   bool
}

// Load loads a local .gguf file.
func Load(path string, cfg ModelConfig) (*Model, error) {
	cria.BackendInit()
	log := cfg.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	cria.SetLogger(func(level cria.LogLevel, text string) {
		log.Debug(text, "level", level.String(), "src", "llama.cpp")
	})
	p := cria.DefaultModelParams()
	p.NGPULayers = int32(cfg.GPULayers)
	cm, err := cria.LoadModel(path, p)
	if err != nil {
		return nil, fmt.Errorf("puna: load %s: %w", path, err)
	}
	v, err := cm.Vocab()
	if err != nil {
		cm.Close()
		return nil, fmt.Errorf("puna: vocab: %w", err)
	}
	def, ok := samplingFromMeta(cm.Meta)
	if !ok {
		def = Balanced
	}
	return &Model{m: cm, vocab: v, log: log, sampling: def, open: map[resource]struct{}{}}, nil
}

// Cria returns the underlying cria model. Unstable escape hatch: its API may change
// with any puna release.
func (m *Model) Cria() *cria.Model { return m.m }

// Desc is a short description of the model (architecture, size, quantization).
func (m *Model) Desc() string { return m.m.Desc() }

// Close closes all open chats and pools and frees the model.
func (m *Model) Close() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	chats := make([]resource, 0, len(m.open))
	for c := range m.open {
		chats = append(chats, c)
	}
	m.mu.Unlock()
	for _, c := range chats {
		c.Close()
	}
	return m.m.Close()
}
