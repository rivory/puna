// Command puna is a small CLI to try models with the puna library.
//
//	puna chat -m model.gguf [-system "..."]   interactive chat
//	puna run  -m model.gguf "prompt"          one-shot raw completion (stdin if no prompt)
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"

	"github.com/rivory/puna"
	"github.com/rivory/puna/grammar"
)

const usage = `usage: puna <command> [flags]

commands:
  chat   interactive chat with a model
  run    one-shot completion of a prompt (argument or stdin)
  hardware   show the detected machine and its memory bandwidth estimate
  models     list the curated model catalog
  recommend  rank catalog models for this machine
  pull       download a catalog model (resumable, sha256-verified)
  bench      measure generation speed on this machine (for docs/measurements.md)

run "puna <command> -h" for flags.`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "chat":
		err = chatCmd(os.Args[2:])
	case "run":
		err = runCmd(os.Args[2:])
	case "hardware":
		err = hardwareCmd(os.Args[2:])
	case "models":
		err = modelsCmd(os.Args[2:])
	case "recommend":
		err = recommendCmd(os.Args[2:])
	case "pull":
		err = pullCmd(os.Args[2:])
	case "bench":
		err = benchCmd(os.Args[2:])
	case "-h", "--help", "help":
		fmt.Println(usage)
		return
	default:
		fmt.Fprintf(os.Stderr, "puna: unknown command %q\n\n%s\n", os.Args[1], usage)
		os.Exit(2)
	}
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "puna:", err)
		os.Exit(1)
	}
}

// common flags shared by both commands.
type common struct {
	model   string
	maxTok  int
	preset  string
	temp    float64
	seed    int64
	threads int
	stats   bool
	verbose bool
	grammar string
	schema  string
	json    bool
	stop    multiFlag
	think   bool
}

// multiFlag is a flag that can be repeated.
type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

func (c *common) register(fs *flag.FlagSet) {
	fs.StringVar(&c.model, "m", os.Getenv("PUNA_MODEL"), "path to a .gguf model (default $PUNA_MODEL)")
	fs.IntVar(&c.maxTok, "max", 0, "max tokens to generate (0 = until the model stops)")
	fs.StringVar(&c.preset, "preset", "balanced", "sampling preset: precise, balanced, creative")
	fs.Float64Var(&c.temp, "temp", -1, "temperature override (-1 = preset)")
	fs.Int64Var(&c.seed, "seed", -1, "seed for deterministic output (-1 = default)")
	fs.IntVar(&c.threads, "threads", 0, "CPU threads (0 = default)")
	fs.BoolVar(&c.stats, "stats", false, "print usage statistics to stderr")
	fs.BoolVar(&c.verbose, "v", false, "verbose llama.cpp logging to stderr")
	fs.StringVar(&c.grammar, "grammar", "", "constrain the output with a GBNF grammar file")
	fs.StringVar(&c.schema, "schema", "", "constrain the output to a JSON Schema file")
	fs.Var(&c.stop, "stop", "stop generation at this text (repeatable)")
	fs.BoolVar(&c.think, "reasoning", false, "split <think>...</think> text from the answer and print it to stderr")
	fs.BoolVar(&c.json, "force-json", false, "constrain the output to valid JSON")
}

func (c *common) load() (*puna.Model, error) {
	if c.model == "" {
		return nil, errors.New("no model: pass -m model.gguf or set PUNA_MODEL")
	}
	cfg := puna.ModelConfig{}
	if c.verbose {
		cfg.Logger = slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}
	return puna.Load(c.model, cfg)
}

func (c *common) options() (puna.Options, error) {
	var s puna.Sampling
	switch strings.ToLower(c.preset) {
	case "precise":
		s = puna.Precise
	case "balanced", "":
		s = puna.Balanced
	case "creative":
		s = puna.Creative
	default:
		return puna.Options{}, fmt.Errorf("unknown preset %q", c.preset)
	}
	if c.temp >= 0 {
		s.Temperature = float32(c.temp)
	}
	o := puna.Options{MaxTokens: c.maxTok, Sampling: s, Threads: c.threads, Stop: c.stop, Reasoning: c.think}
	n := 0
	for _, set := range []bool{c.grammar != "", c.schema != "", c.json} {
		if set {
			n++
		}
	}
	if n > 1 {
		return puna.Options{}, errors.New("use only one of -grammar, -schema and -force-json")
	}
	switch {
	case c.grammar != "":
		b, err := os.ReadFile(c.grammar)
		if err != nil {
			return puna.Options{}, err
		}
		o.Grammar = string(b)
	case c.schema != "":
		b, err := os.ReadFile(c.schema)
		if err != nil {
			return puna.Options{}, err
		}
		o.JSONSchema = string(b)
	case c.json:
		o.Grammar = grammar.JSON
	}
	if c.seed >= 0 {
		sd := uint32(c.seed)
		o.Seed = &sd
	}
	return o, nil
}

func printStats(last puna.Chunk) {
	u := last.Usage
	fmt.Fprintf(os.Stderr, "[%s] prompt=%d (cached %d) completion=%d ttft=%s %.1f tok/s\n",
		last.Finish, u.PromptTokens, u.CachedTokens, u.CompletionTokens,
		u.TimeToFirstToken.Round(1e6), u.TokensPerSecond())
}

// stream prints a reply to stdout. Ctrl-C cancels the reply, not the program.
func stream(seq func(func(puna.Chunk, error) bool)) (puna.Chunk, error) {
	var last puna.Chunk
	var err error
	seq(func(c puna.Chunk, e error) bool {
		if e != nil {
			err = e
			return false
		}
		if c.Reasoning != "" {
			fmt.Fprint(os.Stderr, c.Reasoning)
		}
		fmt.Print(c.Text)
		last = c
		return true
	})
	fmt.Println()
	return last, err
}

func runCmd(args []string) error {
	var c common
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	c.register(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	prompt := strings.Join(fs.Args(), " ")
	if prompt == "" {
		b, err := io.ReadAll(os.Stdin)
		if err != nil {
			return err
		}
		prompt = strings.TrimRight(string(b), "\n")
	}
	opts, err := c.options()
	if err != nil {
		return err
	}
	m, err := c.load()
	if err != nil {
		return err
	}
	defer m.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	last, err := stream(m.Generate(ctx, prompt, opts))
	if err != nil {
		return err
	}
	if c.stats {
		printStats(last)
	}
	return nil
}

func chatCmd(args []string) error {
	var c common
	var system, template string
	var ctxSize int
	var drop bool
	fs := flag.NewFlagSet("chat", flag.ContinueOnError)
	c.register(fs)
	fs.StringVar(&system, "system", "", "system prompt")
	fs.StringVar(&template, "template", "", "chat template name or Jinja string (default: the model's own)")
	fs.IntVar(&ctxSize, "ctx", 0, "context size in tokens (0 = default)")
	fs.BoolVar(&drop, "drop-oldest", false, "drop the oldest messages instead of failing when the context is full")
	if err := fs.Parse(args); err != nil {
		return err
	}
	opts, err := c.options()
	if err != nil {
		return err
	}
	m, err := c.load()
	if err != nil {
		return err
	}
	defer m.Close()

	newChat := func() (*puna.Chat, error) {
		cfg := puna.ChatConfig{System: system, Template: template, ContextSize: ctxSize,
			Threads: c.threads, Options: opts}
		if drop {
			cfg.Window = puna.WindowDropOldest
		}
		return m.NewChat(cfg)
	}
	chat, err := newChat()
	if err != nil {
		return err
	}
	defer func() { chat.Close() }()

	fmt.Fprintf(os.Stderr, "%s\ncommands: /clear /save FILE /load FILE /exit  (Ctrl-C stops a reply)\n", m.Desc())
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 0, 1<<20), 1<<20)
	for {
		fmt.Fprint(os.Stderr, "> ")
		if !in.Scan() {
			return in.Err()
		}
		line := strings.TrimSpace(in.Text())
		switch {
		case line == "":
			continue
		case line == "/exit" || line == "/quit":
			return nil
		case line == "/clear":
			chat.Close()
			if chat, err = newChat(); err != nil {
				return err
			}
			fmt.Fprintln(os.Stderr, "conversation cleared")
			continue
		case strings.HasPrefix(line, "/save "):
			if err := saveTo(chat, strings.TrimSpace(line[6:])); err != nil {
				fmt.Fprintln(os.Stderr, "save:", err)
			}
			continue
		case strings.HasPrefix(line, "/load "):
			if err := loadFrom(chat, strings.TrimSpace(line[6:])); err != nil {
				fmt.Fprintln(os.Stderr, "load:", err)
			}
			continue
		case strings.HasPrefix(line, "/"):
			fmt.Fprintln(os.Stderr, "unknown command")
			continue
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		last, err := stream(chat.Send(ctx, line))
		stop()
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			continue
		}
		if c.stats {
			printStats(last)
		}
	}
}

func saveTo(c *puna.Chat, path string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return c.SaveTranscript(f)
}

func loadFrom(c *puna.Chat, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return c.LoadTranscript(f)
}
