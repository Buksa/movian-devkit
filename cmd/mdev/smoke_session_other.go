//go:build !unix

package main

import (
	"context"
	"errors"
)

func smokeNamedSession(context.Context, attachOptions, smokeLaunch, []string, *smokeDiagnosticTarget) (attachedTarget, func() error, error) {
	return attachedTarget{}, nil, errors.New("named smoke sessions are unavailable on this platform; use an explicit witnessed target")
}
