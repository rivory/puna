package catalog

import (
	"fmt"
	"sort"

	"github.com/rivory/puna/hardware"
)

// Fit says how well a model fits the machine's memory.
type Fit string

const (
	Comfortable Fit = "comfortable" // leaves plenty of memory free
	Tight       Fit = "tight"       // fits, but little headroom
	TooBig      Fit = "too-big"     // does not fit in memory
	TooSlow     Fit = "too-slow"    // fits, but the estimated speed is below the minimum
)

// Constraints narrow and tune a recommendation. The zero value is sensible.
type Constraints struct {
	// Context is the window you plan to use, in tokens; 0 = 4096 (capped to the model's maximum).
	Context int
	// Tag, if set, keeps only entries with this tag (for example "chat" or "coder").
	Tag string
	// CommercialOnly keeps only models whose license allows commercial use.
	CommercialOnly bool
	// MinTokensPerSec drops models estimated to be slower than this; 0 = 5. Ignored when the
	// speed is unknown.
	MinTokensPerSec float64
	// IncludeUnsuitable also returns entries that are too big or too slow (ranked last).
	IncludeUnsuitable bool
}

// Recommendation is one ranked entry with the numbers behind the ranking.
type Recommendation struct {
	Entry       Entry
	Fit         Fit
	Context     int     // context size this estimate assumes
	NeedBytes   int64   // weights + KV cache + runtime overhead
	TokensPerS  float64 // estimated generation speed, 0 = unknown
	Reason      string  // short human explanation
	Provisional bool    // the speed estimate rests on provisional bandwidth data
}

const (
	overheadBytes        = 512 << 20 // compute buffers, tokenizer, runtime
	comfortableShare     = 0.70      // need <= 70% of usable memory
	defaultContext       = 4096
	defaultMinTokensPerS = 5.0
)

// Recommend ranks the catalog for the given machine. Models that fit in memory and are
// estimated fast enough come first: comfortable fits before tight ones, and within each, the
// largest model first. Unsuitable models (too big or too slow) are dropped unless
// Constraints.IncludeUnsuitable is set, and then come last. Speed is estimated as memory
// bandwidth divided by the model file size.
func (c *Catalog) Recommend(hw hardware.Info, cons Constraints) []Recommendation {
	minTPS := cons.MinTokensPerSec
	if minTPS == 0 {
		minTPS = defaultMinTokensPerS
	}
	var out []Recommendation
	for _, e := range c.Entries {
		if cons.Tag != "" && !e.HasTag(cons.Tag) {
			continue
		}
		if cons.CommercialOnly && !e.Commercial {
			continue
		}
		ctx := cons.Context
		if ctx <= 0 {
			ctx = defaultContext
		}
		ctx = min(ctx, e.ContextTrain)
		need := e.SizeBytes + int64(ctx)*e.KVBytesPerToken + overheadBytes
		r := Recommendation{Entry: e, Context: ctx, NeedBytes: need}
		usable := int64(hw.UsableBytes)
		switch {
		case need > usable:
			r.Fit = TooBig
			r.Reason = fmt.Sprintf("needs %.1f GB, only %.1f GB usable", gib(need), gib(usable))
		case float64(need) > comfortableShare*float64(usable):
			r.Fit = Tight
			r.Reason = fmt.Sprintf("needs %.1f GB of %.1f GB usable", gib(need), gib(usable))
		default:
			r.Fit = Comfortable
			r.Reason = fmt.Sprintf("needs %.1f GB of %.1f GB usable", gib(need), gib(usable))
		}
		if hw.BandwidthGBs > 0 {
			r.TokensPerS = hw.BandwidthGBs * 1e9 / float64(e.SizeBytes)
			r.Provisional = true
			if r.Fit != TooBig && r.TokensPerS < minTPS {
				r.Reason += fmt.Sprintf("; ~%.1f tok/s is below the %.0f tok/s minimum", r.TokensPerS, minTPS)
				r.Fit = TooBig
			}
		}
		if (r.Fit == TooBig || r.Fit == TooSlow) && !cons.IncludeUnsuitable {
			continue
		}
		out = append(out, r)
	}
	rank := func(f Fit) int {
		switch f {
		case Comfortable:
			return 0
		case Tight:
			return 1
		}
		return 2
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if unsuitable(a.Fit) != unsuitable(b.Fit) {
			return !unsuitable(a.Fit)
		}
		// among usable models, prefer the biggest one that is still comfortable
		if !unsuitable(a.Fit) && rank(a.Fit) != rank(b.Fit) {
			return rank(a.Fit) < rank(b.Fit)
		}
		return a.Entry.ParamsB > b.Entry.ParamsB
	})
	return out
}

func unsuitable(f Fit) bool { return f == TooBig || f == TooSlow }

func gib(b int64) float64 { return float64(b) / (1 << 30) }
