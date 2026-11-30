package puna

import (
	"fmt"
	"log/slog"
	"sync"

	"github.com/rivory/cria"
)

// Model is a loaded GGUF model. It is safe for concurrent use; create one Chat per conversation.
type Model struct {
	m      *cria.Model
	vocab  *cria.Vocab
	log    *slog.Logger
	mu     sync.Mutex
	chats  map[*Chat]struct{}
	closed bool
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
	return &Model{m: cm, vocab: v, log: log, chats: map[*Chat]struct{}{}}, nil
}

// Cria returns the underlying cria model. Unstable escape hatch: its API may change
// with any puna release.
func (m *Model) Cria() *cria.Model { return m.m }

// Desc is a short description of the model (architecture, size, quantization).
func (m *Model) Desc() string { return m.m.Desc() }

// Close closes all open chats and frees the model.
func (m *Model) Close() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	chats := make([]*Chat, 0, len(m.chats))
	for c := range m.chats {
		chats = append(chats, c)
	}
	m.mu.Unlock()
	for _, c := range chats {
		c.Close()
	}
	return m.m.Close()
}
