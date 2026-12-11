package state

import (
	"os"
	"runtime"
	"strconv"
	"strings"
)

// ReadProcessMemoryMB returns the current process resident set size (RSS) in MiB
// and the effective container/system memory limit in MiB (or 0 if unbounded/unknown).
func ReadProcessMemoryMB() (rssMB, memLimitMB int64) {
	if runtime.GOOS == "linux" {
		if raw, err := os.ReadFile("/proc/self/statm"); err == nil {
			fields := strings.Fields(string(raw))
			if len(fields) >= 2 {
				if pages, pErr := strconv.ParseInt(fields[1], 10, 64); pErr == nil && pages > 0 {
					rssMB = (pages * int64(os.Getpagesize())) / (1024 * 1024)
				}
			}
		}
		memLimitMB = readLinuxMemLimitMB()
	}

	if rssMB <= 0 {
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		rssMB = int64(ms.Sys / (1024 * 1024))
		if rssMB < 1 {
			rssMB = 1
		}
	}
	return rssMB, memLimitMB
}

func readLinuxMemLimitMB() int64 {
	// Cgroup v2 memory.max
	if raw, err := os.ReadFile("/sys/fs/cgroup/memory.max"); err == nil {
		s := strings.TrimSpace(string(raw))
		if s != "" && s != "max" {
			if bytes, pErr := strconv.ParseInt(s, 10, 64); pErr == nil && bytes > 0 && bytes < (1<<50) {
				return bytes / (1024 * 1024)
			}
		}
	}
	// Cgroup v1 memory.limit_in_bytes
	if raw, err := os.ReadFile("/sys/fs/cgroup/memory/memory.limit_in_bytes"); err == nil {
		s := strings.TrimSpace(string(raw))
		if bytes, pErr := strconv.ParseInt(s, 10, 64); pErr == nil && bytes > 0 && bytes < (1<<50) {
			return bytes / (1024 * 1024)
		}
	}
	// Fallback to host MemTotal from /proc/meminfo
	if raw, err := os.ReadFile("/proc/meminfo"); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			if strings.HasPrefix(line, "MemTotal:") {
				fields := strings.Fields(line)
				if len(fields) >= 2 {
					if kb, pErr := strconv.ParseInt(fields[1], 10, 64); pErr == nil && kb > 0 {
						return kb / 1024
					}
				}
			}
		}
	}
	return 0
}
