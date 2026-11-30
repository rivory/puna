// Package hardware detects what the machine can offer a local model: memory, CPU and an
// estimate of memory bandwidth (which, more than anything, decides tokens per second).
// It uses only the standard library and works without cgo.
package hardware

import (
	"fmt"
	"runtime"
)

// Accelerator is the compute backend a model would run on.
type Accelerator string

const (
	// CPU is the only backend cria supports today. Metal and CUDA will be added here.
	CPU Accelerator = "cpu"
)

// Info describes the machine.
type Info struct {
	OS          string      // runtime.GOOS
	Arch        string      // runtime.GOARCH
	OSVersion   string      // e.g. "26.6.2" on macOS, the PRETTY_NAME on Linux
	Machine     string      // hardware model, e.g. "MacBookPro16,1"; empty when unknown
	Chip        string      // CPU / SoC brand string, e.g. "Apple M2 Pro"
	Cores       int         // physical cores when known, else logical
	RAMBytes    uint64      // total physical memory
	UsableBytes uint64      // memory a model can safely use (leaves room for the OS and the app)
	Accelerator Accelerator // backend used for the estimates below
	Unified     bool        // CPU and GPU share memory (Apple Silicon)
	AVX2        bool        // x86 only; cria requires it on x86
	// BandwidthGBs is an estimate of usable memory bandwidth for the Accelerator, in GB/s.
	// 0 means unknown. BandwidthSource says where the number comes from.
	BandwidthGBs    float64
	BandwidthSource string
}

// String is a one-line summary.
func (i Info) String() string {
	return fmt.Sprintf("%s (%d cores), %.0f GB RAM (%.0f GB usable), ~%.0f GB/s [%s], %s/%s",
		i.Chip, i.Cores, gb(i.RAMBytes), gb(i.UsableBytes), i.BandwidthGBs, i.BandwidthSource, i.OS, i.Arch)
}

func gb(b uint64) float64 { return float64(b) / (1 << 30) }

// Detect inspects the current machine. Fields that cannot be determined are left zero;
// Detect only fails when it cannot find the amount of memory at all.
func Detect() (Info, error) {
	info := Info{OS: runtime.GOOS, Arch: runtime.GOARCH, Accelerator: CPU, Cores: runtime.NumCPU()}
	if err := detect(&info); err != nil {
		return info, err
	}
	if info.RAMBytes == 0 {
		return info, fmt.Errorf("hardware: could not determine system memory on %s", runtime.GOOS)
	}
	if info.UsableBytes == 0 {
		info.UsableBytes = info.RAMBytes * 7 / 10
	}
	info.BandwidthGBs, info.BandwidthSource = estimateBandwidth(info)
	return info, nil
}
