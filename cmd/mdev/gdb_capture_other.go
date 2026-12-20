//go:build !linux

package main

import (
	"context"
	"fmt"
	"io"
)

func runGDBCapture(_ context.Context, _ []string, _, errs io.Writer) int {
	fmt.Fprintln(errs, "mdev gdb: capture requires Linux")
	return 2
}
