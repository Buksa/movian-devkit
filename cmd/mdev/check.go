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
	File  string `json:"file"`
	OK    bool   `json:"ok"`
	Line  int    `json:"line"`
	Error string `json:"error,omitempty"`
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
	files := flags.Args()
	if len(files) == 0 {
		files, err = discoverCheckFiles(root, ext)
		if err != nil {
			return usageError(err)
		}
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

	enc := json.NewEncoder(out)
	code := 0
	for _, file := range files {
		record, err := checkSource(ctx, analyzer, core, modeArgs, file)
		if err != nil {
			return usageError(fmt.Errorf("cannot launch movian-analyze: %w; check --core DIR or --analyzer FILE", err))
		}
		if !record.OK {
			code = 1
		}
		if *asJSON {
			err = enc.Encode(record)
		} else if record.OK {
			_, err = fmt.Fprintf(out, "%s: OK\n", checkSingleLine(record.File))
		} else {
			_, err = fmt.Fprintf(out, "%s:%d: %s\n", checkSingleLine(record.File), record.Line, checkSingleLine(record.Error))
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

// Keep one text record per source even if a diagnostic contains a newline.
func checkSingleLine(s string) string {
	return strings.NewReplacer("\r", "\\r", "\n", "\\n").Replace(s)
}

func discoverCheckFiles(root, ext string) ([]string, error) {
	tree := os.DirFS(root)
	found := map[string]bool{}
	dirs := []string{"views"}
	if ext == ".js" {
		dirs = []string{"lib", "vendor"}
		top, err := fs.ReadDir(tree, ".")
		if err != nil {
			return nil, err
		}
		for _, ent := range top {
			if ent.Type().IsRegular() && filepath.Ext(ent.Name()) == ext {
				found[ent.Name()] = true
			}
		}
		data, err := fs.ReadFile(tree, "plugin.json")
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		if err == nil {
			var manifest struct{ File string }
			if err := json.Unmarshal(data, &manifest); err != nil {
				return nil, fmt.Errorf("plugin.json: %w", err)
			}
			if manifest.File != "" {
				entry := filepath.Clean(filepath.FromSlash(manifest.File))
				if !filepath.IsLocal(entry) || filepath.Ext(entry) != ext {
					return nil, fmt.Errorf("plugin.json file must be a relative .js path, got %q", manifest.File)
				}
				path := filepath.ToSlash(entry)
				skip := false
				for _, part := range strings.Split(path, "/") {
					skip = skip || part == "node_modules" || part == "test"
				}
				if !skip {
					found[path] = true
				}
			}
		}
	}
	for _, dir := range dirs {
		err := fs.WalkDir(tree, dir, func(path string, ent fs.DirEntry, err error) error {
			if err != nil {
				if path == dir && errors.Is(err, fs.ErrNotExist) {
					return nil
				}
				return err
			}
			if ent.IsDir() && (ent.Name() == "node_modules" || ent.Name() == "test") {
				return fs.SkipDir
			}
			if ent.Type().IsRegular() && filepath.Ext(path) == ext {
				found[path] = true
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	files := make([]string, 0, len(found))
	for file := range found {
		files = append(files, filepath.Join(root, filepath.FromSlash(file)))
	}
	sort.Strings(files)
	return files, nil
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
