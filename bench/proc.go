package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// usage is the memory and CPU time of a process and its children, without
// the benchmark's own programs in the panes.
type usage struct {
	pssKB int64
	cpu   time.Duration
}

func measure(pid int) usage {
	var u usage
	if pid == 0 {
		return u
	}
	dir := "/proc/" + strconv.Itoa(pid)
	if exe, _ := os.Readlink(dir + "/exe"); exe != self {
		if b, err := os.ReadFile(dir + "/smaps_rollup"); err == nil {
			for _, l := range strings.Split(string(b), "\n") {
				if f := strings.Fields(l); len(f) > 1 && f[0] == "Pss:" {
					u.pssKB, _ = strconv.ParseInt(f[1], 10, 64)
				}
			}
		}
		if b, err := os.ReadFile(dir + "/stat"); err == nil {
			f := strings.Fields(string(b[strings.LastIndexByte(string(b), ')')+1:]))
			ut, _ := strconv.Atoi(f[11])
			st, _ := strconv.Atoi(f[12])
			u.cpu = time.Duration(ut+st) * 10 * time.Millisecond // USER_HZ is 100
		}
	}
	tasks, _ := filepath.Glob(dir + "/task/*/children")
	for _, t := range tasks {
		b, _ := os.ReadFile(t)
		for _, s := range strings.Fields(string(b)) {
			c, _ := strconv.Atoi(s)
			cu := measure(c)
			u.pssKB += cu.pssKB
			u.cpu += cu.cpu
		}
	}
	return u
}
