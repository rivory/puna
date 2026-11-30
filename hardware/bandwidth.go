package hardware

import (
	"regexp"
	"strings"
)

// Token generation is limited by how fast the weights can be streamed from memory, so
// memory bandwidth is the best single predictor of tokens per second.
//
// The numbers below are PROVISIONAL: nominal vendor figures, conservative where a chip name
// covers several configurations (for example "M3 Max" ships with 300 and 400 GB/s). They are
// multiplied by an efficiency factor because the CPU path of llama.cpp does not reach the
// full bandwidth. Replace them with measurements as they become available.

// cpuEfficiency is the share of nominal bandwidth the CPU backend is assumed to reach.
const cpuEfficiency = 0.5

type chipRule struct {
	re   *regexp.Regexp
	gbs  float64
	note string
}

func rule(pattern string, gbs float64, note string) chipRule {
	return chipRule{regexp.MustCompile(pattern), gbs, note}
}

// Order matters: more specific variants first.
var appleChips = []chipRule{
	rule(`(?i)apple m1 ultra`, 800, "Apple M1 Ultra, vendor spec"),
	rule(`(?i)apple m2 ultra`, 800, "Apple M2 Ultra, vendor spec"),
	rule(`(?i)apple m[1-2] max`, 400, "Apple M1/M2 Max, vendor spec"),
	rule(`(?i)apple m3 max`, 300, "Apple M3 Max, lower variant"),
	rule(`(?i)apple m4 max`, 410, "Apple M4 Max, lower variant"),
	rule(`(?i)apple m[1-2] pro`, 200, "Apple M1/M2 Pro, vendor spec"),
	rule(`(?i)apple m3 pro`, 150, "Apple M3 Pro, vendor spec"),
	rule(`(?i)apple m4 pro`, 273, "Apple M4 Pro, vendor spec"),
	rule(`(?i)apple m1\b`, 68, "Apple M1, vendor spec"),
	rule(`(?i)apple m[2-3]\b`, 100, "Apple M2/M3, vendor spec"),
	rule(`(?i)apple m4\b`, 120, "Apple M4, vendor spec"),
}

// Conservative defaults when the chip is not in the table.
const (
	defaultAppleGBs  = 100.0 // unknown Apple Silicon
	defaultX86GBs    = 35.0  // dual-channel DDR4/DDR5 desktop or laptop
	defaultServerGBs = 100.0 // many cores / lots of RAM, assume several memory channels
	serverRAMBytes   = 96 << 30
)

func estimateBandwidth(i Info) (float64, string) {
	if i.Unified || strings.Contains(strings.ToLower(i.Chip), "apple") {
		for _, r := range appleChips {
			if r.re.MatchString(i.Chip) {
				return r.gbs * cpuEfficiency, r.note + ", x0.5 CPU efficiency (provisional)"
			}
		}
		return defaultAppleGBs * cpuEfficiency, "unknown Apple chip, default (provisional)"
	}
	if i.RAMBytes >= serverRAMBytes && i.Cores >= 16 {
		return defaultServerGBs * cpuEfficiency, "server-class machine, assumed memory channels (provisional)"
	}
	return defaultX86GBs * cpuEfficiency, "assumed dual-channel DDR (provisional)"
}
