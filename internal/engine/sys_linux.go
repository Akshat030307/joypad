package engine

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

func ram() (total, free int64) {
	b, _ := os.ReadFile("/proc/meminfo")
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) > 1 {
			kb, _ := strconv.ParseInt(f[1], 10, 64)
			switch f[0] {
			case "MemTotal:":
				total = kb << 10
			case "MemAvailable:":
				free = kb << 10
			}
		}
	}
	return
}

func queryGPU() GPU { return queryNVIDIA() }

// processRAM is the memory a process has resident.
func processRAM(pid int) int64 {
	b, _ := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) >= 2 && f[0] == "VmRSS:" {
			kb, _ := strconv.ParseInt(f[1], 10, 64)
			return kb << 10
		}
	}
	return 0
}
