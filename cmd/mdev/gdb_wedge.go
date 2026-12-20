package main

import _ "embed"

//go:embed gdb_wedge_bridge.py
var gdbWedgeBridge []byte

// This is a launch witness captured by mdev, never a PID picked by scanning.
type gdbWedgeTarget struct {
	PID       int
	Start     string
	Collector bool
	SessionID string
	GDBPID    int
	GDBStart  string
	Debugger  string
	Verify    func() error
}

type gdbWedgeResult struct {
	Status      string `json:"status"`
	Source      string `json:"source"`
	Detail      string `json:"detail"`
	DumpPath    string `json:"dump_path,omitempty"`
	PID         int    `json:"pid,omitempty"`
	FrameCount  int    `json:"frame_count"`
	ThreadCount int    `json:"thread_count"`
	TargetAlive bool   `json:"target_alive"`
	StillTraced bool   `json:"still_traced"`
	Released    bool   `json:"debugger_released"`
}
