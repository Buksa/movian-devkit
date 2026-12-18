//go:build !unix

package main

import (
	"context"
	"fmt"
	"io"
)

func runRuntimeSession(_ context.Context, _ []string, _ io.Writer, errs io.Writer) int {
	fmt.Fprintln(errs, "mdev: owned runtime sessions currently require Unix; attach to a separately started runtime instead")
	return 2
}
