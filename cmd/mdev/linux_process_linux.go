package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// PID is only a lookup key. These observations never grant authority to
// signal a process; callers use the private launch witness and a pinned handle.
func linuxProcessStat(pid int) (state, start string) {
	if pid < 2 {
		return "", ""
	}
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return "", ""
	}
	return parseLinuxProcessStat(b)
}

func parseLinuxProcessStat(b []byte) (state, start string) {
	// comm (field 2) may contain spaces or parentheses.
	i := strings.LastIndexByte(string(b), ')')
	if i < 0 {
		return "", ""
	}
	fields := strings.Fields(string(b[i+1:]))
	if len(fields) < 20 {
		return "", ""
	}
	return fields[0], fields[19] // state (field 3), starttime (field 22)
}

func parseLinuxProcessStatus(b []byte) (parent, tracer int) {
	parent, tracer = -1, -1
	for _, line := range strings.Split(string(b), "\n") {
		key, value, _ := strings.Cut(line, ":")
		if n, err := strconv.Atoi(strings.TrimSpace(value)); err == nil && n >= 0 {
			switch key {
			case "PPid":
				parent = n
			case "TracerPid":
				tracer = n
			}
		}
	}
	return parent, tracer
}
