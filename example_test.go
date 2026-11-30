package puna_test

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/rivory/puna"
)

// Stream a chat reply, then ask a follow-up in the same conversation.
func Example() {
	model, err := puna.Load("models/SmolLM2-135M-Instruct-Q4_K_M.gguf", puna.ModelConfig{})
	if err != nil {
		log.Fatal(err)
	}
	defer model.Close()

	chat, err := model.NewChat(puna.ChatConfig{System: "Be brief."})
	if err != nil {
		log.Fatal(err)
	}
	defer chat.Close()

	for chunk, err := range chat.Send(context.Background(), "Name a prime number.") {
		if err != nil {
			log.Fatal(err)
		}
		fmt.Print(chunk.Text)
	}

	// Or collect the whole reply at once.
	text, last, _ := puna.Collect(chat.Send(context.Background(), "And another one?"))
	fmt.Println(text, last.Usage.TokensPerSecond())
}

// Serve many stateless requests with a bounded number of concurrent generations.
func ExamplePool() {
	model, err := puna.Load("models/SmolLM2-135M-Instruct-Q4_K_M.gguf", puna.ModelConfig{})
	if err != nil {
		log.Fatal(err)
	}
	defer model.Close()

	pool, err := model.NewPool(puna.PoolConfig{Size: 2, QueueSize: 16})
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()

	// In an HTTP handler, pass r.Context() so a disconnected client frees its worker.
	msgs := []puna.Message{puna.System("Be brief."), puna.User("Name a prime number.")}
	text, last, err := puna.Collect(pool.Chat(context.Background(), msgs))
	if errors.Is(err, puna.ErrQueueFull) {
		log.Fatal("busy: answer 503 and retry later")
	}
	fmt.Println(text, last.Usage.Queued)
}
