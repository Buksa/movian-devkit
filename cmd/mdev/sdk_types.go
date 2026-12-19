package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const sdkTypeProbe = `import { Route } from 'movian/page';

new Route('typefloor:probe', function (page) {
  page.appendItm('u', 'video', {});
  page.searchable = true;
  var item = page.appendItem('u', 'video', {});
  item.onSelect = function () {};
});

Plugin.path;
console.log('typefloor');
setTimeout(function () {}, 1);
`

var sdkDiagnostic = regexp.MustCompile(`^(.+)\((\d+),\d+\): error (TS\d+):`)
var sdkTSVersion = regexp.MustCompile(`(?m)^Version \d+\.\d+`)

func sdkTypefloor(ctx context.Context, args []string, out, errOut io.Writer) int {
	f := flag.NewFlagSet("typefloor", flag.ContinueOnError)
	f.SetOutput(errOut)
	dts := f.String("dts", "", "path to movian-api.d.ts")
	v := f.Bool("verbose", false, "print compiler output")
	f.BoolVar(v, "v", false, "print compiler output")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if f.NArg() != 0 || *dts == "" {
		fmt.Fprintln(errOut, "mdev typefloor: --dts is required")
		return 2
	}
	return sdkCheckTypes(ctx, *dts, *v, out)
}

func sdkCheckTypes(ctx context.Context, dts string, verbose bool, out io.Writer) int {
	full, err := filepath.Abs(dts)
	if info, e := os.Stat(full); err != nil || e != nil || !info.Mode().IsRegular() {
		fmt.Fprintf(out, "typefloor: %s does not exist.\n", dts)
		return 1
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	var compiler []string
	if p, e := exec.LookPath("tsc"); e == nil {
		compiler = []string{p}
	}
	if len(compiler) == 0 {
		if p, e := exec.LookPath("npx"); e == nil {
			compiler = []string{p, "--no-install", "tsc"}
		}
	}
	unverified := func(note any) int {
		fmt.Fprintf(out, "typefloor: UNVERIFIED -- %v\n  the artifact at %s was NOT checked.\n", note, full)
		return 2
	}
	if len(compiler) == 0 {
		return unverified("no tsc on PATH or via npx")
	}
	run := func(args ...string) ([]byte, error) {
		return exec.CommandContext(ctx, compiler[0], append(append([]string{}, compiler[1:]...), args...)...).CombinedOutput()
	}
	version, err := run("--version")
	if err != nil || !sdkTSVersion.Match(version) {
		return unverified("could not identify a working TypeScript compiler")
	}
	dir, err := os.MkdirTemp("", "mdev-typefloor-*")
	if err != nil {
		return unverified(err)
	}
	defer os.RemoveAll(dir)
	probe := filepath.Join(dir, "probe.ts")
	if err = os.WriteFile(probe, []byte(sdkTypeProbe), 0600); err != nil {
		return unverified(err)
	}
	// A dedicated tsconfig allows an empty automatic types list on CLI
	// versions that treat bare --types as a missing argument.
	cfg, err := jsonTypeConfig(full, probe)
	if err != nil {
		return unverified(err)
	}
	project := filepath.Join(dir, "tsconfig.json")
	if err = os.WriteFile(project, cfg, 0600); err != nil {
		return unverified(err)
	}
	raw, err := run("--pretty", "false", "-p", project)
	seen := map[string]bool{}
	var unexpected []string
	count := 0
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		m := sdkDiagnostic.FindStringSubmatch(line)
		if len(m) != 4 || filepath.Base(m[1]) != "probe.ts" {
			unexpected = append(unexpected, line)
			continue
		}
		count++
		switch {
		case m[2] == "4" && (m[3] == "TS2551" || m[3] == "TS2339"), (m[2] == "5" || m[2] == "7") && m[3] == "TS2339":
			seen[m[2]] = true
		default:
			unexpected = append(unexpected, line)
		}
	}
	if ctx.Err() != nil {
		return unverified(ctx.Err())
	}
	if err != nil && count == 0 {
		return unverified("tsc exited without probe diagnostics: " + strings.TrimSpace(string(raw)))
	}
	if verbose {
		fmt.Fprintf(out, "typefloor: tsc %s\ntypefloor: artifact %s\n%s", strings.TrimSpace(string(version)), full, raw)
	}
	if len(seen) == 3 && len(unexpected) == 0 && err != nil {
		fmt.Fprintf(out, "typefloor: OK -- 3 planted defects all reported (tsc %s)\n", strings.TrimSpace(string(version)))
		return 0
	}
	fmt.Fprintln(out, "typefloor: FAILED -- this artifact does not check a plugin.")
	for _, line := range []string{"4", "5", "7"} {
		if !seen[line] {
			fmt.Fprintf(out, "  probe.ts:%s did not report the expected error\n", line)
		}
	}
	for _, note := range unexpected {
		fmt.Fprintln(out, "  unexpected:", note)
	}
	return 1
}

func sdkTypes(ctx context.Context, args []string, out, errOut io.Writer) int {
	f := flag.NewFlagSet("types", flag.ContinueOnError)
	f.SetOutput(errOut)
	src := f.String("dts", "", "source declaration file (default: generated/movian-api.d.ts in configured core)")
	dest := f.String("out", filepath.Join("types", "movian-api.d.ts"), "destination path")
	copyMode := f.Bool("copy", false, "copy rather than create a symbolic link")
	noVerify := f.Bool("no-verify", false, "do not check with TypeScript")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *src == "" {
		*src = coreArtifactDefault("movian-api.d.ts")
	}
	if *src == "" || f.NArg() != 0 {
		fmt.Fprintln(errOut, "mdev types: --dts or MOVIAN_CORE is required")
		return 2
	}
	fail := func(err error) int { fmt.Fprintln(errOut, "mdev types:", err); return 1 }
	full, err := filepath.Abs(*src)
	if err != nil {
		return fail(err)
	}
	b, err := os.ReadFile(full)
	if err != nil {
		return fail(err)
	}
	if err = os.MkdirAll(filepath.Dir(*dest), 0755); err != nil {
		return fail(err)
	}
	if abs, err := filepath.Abs(*dest); err != nil || abs == full {
		return fail(errors.New("source and destination must differ"))
	}
	temp, err := os.MkdirTemp(filepath.Dir(*dest), ".mdev-types-*")
	if err != nil {
		return fail(err)
	}
	defer os.RemoveAll(temp)
	stage := filepath.Join(temp, "types")
	mode := "link"
	if *copyMode {
		mode = "copy"
		err = os.WriteFile(stage, b, 0644)
	} else {
		err = os.Symlink(full, stage)
	}
	if err != nil {
		return fail(err)
	}
	if err = os.Rename(stage, *dest); err != nil {
		return fail(err)
	}
	fmt.Fprintf(out, "%s -> %s (%s)\n", *dest, full, mode)
	if *noVerify {
		return 0
	}
	return sdkCheckTypes(ctx, *dest, false, out)
}

func jsonTypeConfig(dts, probe string) ([]byte, error) {
	return json.Marshal(map[string]any{"compilerOptions": map[string]any{"noEmit": true, "lib": []string{"ES2015"}, "types": []string{}, "strict": false, "skipLibCheck": false}, "files": []string{dts, probe}})
}
