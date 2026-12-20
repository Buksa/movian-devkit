//go:build !linux

package main

// The orphan audit uses Linux procfs and subreaper support. Portable direct
// children still use exec.Cmd.Wait and named fixtures use their own stop.
func testProcessSetup() error              { return nil }
func reapTestProcesses() error             { return nil }
func checkTestProcesses(_, _ string) error { return nil }
