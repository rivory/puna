// Package puna is an opinionated, higher-level Go library for running a local
// LLM in-process. It is built on github.com/rivory/cria (bindings for llama.cpp).
//
// The API is pre-1.0 and may change between minor versions.
//
//	m, err := puna.Load("model.gguf", puna.ModelConfig{})
//	if err != nil { ... }
//	defer m.Close()
//
//	chat, err := m.NewChat(puna.ChatConfig{System: "Be brief."})
//	if err != nil { ... }
//	defer chat.Close()
//
//	for chunk, err := range chat.Send(ctx, "Hello") {
//		if err != nil { ... }
//		fmt.Print(chunk.Text)
//	}
package puna
