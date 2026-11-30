package puna

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

const smol = "SmolLM2-135M-Instruct-Q4_K_M.gguf"

func TestPoolConcurrentDeterministic(t *testing.T) {
	m := testModel(t, smol)
	seed := uint32(3)
	o := Options{MaxTokens: 10, Seed: &seed}
	want, _, err := Collect(m.Generate(context.Background(), "The capital of France is", o))
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.NewPool(PoolConfig{Size: 2, ContextSize: 256, QueueSize: 8})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	var wg sync.WaitGroup
	got := make([]string, 6)
	errs := make([]error, 6)
	for i := range got {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i], _, errs[i] = Collect(p.Generate(context.Background(), "The capital of France is", o))
		}()
	}
	wg.Wait()
	for i := range got {
		if errs[i] != nil || got[i] != want {
			t.Fatalf("request %d: %q (%v), want %q", i, got[i], errs[i], want)
		}
	}
	if s := p.Stats(); s.Size != 2 || s.Busy != 0 || s.Waiting != 0 {
		t.Fatalf("stats after drain = %+v", s)
	}
}

func TestPoolChatStateless(t *testing.T) {
	m := testModel(t, smol)
	p, err := m.NewPool(PoolConfig{ContextSize: 512})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	msgs := []Message{System("Be brief."), User("Say hello.")}
	seed := uint32(1)
	text, last, err := Collect(p.Chat(context.Background(), msgs, Options{MaxTokens: 12, Seed: &seed}))
	if err != nil || text == "" || !last.Done {
		t.Fatalf("chat: %q %+v %v", text, last, err)
	}
	// same system prompt again: the worker's KV cache should be reused
	_, last, err = Collect(p.Chat(context.Background(), msgs, Options{MaxTokens: 4, Seed: &seed}))
	if err != nil || last.Usage.CachedTokens == 0 {
		t.Fatalf("expected prefix reuse: %+v %v", last.Usage, err)
	}
}

// hold starts a generation and blocks the consumer after the first chunk, keeping the
// worker busy until release is called.
func hold(t *testing.T, p *Pool) (release func()) {
	t.Helper()
	started := make(chan struct{})
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		first := true
		for _, err := range p.Generate(context.Background(), "Once upon a time", Options{MaxTokens: 40}) {
			if err != nil {
				return
			}
			if first {
				first = false
				close(started)
				<-stop
			}
		}
	}()
	<-started
	return func() { close(stop); <-done }
}

func TestPoolQueueFullAndCancel(t *testing.T) {
	m := testModel(t, smol)
	p, err := m.NewPool(PoolConfig{ContextSize: 256, QueueSize: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	release := hold(t, p)
	_, _, err = Collect(p.Generate(context.Background(), "hi", Options{MaxTokens: 2}))
	if !errors.Is(err, ErrQueueFull) {
		t.Fatalf("err = %v, want ErrQueueFull", err)
	}
	release()

	// one waiter allowed: it can be cancelled while queued
	p2, _ := m.NewPool(PoolConfig{ContextSize: 256, QueueSize: 1})
	defer p2.Close()
	release = hold(t, p2)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_, _, err = Collect(p2.Generate(ctx, "hi", Options{MaxTokens: 2}))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want DeadlineExceeded", err)
	}
	if w := p2.Stats().Waiting; w != 0 {
		t.Fatalf("waiting = %d after cancel", w)
	}
	release()
}

func TestPoolCloseRejectsQueued(t *testing.T) {
	m := testModel(t, smol)
	p, _ := m.NewPool(PoolConfig{ContextSize: 256, QueueSize: 2})
	release := hold(t, p)
	errc := make(chan error, 1)
	go func() {
		_, _, err := Collect(p.Generate(context.Background(), "hi", Options{MaxTokens: 2}))
		errc <- err
	}()
	for p.Stats().Waiting == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	closed := make(chan error, 1)
	go func() { closed <- p.Close() }()
	if err := <-errc; !errors.Is(err, ErrClosed) {
		t.Fatalf("queued err = %v, want ErrClosed", err)
	}
	release() // let the in-flight request finish so Close returns
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
	if _, _, err := Collect(p.Generate(context.Background(), "hi")); !errors.Is(err, ErrClosed) {
		t.Fatalf("after close err = %v, want ErrClosed", err)
	}
}
