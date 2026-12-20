package main

// collectorIdentity is private launch-attached identity, not a PID supplied
// by a remote target or a process name search.
type collectorIdentity struct {
	Protocol      string `json:"protocol"`
	SessionID     string `json:"sessionId"`
	GDBPID        int    `json:"gdbPid"`
	InferiorPID   int    `json:"inferiorPid"`
	GDBStart      uint64 `json:"gdbStart"`
	InferiorStart uint64 `json:"inferiorStart"`
}

const collectorProtocol = "movian-devkit-gdb-collector-v1"
