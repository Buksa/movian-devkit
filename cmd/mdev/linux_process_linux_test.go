package main

import (
	"strings"
	"testing"
)

func TestLinuxProcessParsersPreserveMissingTracerAndBirth(t *testing.T) {
	state, birth := parseLinuxProcessStat([]byte("42 (program (?) with spaces) S " + strings.Repeat("0 ", 18) + "987654"))
	if state != "S" || birth != "987654" {
		t.Fatalf("bad identity: %q %q", state, birth)
	}
	parent, tracer := parseLinuxProcessStatus([]byte("PPid:\t12\nTracerPid:\t0\n"))
	if parent != 12 || tracer != 0 {
		t.Fatalf("bad relationship: parent=%d tracer=%d", parent, tracer)
	}
	parent, tracer = parseLinuxProcessStatus([]byte("PPid:\t12\nTracerPid:\tunknown\n"))
	if parent != 12 || tracer != -1 {
		t.Fatalf("unknown tracer must not look untraced: parent=%d tracer=%d", parent, tracer)
	}
}
