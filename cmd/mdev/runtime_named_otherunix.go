//go:build unix && !linux

package main

import (
	"context"
	"net"
)

func runtimeOwnedHTTPPort(context.Context, int) int { return 0 }

const namedUsesSystemName = true

func namedProcessStart(int) string { return "" }

func dialNamedRuntime(ctx context.Context, address string, state runtimeNamedState, check func() error) (net.Conn, error) {
	return dialNamedWitness(ctx, address, state.Witness, check)
}
