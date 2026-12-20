//go:build !linux

package main

import (
	"context"
	"fmt"
	"io"
)

func runGDBScenario(_ context.Context, _ []string, _, errs io.Writer) int {
	fmt.Fprintln(errs, "mdev gdb scenario: live owned GDB scenarios currently require Linux")
	return 2
}
