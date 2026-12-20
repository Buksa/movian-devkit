//go:build !linux

package main

import (
	"context"
	"errors"
	"os/exec"
)

func collectorCommand(_, _, _, _ string, _ []string, _ string) (*exec.Cmd, error) {
	return nil, errors.New("launch-attached GDB collector requires Linux procfs and Python-enabled GDB")
}

func collectorReady(context.Context, string, string, int) (collectorIdentity, error) {
	return collectorIdentity{}, errors.New("launch-attached GDB collector requires Linux procfs")
}

func collectorAcknowledge(string, collectorIdentity, ...bool) error {
	return errors.New("launch-attached GDB collector requires Linux procfs")
}

func collectorRecordExit(string, string, int, string) error { return nil }
func collectorPrune(string, string) error                   { return nil }
