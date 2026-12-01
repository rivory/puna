package puna

import (
	"strings"
	"testing"
)

// feed pushes the pieces through a filter and returns the concatenated outputs.
func feed(f *outFilter, pieces ...string) (ans, rsn string, stopped bool) {
	var a, r strings.Builder
	for _, p := range pieces {
		x, y, st := f.push(p)
		a.WriteString(x)
		r.WriteString(y)
		if st {
			stopped = true
			break
		}
	}
	if !stopped {
		x, y := f.flush()
		a.WriteString(x)
		r.WriteString(y)
	}
	return a.String(), r.String(), stopped
}

func TestStopSequences(t *testing.T) {
	cases := []struct {
		name    string
		stops   []string
		pieces  []string
		want    string
		stopped bool
	}{
		{"none", nil, []string{"abc", "def"}, "abcdef", false},
		{"in one piece", []string{"END"}, []string{"hello END world"}, "hello ", true},
		{"split across pieces", []string{"END"}, []string{"hello E", "N", "D world"}, "hello ", true},
		{"partial then diverges", []string{"END"}, []string{"hello E", "NX more"}, "hello ENX more", false},
		{"partial at end is flushed", []string{"END"}, []string{"hello EN"}, "hello EN", false},
		{"earliest of several", []string{"zz", "b"}, []string{"aabzz"}, "aa", true},
		{"newline stop", []string{"\n\n"}, []string{"one", "\n", "\ntwo"}, "one", true},
		{"empty stop ignored", []string{""}, []string{"abc"}, "abc", false},
		{"stop at the very start", []string{"X"}, []string{"Xabc"}, "", true},
	}
	for _, c := range cases {
		got, _, stopped := feed(&outFilter{stops: c.stops}, c.pieces...)
		if got != c.want || stopped != c.stopped {
			t.Errorf("%s: got %q stopped=%v, want %q stopped=%v", c.name, got, stopped, c.want, c.stopped)
		}
	}
}

func TestReasoningSplit(t *testing.T) {
	cases := []struct {
		name         string
		pieces       []string
		wantA, wantR string
	}{
		{"plain answer", []string{"just ", "text"}, "just text", ""},
		{"think then answer", []string{"<think>why</think>because"}, "because", "why"},
		{"tags split across pieces", []string{"<th", "ink>re", "ason</thi", "nk>answer"}, "answer", "reason"},
		{"text before the tag", []string{"pre <think>r</think> post"}, "pre  post", "r"},
		{"two blocks", []string{"<think>a</think>X<think>b</think>Y"}, "XY", "ab"},
		{"unclosed think is all reasoning", []string{"<think>still thinking"}, "", "still thinking"},
		{"lone angle bracket is text", []string{"a < b and <", "b"}, "a < b and <b", ""},
		{"partial tag at end is flushed", []string{"answer <thi"}, "answer <thi", ""},
	}
	for _, c := range cases {
		a, r, _ := feed(&outFilter{reasoning: true}, c.pieces...)
		if a != c.wantA || r != c.wantR {
			t.Errorf("%s: answer %q reasoning %q, want %q / %q", c.name, a, r, c.wantA, c.wantR)
		}
	}
}

func TestReasoningOffLeavesTagsAlone(t *testing.T) {
	a, r, _ := feed(&outFilter{}, "<think>x</think>y")
	if a != "<think>x</think>y" || r != "" {
		t.Fatalf("got %q / %q", a, r)
	}
}

func TestStopAppliesToAnswerNotReasoning(t *testing.T) {
	a, r, stopped := feed(&outFilter{reasoning: true, stops: []string{"STOP"}}, "<think>a STOP b</think>ans STOP more")
	if a != "ans " || r != "a STOP b" || !stopped {
		t.Fatalf("got %q / %q stopped=%v", a, r, stopped)
	}
}

func TestSamplingFromMeta(t *testing.T) {
	get := func(m map[string]string) func(string) (string, bool) {
		return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
	}
	if _, ok := samplingFromMeta(get(map[string]string{"general.name": "x"})); ok {
		t.Fatal("no sampling keys must report not found")
	}
	s, ok := samplingFromMeta(get(map[string]string{
		"general.sampling.temp": "0.6", "general.sampling.top_k": "20", "general.sampling.top_p": "0.95"}))
	if !ok || s.Temperature != 0.6 || s.TopK != 20 || s.TopP != 0.95 || s.MinP != Balanced.MinP {
		t.Fatalf("got %+v ok=%v (min_p should keep the Balanced value)", s, ok)
	}
	if _, ok := samplingFromMeta(get(map[string]string{"general.sampling.temp": "not-a-number"})); ok {
		t.Fatal("unparsable values must be ignored")
	}
}
