package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"runtime/debug"
	"slices"
	"time"

	"github.com/rivory/puna"
	"github.com/rivory/puna/hardware"
)

const benchPrompt = "Write a short story about a robot who learns to paint."

// benchReport is what `puna bench` prints; it is also what contributors paste into
// docs/measurements.md or an issue.
type benchReport struct {
	Date        string  `json:"date"`
	Puna        string  `json:"puna"`
	Cria        string  `json:"cria"`
	OS          string  `json:"os"`
	OSVersion   string  `json:"osVersion"`
	Machine     string  `json:"machine"`
	Arch        string  `json:"arch"`
	Chip        string  `json:"chip"`
	Cores       int     `json:"cores"`
	RAMGB       float64 `json:"ramGB"`
	Model       string  `json:"model"`
	ModelGB     float64 `json:"modelGB"`
	Runs        int     `json:"runs"`
	GenTokens   int     `json:"genTokens"`
	TokPerSec   float64 `json:"tokPerSec"`    // median
	TokPerSecLo float64 `json:"tokPerSecMin"` // slowest run
	TokPerSecHi float64 `json:"tokPerSecMax"` // fastest run
	TTFTMillis  int64   `json:"ttftMs"`       // median
	EstTokPerS  float64 `json:"estTokPerSec"` // what `puna recommend` would predict
}

func benchCmd(args []string) error {
	var c common
	fs := flag.NewFlagSet("bench", flag.ContinueOnError)
	c.register(fs)
	runs := fs.Int("runs", 3, "measured runs (one extra warm-up run is not counted)")
	n := fs.Int("tokens", 128, "tokens to generate per run")
	asJSON := fs.Bool("json", false, "print the report as one JSON line instead of Markdown")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *runs < 1 || *n < 8 {
		return fmt.Errorf("need -runs >= 1 and -tokens >= 8")
	}
	hw, err := hardware.Detect()
	if err != nil {
		return err
	}
	st, err := os.Stat(c.model)
	if err != nil {
		return fmt.Errorf("model: %w", err)
	}
	m, err := c.load()
	if err != nil {
		return err
	}
	defer m.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	opts := puna.Options{MaxTokens: *n, Sampling: puna.Sampling{Temperature: 0}}

	var tps []float64
	var ttft []time.Duration
	var gen int
	for attempts := 0; len(tps) < *runs; attempts++ {
		// attempt 0 warms up (loads the weights into memory) and is not counted
		if attempts > 3**runs {
			return fmt.Errorf("the model keeps stopping before %d tokens; try a longer -tokens prompt or another model", *n/2)
		}
		_, last, err := puna.Collect(m.Generate(ctx, benchPrompt, opts))
		if err != nil {
			return err
		}
		u := last.Usage
		switch {
		case attempts == 0:
			fmt.Fprintf(os.Stderr, "warm-up: %.1f tok/s\n", u.TokensPerSecond())
		case u.CompletionTokens < *n/2:
			fmt.Fprintf(os.Stderr, "skipped: the model stopped after %d tokens\n", u.CompletionTokens)
		default:
			tps = append(tps, u.TokensPerSecond())
			ttft = append(ttft, u.TimeToFirstToken)
			gen = u.CompletionTokens
			fmt.Fprintf(os.Stderr, "run %d/%d: %.1f tok/s\n", len(tps), *runs, u.TokensPerSecond())
		}
	}
	slices.Sort(tps)
	slices.Sort(ttft)
	r := benchReport{
		Date: time.Now().UTC().Format("2006-01-02"), Puna: revision(), Cria: criaVersion(),
		OS: hw.OS, OSVersion: hw.OSVersion, Machine: hw.Machine, Arch: hw.Arch, Chip: hw.Chip, Cores: hw.Cores, RAMGB: float64(hw.RAMBytes) / (1 << 30),
		Model: baseName(c.model), ModelGB: float64(st.Size()) / (1 << 30), Runs: *runs, GenTokens: gen,
		TokPerSec: tps[len(tps)/2], TokPerSecLo: tps[0], TokPerSecHi: tps[len(tps)-1],
		TTFTMillis: ttft[len(ttft)/2].Milliseconds(),
		EstTokPerS: hw.BandwidthGBs * 1e9 / float64(st.Size()),
	}
	if *asJSON {
		return json.NewEncoder(os.Stdout).Encode(r)
	}
	fmt.Printf("| %s | %s | %s | %s %s/%s | %d | %.0f GB | %s (%.1f GB) | %.1f (%.1f-%.1f) | %.0f | %d | %s | %s |\n",
		r.Date, r.Machine, r.Chip, r.OS, r.OSVersion, r.Arch, r.Cores, r.RAMGB, r.Model, r.ModelGB,
		r.TokPerSec, r.TokPerSecLo, r.TokPerSecHi, r.EstTokPerS, r.TTFTMillis, r.Puna, r.Cria)
	return nil
}

func baseName(p string) string {
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] == '/' || p[i] == '\\' {
			return p[i+1:]
		}
	}
	return p
}

func revision() string {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	rev, dirty := "", ""
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			if len(s.Value) >= 7 {
				rev = s.Value[:7]
			}
		case "vcs.modified":
			if s.Value == "true" {
				dirty = "+dirty"
			}
		}
	}
	if rev == "" {
		return "unknown"
	}
	return rev + dirty
}

// criaVersion is the cria module version this binary was built with ("(local)" when it was
// replaced by a local checkout through go.work or a replace directive).
func criaVersion() string {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	for _, d := range bi.Deps {
		if d.Path == "github.com/rivory/cria" {
			if d.Replace != nil {
				return d.Version + " (local)"
			}
			return d.Version
		}
	}
	return "unknown"
}
