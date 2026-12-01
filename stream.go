package puna

import "strings"

// outFilter post-processes the text a model produces, one piece at a time:
//
//  1. optionally splits <think>...</think> reasoning from the answer, and
//  2. cuts the answer at the first stop sequence.
//
// Text that might be the start of a tag or of a stop sequence is held back until the next
// piece shows what it is, so tags and stop sequences split across tokens are handled and a
// stop sequence is never partly emitted.
type outFilter struct {
	stops     []string
	reasoning bool

	inThink bool
	tagBuf  string // held back: possible partial <think> / </think>
	stopBuf string // held back: possible partial stop sequence
	hit     bool   // a stop sequence was found; everything after it is dropped
}

const (
	thinkOpen  = "<think>"
	thinkClose = "</think>"
)

// push consumes a piece of model text and returns what can be emitted now. stop is true when
// a stop sequence was reached: generation should end.
func (f *outFilter) push(s string) (answer, reason string, stop bool) {
	if f.hit {
		return "", "", true
	}
	if !f.reasoning {
		a := f.answer(s)
		return a, "", f.hit
	}
	f.tagBuf += s
	var ans, rsn strings.Builder
	for {
		tag := thinkOpen
		if f.inThink {
			tag = thinkClose
		}
		if i := strings.Index(f.tagBuf, tag); i >= 0 {
			f.emit(f.tagBuf[:i], &ans, &rsn)
			f.tagBuf = f.tagBuf[i+len(tag):]
			f.inThink = !f.inThink
			continue
		}
		h := partialSuffix(f.tagBuf, []string{tag})
		f.emit(f.tagBuf[:len(f.tagBuf)-h], &ans, &rsn)
		f.tagBuf = f.tagBuf[len(f.tagBuf)-h:]
		break
	}
	return ans.String(), rsn.String(), f.hit
}

// flush releases held-back text at the end of generation.
func (f *outFilter) flush() (answer, reason string) {
	var ans, rsn strings.Builder
	if !f.hit {
		f.emit(f.tagBuf, &ans, &rsn)
		f.tagBuf = ""
		if !f.hit {
			ans.WriteString(f.stopBuf)
		}
		f.stopBuf = ""
	}
	return ans.String(), rsn.String()
}

func (f *outFilter) emit(text string, ans, rsn *strings.Builder) {
	if text == "" || f.hit {
		return
	}
	if f.inThink {
		rsn.WriteString(text)
		return
	}
	ans.WriteString(f.answer(text))
}

// answer applies the stop sequences to answer text.
func (f *outFilter) answer(s string) string {
	if len(f.stops) == 0 {
		return s
	}
	f.stopBuf += s
	cut := -1
	for _, st := range f.stops {
		if st == "" {
			continue
		}
		if i := strings.Index(f.stopBuf, st); i >= 0 && (cut < 0 || i < cut) {
			cut = i
		}
	}
	if cut >= 0 {
		out := f.stopBuf[:cut]
		f.stopBuf = ""
		f.hit = true
		return out
	}
	h := partialSuffix(f.stopBuf, f.stops)
	out := f.stopBuf[:len(f.stopBuf)-h]
	f.stopBuf = f.stopBuf[len(f.stopBuf)-h:]
	return out
}

// partialSuffix is the length of the longest suffix of s that is a proper prefix of one of
// the patterns (so it could still turn into a full match).
func partialSuffix(s string, patterns []string) int {
	best := 0
	for _, p := range patterns {
		for k := min(len(p)-1, len(s)); k > best; k-- {
			if strings.HasSuffix(s, p[:k]) {
				best = k
				break
			}
		}
	}
	return best
}
