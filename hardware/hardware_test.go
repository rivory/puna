package hardware

import "testing"

func TestDetect(t *testing.T) {
	i, err := Detect()
	if err != nil {
		t.Fatal(err)
	}
	if i.RAMBytes == 0 || i.UsableBytes == 0 || i.UsableBytes > i.RAMBytes {
		t.Fatalf("bad memory numbers: %+v", i)
	}
	if i.Cores <= 0 || i.Accelerator != CPU || i.BandwidthGBs <= 0 || i.BandwidthSource == "" {
		t.Fatalf("bad info: %+v", i)
	}
	t.Log(i)
}

func TestBandwidthRules(t *testing.T) {
	cases := []struct {
		chip string
		want float64
	}{
		{"Apple M1", 68 * cpuEfficiency},
		{"Apple M2 Pro", 200 * cpuEfficiency},
		{"Apple M3 Max", 300 * cpuEfficiency},
		{"Apple M9", defaultAppleGBs * cpuEfficiency},
		{"Apple M4", 120 * cpuEfficiency},
	}
	for _, c := range cases {
		got, _ := estimateBandwidth(Info{Chip: c.chip, Unified: true})
		if got != c.want {
			t.Errorf("%s: got %v want %v", c.chip, got, c.want)
		}
	}
	if g, _ := estimateBandwidth(Info{Chip: "Intel(R) Core(TM) i7", RAMBytes: 32 << 30, Cores: 6}); g != defaultX86GBs*cpuEfficiency {
		t.Errorf("x86 default = %v", g)
	}
	if g, _ := estimateBandwidth(Info{Chip: "AMD EPYC", RAMBytes: 256 << 30, Cores: 64}); g != defaultServerGBs*cpuEfficiency {
		t.Errorf("server default = %v", g)
	}
}
