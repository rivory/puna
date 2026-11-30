package puna

import "errors"

var (
	// ErrClosed is returned when a Model or Chat is used after Close.
	ErrClosed = errors.New("puna: closed")
	// ErrBusy is returned when a Chat is used concurrently.
	ErrBusy = errors.New("puna: chat is busy")
	// ErrQueueFull is returned by a Pool when all workers are busy and its queue is full.
	ErrQueueFull = errors.New("puna: pool queue is full")
	// ErrContextFull is returned when the conversation no longer fits the context window.
	ErrContextFull = errors.New("puna: context window is full")
	// ErrNoTemplate is returned when the model has no usable chat template and none was set.
	ErrNoTemplate = errors.New("puna: no chat template for this model; set ChatConfig.Template or TemplateFunc")
	// ErrEmptyPrompt is returned when there is nothing to generate from.
	ErrEmptyPrompt = errors.New("puna: empty prompt")
)
