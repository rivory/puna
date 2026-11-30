//go:build darwin

package hardware

import (
	"os/exec"
	"strconv"
	"strings"
)

func sysctl(name string) string {
	out, err := exec.Command("sysctl", "-n", name).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func detect(i *Info) error {
	i.Chip = sysctl("machdep.cpu.brand_string")
	i.Machine = sysctl("hw.model")
	if out, err := exec.Command("sw_vers", "-productVersion").Output(); err == nil {
		i.OSVersion = strings.TrimSpace(string(out))
	}
	if v, err := strconv.ParseUint(sysctl("hw.memsize"), 10, 64); err == nil {
		i.RAMBytes = v
	}
	if v, err := strconv.Atoi(sysctl("hw.physicalcpu")); err == nil && v > 0 {
		i.Cores = v
	}
	i.Unified = i.Arch == "arm64"
	i.AVX2 = sysctl("hw.optional.avx2_0") == "1"
	// macOS does not report "available" memory in a useful way; keep a fixed share for the
	// system and the app (Apple's own GPU limit is also about two thirds to three quarters).
	i.UsableBytes = i.RAMBytes * 7 / 10
	return nil
}
