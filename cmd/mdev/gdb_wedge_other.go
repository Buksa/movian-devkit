//go:build !linux

package main

import "context"

func gdbWedgeObserve(gdbWedgeTarget) (bool, bool) { return false, false }

func gdbWedgeCapture(_ context.Context, _, _ string, t gdbWedgeTarget) gdbWedgeResult {
	return gdbWedgeResult{PID: t.PID, Status: "unsupported", Source: "none", Detail: "GDB smoke capture requires Linux procfs and launch identity; use external crash diagnostics on this platform"}
}
