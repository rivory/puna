package puna

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

func testModel(t *testing.T, name string) *Model {
	t.Helper()
	dir := os.Getenv("PUNA_MODELS")
	if dir == "" {
		dir = "models"
	}
	path := dir + "/" + name
	if _, err := os.Stat(path); err != nil {
		if os.Getenv("PUNA_REQUIRE_MODELS") != "" {
			t.Fatalf("model %s not found and PUNA_REQUIRE_MODELS is set", path)
		}
		t.Skipf("model %s not found (run scripts/fetch-test-models.sh --all, or set PUNA_MODELS)", path)
	}
	m, err := Load(path, ModelConfig{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	return m
}

func TestValidPrefix(t *testing.T) {
	cases := []struct {
		in   []byte
		want int
	}{
		{[]byte("abc"), 3},
		{[]byte("é"), 2},
		{[]byte("a\xe2\x82"), 1}, // partial euro sign
		{nil, 0},
	}
	for _, c := range cases {
		if got := validPrefix(c.in); got != c.want {
			t.Errorf("validPrefix(%q) = %d, want %d", c.in, got, c.want)
		}
	}
}

func TestNoTemplateErrors(t *testing.T) {
	m := testModel(t, "stories260K-f32.gguf")
	c, err := m.NewChat(ChatConfig{ContextSize: 256})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = Collect(c.Send(context.Background(), "hi"))
	if !errors.Is(err, ErrNoTemplate) {
		t.Fatalf("err = %v, want ErrNoTemplate", err)
	}
}

func TestChatStreamAndPrefixReuse(t *testing.T) {
	m := testModel(t, "SmolLM2-135M-Instruct-Q4_K_M.gguf")
	seed := uint32(1)
	c, err := m.NewChat(ChatConfig{System: "Be brief.", ContextSize: 1024,
		Options: Options{MaxTokens: 16, Seed: &seed}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	text, last, err := Collect(c.Send(context.Background(), "Say hello."))
	if err != nil {
		t.Fatal(err)
	}
	if text == "" || !last.Done || last.Usage.CompletionTokens == 0 {
		t.Fatalf("bad result: %q %+v", text, last)
	}
	_, last2, err := Collect(c.Send(context.Background(), "Again."))
	if err != nil {
		t.Fatal(err)
	}
	if last2.Usage.CachedTokens == 0 {
		t.Fatalf("expected KV prefix reuse, got %+v", last2.Usage)
	}
	if n := len(c.Messages()); n != 5 {
		t.Fatalf("transcript has %d messages, want 5", n)
	}
}

func TestContextFull(t *testing.T) {
	m := testModel(t, "SmolLM2-135M-Instruct-Q4_K_M.gguf")
	c, err := m.NewChat(ChatConfig{ContextSize: 32})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	long := ""
	for range 2000 {
		long += "word "
	}
	_, _, err = Collect(c.Send(context.Background(), long))
	if !errors.Is(err, ErrContextFull) {
		t.Fatalf("err = %v, want ErrContextFull", err)
	}
}

func TestCancelKeepsPartial(t *testing.T) {
	m := testModel(t, "SmolLM2-135M-Instruct-Q4_K_M.gguf")
	c, _ := m.NewChat(ChatConfig{ContextSize: 512, Options: Options{MaxTokens: 50}})
	defer c.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	n := 0
	for ch, err := range c.Send(ctx, "Count to twenty.") {
		if err != nil {
			t.Fatal(err)
		}
		if n++; n == 3 {
			cancel()
		}
		_ = ch
	}
	msgs := c.Messages()
	if msgs[len(msgs)-1].Role != RoleAssistant {
		t.Fatal("partial reply not kept")
	}
}

func TestGenerateStateless(t *testing.T) {
	m := testModel(t, "SmolLM2-135M-Instruct-Q4_K_M.gguf")
	seed := uint32(7)
	o := Options{MaxTokens: 8, Seed: &seed}
	a, last, err := Collect(m.Generate(context.Background(), "The capital of France is", o))
	if err != nil {
		t.Fatal(err)
	}
	if a == "" || last.Usage.CompletionTokens == 0 || !last.Done {
		t.Fatalf("bad result %q %+v", a, last)
	}
	b, _, err := Collect(m.Generate(context.Background(), "The capital of France is", o))
	if err != nil || a != b {
		t.Fatalf("seeded runs differ: %q vs %q (%v)", a, b, err)
	}
}

func TestGenerateErrors(t *testing.T) {
	m := testModel(t, "SmolLM2-135M-Instruct-Q4_K_M.gguf")
	if _, _, err := Collect(m.Generate(context.Background(), "")); !errors.Is(err, ErrEmptyPrompt) {
		t.Fatalf("err = %v, want ErrEmptyPrompt", err)
	}
}

func TestCancelMidPromptDecode(t *testing.T) {
	m := testModel(t, "SmolLM2-135M-Instruct-Q4_K_M.gguf")
	c, err := m.NewChat(ChatConfig{ContextSize: 2048, Options: Options{MaxTokens: 4}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	long := ""
	for range 1000 {
		long += "word "
	}
	// How long does the uncancelled prompt take?
	t0 := time.Now()
	if _, _, err := Collect(c.Send(context.Background(), long)); err != nil {
		t.Fatal(err)
	}
	full := time.Since(t0)

	c2, _ := m.NewChat(ChatConfig{ContextSize: 2048, Options: Options{MaxTokens: 4}})
	defer c2.Close()
	ctx, cancel := context.WithTimeout(context.Background(), full/10)
	defer cancel()
	t0 = time.Now()
	_, last, err := Collect(c2.Send(ctx, long))
	got := time.Since(t0)
	if err != nil {
		t.Fatalf("cancelled send returned error %v", err)
	}
	if last.Finish != FinishCancelled {
		t.Fatalf("finish = %q, want %q (full prompt took %s, cancelled run %s)", last.Finish, FinishCancelled, full, got)
	}
	if got > full/2 {
		t.Fatalf("cancel was not prompt: %s of %s", got, full)
	}
	// the chat is still usable afterwards
	if _, _, err := Collect(c2.Send(context.Background(), "Say hi.")); err != nil {
		t.Fatalf("chat unusable after cancel: %v", err)
	}
}
