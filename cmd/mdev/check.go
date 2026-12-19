package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type checkRecord struct {
	File      string `json:"file"`
	Input     string `json:"input"`
	OK        bool   `json:"ok"`
	Line      int    `json:"line"`
	Error     string `json:"error,omitempty"`
	Duplicate bool   `json:"duplicate,omitempty"`
}

func runCheck(ctx context.Context, args []string, out, errs io.Writer) int {
	const usage = "Usage: mdev check views|js [options before FILES...]\n"
	usageError := func(err error) int {
		fmt.Fprintln(errs, "mdev check:", err)
		return 2
	}
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Fprint(out, usage)
		return 0
	}
	if len(args) == 0 || (args[0] != "views" && args[0] != "js") {
		fmt.Fprint(errs, usage)
		return 2
	}
	kind := args[0]
	flags := flag.NewFlagSet("check "+kind, flag.ContinueOnError)
	flags.SetOutput(errs)
	flags.Usage = func() {
		fmt.Fprintf(errs, "Usage: mdev check %s [options before FILES...]\n", kind)
		flags.PrintDefaults()
	}
	coreOpt := flags.String("core", os.Getenv("MOVIAN_CORE"), "Movian core checkout")
	analyzerOpt := flags.String("analyzer", "", "movian-analyze executable")
	asJSON := flags.Bool("json", false, "emit one JSON record per file")
	allowEmpty := flags.Bool("allow-empty", false, "succeed when discovery finds no files")
	var skin string
	ext := ".js"
	if kind == "views" {
		ext = ".view"
		flags.StringVar(&skin, "skin", "", "skin directory (default: <core>/glwskins/flat)")
	}
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	root, err := os.Getwd()
	if err != nil {
		return usageError(err)
	}
	files := flags.Args()
	if len(files) == 0 {
		files, err = discoverCheckFiles(root, ext)
		if err != nil {
			return usageError(err)
		}
	}
	if len(files) == 0 {
		if *allowEmpty {
			return 0
		}
		return usageError(fmt.Errorf("no %s files found under %s; pass files explicitly or use --allow-empty", ext, root))
	}
	for i, file := range files {
		if filepath.Ext(file) != ext {
			return usageError(fmt.Errorf("expected a %s file, got %q (options go before FILES)", ext, file))
		}
		files[i], err = filepath.Abs(file)
		if err != nil {
			return usageError(err)
		}
	}

	core, analyzer, err := resolveAnalyzerPaths(*coreOpt, *analyzerOpt)
	if err != nil {
		return usageError(err)
	}
	resolved, err := exec.LookPath(analyzer)
	if err != nil {
		return usageError(fmt.Errorf("cannot run movian-analyze at %s: %w; run make movian-analyze in the core checkout and pass --core DIR, or pass --analyzer FILE", analyzer, err))
	}
	analyzer = resolved
	modeArgs := []string{"--js"}
	if kind == "views" {
		if skin == "" {
			skin = filepath.Join(core, "glwskins", "flat")
		}
		skin, err = filepath.Abs(skin)
		if err != nil {
			return usageError(err)
		}
		modeArgs = []string{"--check", "--root", root, "--skin", skin}
	}

	enc := json.NewEncoder(out)
	type diagnostic struct {
		file string
		line int
		text string
	}
	seen := make(map[diagnostic]bool)
	code := 0
	for _, file := range files {
		record, err := checkSource(ctx, analyzer, core, modeArgs, file)
		if err != nil {
			return usageError(fmt.Errorf("cannot launch movian-analyze: %w; check --core DIR or --analyzer FILE", err))
		}
		record.Input = file
		if !record.OK {
			code = 1
			if kind == "views" {
				record.File = checkDiagnosticPath(record.File)
				key := diagnostic{record.File, record.Line, record.Error}
				record.Duplicate = seen[key]
				seen[key] = true
				if record.Duplicate {
					record.Error = ""
				}
			}
		}
		if *asJSON {
			err = enc.Encode(record)
		} else if record.OK {
			_, err = fmt.Fprintf(out, "%s: OK\n", checkSingleLine(record.Input))
		} else {
			// An include diagnostic names the included file, but the
			// including input still failed. Report both without repeating
			// the diagnostic when the include itself is checked later.
			if record.Duplicate || record.File != record.Input {
				_, err = fmt.Fprintf(out, "%s: FAIL\n", checkSingleLine(record.Input))
			}
			if err == nil && !record.Duplicate {
				_, err = fmt.Fprintf(out, "%s:%d: %s\n", checkSingleLine(record.File), record.Line, checkSingleLine(record.Error))
			}
		}
		if err != nil {
			fmt.Fprintln(errs, "mdev check:", err)
			return 1
		}
		if ctx.Err() != nil {
			return 1
		}
	}
	return code
}

// Keep a diagnostic on one line even if it contains an embedded newline.
func checkSingleLine(s string) string {
	return strings.NewReplacer("\r", "\\r", "\n", "\\n").Replace(s)
}

// The GLW preprocessor may name an included file as file:///path while
// the analyzer names that same file directly when it is a top-level input.
func checkDiagnosticPath(path string) string {
	if strings.HasPrefix(path, "file:///") {
		path = strings.TrimPrefix(path, "file://")
		if filepath.VolumeName(filepath.FromSlash(path[1:])) != "" {
			path = path[1:]
		}
	}
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return path
}

func discoverCheckFiles(root, ext string) ([]string, error) {
	var files []string
	err := fs.WalkDir(os.DirFS(root), ".", func(path string, ent fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path != "." && ent.IsDir() {
			name := ent.Name()
			if strings.HasPrefix(name, ".") || name == "node_modules" || name == "test" || name == "tests" {
				return fs.SkipDir
			}
		}
		if ent.Type().IsRegular() && filepath.Ext(path) == ext {
			files = append(files, filepath.Join(root, filepath.FromSlash(path)))
		}
		return nil
	})
	sort.Strings(files)
	return files, err
}

func checkSource(ctx context.Context, analyzer, core string, modeArgs []string, file string) (checkRecord, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, analyzer, append(modeArgs, file)...)
	cmd.Dir = core
	cmd.WaitDelay = time.Second
	data, err := cmd.Output()
	result := checkRecord{File: file}
	var exit *exec.ExitError
	if err != nil && ctx.Err() == nil && !errors.As(err, &exit) && !errors.Is(err, exec.ErrWaitDelay) {
		return result, err
	}
	if ctx.Err() != nil {
		result.Error = ctx.Err().Error()
		return result, nil
	}
	if json.Unmarshal(data, &result) == nil {
		if result.File == "" {
			result.File = file
		}
		if err == nil && result.OK && strings.TrimSpace(result.Error) == "" {
			return result, nil
		}
		if exit != nil && exit.ExitCode() == 1 && !result.OK && strings.TrimSpace(result.Error) != "" {
			// C analyzer rejections have file/line/error but no ok field.
			return result, nil
		}
	}
	result = checkRecord{File: file, Error: "movian-analyze did not return a valid result"}
	if err != nil {
		result.Error += ": " + err.Error()
	}
	return result, nil
}
