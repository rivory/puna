package catalog

import (
	"strings"
	"testing"

	"github.com/rivory/puna/hardware"
)

func TestDefaultIsValid(t *testing.T) {
	c := Default()
	if len(c.Entries) == 0 {
		t.Fatal("empty default catalog")
	}
	if e, ok := c.Get("smollm2-135m-instruct"); !ok || e.SizeBytes != 105454432 {
		t.Fatalf("smollm2 entry = %+v %v", e, ok)
	}
}

func TestLoadRejectsBadEntries(t *testing.T) {
	bad := []string{
		`{"version":1,"entries":[{"id":"a"}]}`,
		`{"version":1,"entries":[{"id":"a","bogus":1}]}`,
		`not json`,
	}
	for _, b := range bad {
		if _, err := Load(strings.NewReader(b)); err == nil {
			t.Errorf("Load(%q) succeeded", b)
		}
	}
}

func mac(ramGB uint64, gbs float64) hardware.Info {
	return hardware.Info{RAMBytes: ramGB << 30, UsableBytes: ramGB << 30 * 7 / 10, BandwidthGBs: gbs, Cores: 8}
}

func ids(rs []Recommendation) []string {
	var out []string
	for _, r := range rs {
		out = append(out, r.Entry.ID)
	}
	return out
}

func TestRecommendScalesWithHardware(t *testing.T) {
	c := Default()
	small := c.Recommend(mac(8, 50), Constraints{})
	big := c.Recommend(mac(64, 150), Constraints{})
	if len(small) == 0 || len(big) == 0 {
		t.Fatalf("no recommendations: %v / %v", ids(small), ids(big))
	}
	if small[0].Entry.ParamsB >= big[0].Entry.ParamsB {
		t.Fatalf("8 GB pick %s should be smaller than 64 GB pick %s", small[0].Entry.ID, big[0].Entry.ID)
	}
	for _, r := range small {
		if r.Fit == TooBig || r.Fit == TooSlow || r.NeedBytes > int64(8<<30*7/10) {
			t.Errorf("8 GB machine got unsuitable %s (%s)", r.Entry.ID, r.Reason)
		}
	}
}

func TestRecommendFilters(t *testing.T) {
	c := Default()
	rs := c.Recommend(mac(64, 150), Constraints{Tag: "coder"})
	if len(rs) == 0 || !rs[0].Entry.HasTag("coder") {
		t.Fatalf("coder filter: %v", ids(rs))
	}
	for _, r := range c.Recommend(mac(64, 150), Constraints{CommercialOnly: true}) {
		if !r.Entry.Commercial {
			t.Errorf("non-commercial %s returned", r.Entry.ID)
		}
	}
}

func TestRecommendSpeedAndUnsuitable(t *testing.T) {
	c := Default()
	// slow memory: big models fall below the speed floor
	slow := c.Recommend(mac(64, 20), Constraints{})
	for _, r := range slow {
		if r.TokensPerS < 5 {
			t.Errorf("%s at %.1f tok/s should be excluded", r.Entry.ID, r.TokensPerS)
		}
	}
	all := c.Recommend(mac(8, 50), Constraints{IncludeUnsuitable: true})
	if len(all) != len(c.Entries) {
		t.Fatalf("IncludeUnsuitable returned %d of %d", len(all), len(c.Entries))
	}
	if f := all[len(all)-1].Fit; f != TooBig && f != TooSlow {
		t.Error("unsuitable entries should be ranked last")
	}
}

func TestContextAffectsMemory(t *testing.T) {
	c := Default()
	e, _ := c.Get("phi-3.5-mini-instruct")
	hw := mac(16, 100)
	a := (&Catalog{Entries: []Entry{e}}).Recommend(hw, Constraints{Context: 2048, IncludeUnsuitable: true})[0]
	b := (&Catalog{Entries: []Entry{e}}).Recommend(hw, Constraints{Context: 32768, IncludeUnsuitable: true})[0]
	if b.NeedBytes <= a.NeedBytes {
		t.Fatalf("longer context should need more memory: %d vs %d", a.NeedBytes, b.NeedBytes)
	}
}
