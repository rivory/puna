package puna_test

import (
	"context"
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
