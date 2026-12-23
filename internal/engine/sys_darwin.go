package engine

import (
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

var (
	pageSizeRe = regexp.MustCompile(`page size of (\d+) bytes`)
	vmLineRe   = regexp.MustCompile(`^Pages (free|inactive|speculative|purgeable):\s+(\d+)\.`)
)

func ram() (total, free int64) {
	n, err := unix.SysctlUint64("hw.memsize")
	if err != nil {
		return 0, 0
	}
	total = int64(n)
	// Free, inactive and purgeable pages can all be given to a new program at once.
	out, err := exec.Command("vm_stat").Output()
	if err != nil {
		return total, total / 2
	}
	page := int64(4096)
	if m := pageSizeRe.FindSubmatch(out); m != nil {
		page, _ = strconv.ParseInt(string(m[1]), 10, 64)
	}
	for _, l := range strings.Split(string(out), "\n") {
		if m := vmLineRe.FindStringSubmatch(l); m != nil {
			p, _ := strconv.ParseInt(m[2], 10, 64)
			free += p * page
		}
	}
	return total, min(free, total)
}

// queryGPU describes the Apple GPU. It shares the main memory, of which macOS lets it use
// about two thirds, or three quarters on machines with more than 36 GB.
func queryGPU() GPU {
	if runtime.GOARCH != "arm64" {
		return GPU{} // Intel Macs: the engine runs on the processor
	}
	total, free := ram()
	limit := total * 2 / 3
	if total > 36<<30 {
		limit = total * 3 / 4
	}
	name, _ := unix.Sysctl("machdep.cpu.brand_string")
	if name == "" {
		name = "Apple GPU"
	}
	return GPU{Name: name, Total: limit, Used: max(0, limit-free)}
}

func processRAM(pid int) int64 {
	out, err := exec.Command("ps", "-o", "rss=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return 0
	}
	kb, _ := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	return kb << 10
}
