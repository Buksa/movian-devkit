package main

import (
	"context"
	"fmt"
	"io"
	"runtime"
	"strings"
)

func runGDBCommand(ctx context.Context, args []string, out, errs io.Writer) int {
	usage := "Usage: mdev gdb capture --name NAME --core DIR [--binary FILE] [--gdb FILE] [--display :N] [--allow-desktop] [--gdb-categories LIST] [--allow-missing-probes] [-p DIR]; mdev gdb analyze EVENTS.jsonl; mdev gdb scenario s3|s4 [options]"
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprintln(out, usage)
		if len(args) == 0 {
			return 2
		}
		return 0
	}
	switch args[0] {
	case "capture":
		if runtime.GOOS != "linux" {
			fmt.Fprintln(errs, "mdev gdb: collector launch requires Linux and Python-enabled GDB; offline analyze is portable")
			return 2
		}
		if err := checkGDBCaptureFlags(args[1:]); err != nil {
			fmt.Fprintln(errs, "mdev gdb:", err)
			return 2
		}
		return runGDBCapture(ctx, args[1:], out, errs)
	case "analyze":
		return runGDBAnalyze(ctx, args[1:], out, errs)
	case "scenario":
		return runGDBScenario(ctx, args[1:], out, errs)
	default:
		fmt.Fprintln(errs, usage)
		return 2
	}
}

// Validate capture-specific options before any target discovery or launch.
func checkGDBCaptureFlags(args []string) error {
	for _, arg := range args {
		flag, _, _ := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		if strings.HasPrefix(arg, "-") && flag == "gdb-collector" {
			return fmt.Errorf("capture always uses the GDB collector")
		}
	}
	return nil
}
