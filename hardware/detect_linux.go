//go:build linux

package hardware

import (
	"bufio"
	"os"
	"strconv"
	"strings"
)

func detect(i *Info) error {
	if b, err := os.ReadFile("/sys/devices/virtual/dmi/id/product_name"); err == nil {
		i.Machine = strings.TrimSpace(string(b))
	}
	if b, err := os.ReadFile("/etc/os-release"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if v, ok := strings.CutPrefix(line, "PRETTY_NAME="); ok {
				i.OSVersion = strings.Trim(v, `"`)
			}
		}
	}
	var avail uint64
	if f, err := os.Open("/proc/meminfo"); err == nil {
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			k, v, ok := strings.Cut(sc.Text(), ":")
			if !ok {
				continue
			}
			fields := strings.Fields(v)
			if len(fields) == 0 {
				continue
			}
			kb, _ := strconv.ParseUint(fields[0], 10, 64)
			switch k {
			case "MemTotal":
				i.RAMBytes = kb << 10
			case "MemAvailable":
				avail = kb << 10
			}
		}
	}
	if f, err := os.Open("/proc/cpuinfo"); err == nil {
		defer f.Close()
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
		cores := map[string]struct{}{}
		var phys string
		for sc.Scan() {
			k, v, ok := strings.Cut(sc.Text(), ":")
			if !ok {
				continue
			}
			k, v = strings.TrimSpace(k), strings.TrimSpace(v)
			switch k {
			case "model name", "Model", "Hardware":
				if i.Chip == "" {
					i.Chip = v
				}
			case "physical id":
				phys = v
			case "core id":
				cores[phys+"/"+v] = struct{}{}
			case "flags":
				for _, fl := range strings.Fields(v) {
					if fl == "avx2" {
						i.AVX2 = true
					}
				}
			}
		}
		if len(cores) > 0 {
			i.Cores = len(cores)
		}
	}
	// Free memory now, but never plan with more than 80% of the total.
	i.UsableBytes = i.RAMBytes * 8 / 10
	if avail > 0 && avail < i.UsableBytes {
		i.UsableBytes = avail
	}
	return nil
}
