package puna

import (
	"iter"
	"strings"
	"time"
)

// Chunk is one streamed piece of a response. Text is always valid UTF-8.
type Chunk struct {
	Text string
	// Reasoning is thinking text, set only when Options.Reasoning is on; Text then holds the answer only.
	Reasoning string
	Tokens    int    // tokens consumed by this chunk (may be 0 while buffering a partial rune)
	Done      bool   // final chunk; Usage and FinishReason are set
	Finish    Finish // set when Done
	Usage     Usage  // set when Done
}

// Finish says why generation stopped.
type Finish string

const (
	FinishStop      Finish = "stop"      // model emitted an end-of-generation token
	FinishLength    Finish = "length"    // MaxTokens reached
	FinishCancelled Finish = "cancelled" // context cancelled
)

// Usage reports token counts and timings of one response.
type Usage struct {
	PromptTokens     int // tokens in the prompt (including reused ones)
	CachedTokens     int // prompt tokens served from the KV cache
	CompletionTokens int
	Queued           time.Duration // time spent waiting for a free Pool worker (0 outside a Pool)
	TimeToFirstToken time.Duration
	Duration         time.Duration
}

// TokensPerSecond is the generation speed after the first token.
func (u Usage) TokensPerSecond() float64 {
	d := u.Duration - u.TimeToFirstToken
	if u.CompletionTokens < 2 || d <= 0 {
		return 0
	}
	return float64(u.CompletionTokens-1) / d.Seconds()
}

// Collect drains a stream and returns the full text and the final chunk.
func Collect(seq iter.Seq2[Chunk, error]) (string, Chunk, error) {
	var sb strings.Builder
	var last Chunk
	for c, err := range seq {
		if err != nil {
			return sb.String(), last, err
		}
		sb.WriteString(c.Text)
		last = c
	}
	return sb.String(), last, nil
}
