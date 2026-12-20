package main

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
)

func runGDBCapture(ctx context.Context, args []string, out, errs io.Writer) int {
	var receipt runtimeNamedReceipt
	code := runRuntimeSessionWithReceipt(ctx, append([]string{"run", "--gdb-collector"}, args...), out, errs, &receipt)
	// Keep the public JSON contract redacted, but return the output to the
	// caller who explicitly requested capture (never its control descriptor).
	if code == 0 && receipt.CollectorDir != "" {
		fmt.Fprintln(errs, "mdev gdb: lifecycle trace:", filepath.Join(receipt.CollectorDir, "events.jsonl"))
	}
	return code
}
