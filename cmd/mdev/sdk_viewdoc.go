package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

func runSDKCommand(ctx context.Context, args []string, out, errOut io.Writer) (int, bool) {
	if len(args) == 0 {
		return 0, false
	}
	switch args[0] {
	case "viewdoc":
		return sdkViewdoc(args[1:], out, errOut), true
	case "typefloor":
		return sdkTypefloor(ctx, args[1:], out, errOut), true
	case "types":
		return sdkTypes(ctx, args[1:], out, errOut), true
	default:
		return 0, false
	}
}

func sdkPath(env string, elements ...string) string {
	if base := os.Getenv(env); base != "" {
		return filepath.Join(append([]string{base}, elements...)...)
	}
	return ""
}

type sdkRecord struct {
	Name string   `json:"name"`
	Enum []string `json:"enumValues"`
}
type sdkDiff struct {
	Source     int      `json:"source_count"`
	Documented int      `json:"documented_count"`
	Missing    []string `json:"missing_from_doc"`
	Gone       []string `json:"gone_from_source"`
}

var sdkTableSpans = regexp.MustCompile("\x60([^\x60]+)\x60")
var sdkName = regexp.MustCompile("^[A-Za-z0-9_]+$")

func sdkDocNames(path, heading string, col int) (map[string]bool, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	seen := false
	names := map[string]bool{}
	for _, raw := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(raw, "## ") {
			if seen {
				break
			}
			if strings.HasPrefix(raw, heading) {
				seen = true
			}
			continue
		}
		if !seen {
			continue
		}
		row := strings.TrimSpace(raw)
		if !strings.HasPrefix(row, "|") {
			continue
		}
		row = strings.TrimLeft(row, "|")
		var cells []string
		start := 0
		for i := 0; i < len(row); i++ {
			if row[i] == '|' && (i == 0 || row[i-1] != '\\') {
				cells = append(cells, row[start:i])
				start = i + 1
			}
		}
		cells = append(cells, row[start:])
		if col >= len(cells) {
			continue
		}
		for _, m := range sdkTableSpans.FindAllStringSubmatch(cells[col], -1) {
			for _, word := range strings.FieldsFunc(m[1], func(r rune) bool { return strings.ContainsRune(",/ \n\r\t", r) }) {
				if sdkName.MatchString(word) {
					names[word] = true
				}
			}
		}
	}
	if !seen {
		return nil, fmt.Errorf("heading %q not found in %s", heading, path)
	}
	return names, nil
}

func sdkViewdoc(args []string, out, errOut io.Writer) int {
	f := flag.NewFlagSet("viewdoc", flag.ContinueOnError)
	f.SetOutput(errOut)
	path := f.String("metadata", "", "generated metadata file (default: generated/movian-metadata.json in configured core)")
	refs := f.String("refs", "", "SDK reference directory (default: relative to MOVIAN_SDK_ROOT)")
	check := f.Bool("check", false, "compare names against the reference tables")
	asJSON := f.Bool("json", false, "emit JSON")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	bad := func(err error) int { fmt.Fprintln(errOut, "mdev viewdoc:", err); return 2 }
	if *path == "" {
		*path = coreArtifactDefault("movian-metadata.json")
	}
	if *check && *refs == "" {
		*refs = sdkPath("MOVIAN_SDK_ROOT", "plugins", "movian", "skills", "view", "references")
	}
	if *path == "" || (*check && *refs == "") || f.NArg() != 0 {
		return bad(errors.New("--metadata is required; --check also requires --refs (or configure MOVIAN_CORE and MOVIAN_SDK_ROOT)"))
	}
	b, err := os.ReadFile(*path)
	if err != nil {
		return bad(err)
	}
	var a struct {
		GLW map[string][]sdkRecord `json:"glw"`
	}
	if err = json.Unmarshal(b, &a); err != nil {
		return bad(err)
	}
	enums := map[string][]string{}
	result := map[string]sdkDiff{}
	inventory := map[string]any{}
	kinds := []string{"attributes", "functions"}
	drift := false
	for _, kind := range kinds {
		records := a.GLW[kind]
		if records == nil {
			return bad(fmt.Errorf("metadata artifact missing glw.%s", kind))
		}
		source := map[string]bool{}
		list := []string{}
		for _, r := range records {
			if r.Name == "" {
				return bad(fmt.Errorf("record in glw.%s has no name", kind))
			}
			if !source[r.Name] {
				list = append(list, r.Name)
			}
			source[r.Name] = true
			if kind == "attributes" && r.Enum != nil {
				enums[r.Name] = r.Enum
			}
		}
		sort.Strings(list)
		inventory[kind] = list
		if !*check {
			continue
		}
		file, h, col := "glw-widget-catalog.md", "## Global attributes", 1
		if kind == "functions" {
			file, h, col = "glw-view-language.md", "## 6. Expression-function table", 0
		}
		doc, err := sdkDocNames(filepath.Join(*refs, file), h, col)
		if err != nil {
			return bad(err)
		}
		d := sdkDiff{Source: len(source), Documented: len(doc), Missing: []string{}, Gone: []string{}}
		for n := range source {
			if !doc[n] {
				d.Missing = append(d.Missing, n)
			}
		}
		for n := range doc {
			if !source[n] {
				d.Gone = append(d.Gone, n)
			}
		}
		sort.Strings(d.Missing)
		sort.Strings(d.Gone)
		result[kind] = d
		drift = drift || len(d.Missing) > 0 || len(d.Gone) > 0
	}
	if *asJSON {
		if *check {
			status := "ok"
			if drift {
				status = "error"
			}
			if n := encode(out, errOut, map[string]any{"viewdoc": status, "result": result}); n != 0 {
				return n
			}
		} else {
			inventory["attributeEnumValues"] = enums
			return encode(out, errOut, inventory)
		}
	} else if *check {
		for _, kind := range kinds {
			d := result[kind]
			fmt.Fprintf(out, "%s: source=%d documented=%d\n", kind, d.Source, d.Documented)
		}
		for _, kind := range kinds {
			d := result[kind]
			for _, n := range d.Missing {
				fmt.Fprintf(out, "missing-from-doc (%s): %s\n", strings.TrimSuffix(kind, "s"), n)
			}
			for _, n := range d.Gone {
				fmt.Fprintf(out, "gone-from-source (%s): %s\n", strings.TrimSuffix(kind, "s"), n)
			}
		}
		if !drift {
			fmt.Fprintln(out, "VIEWDOC OK")
		}
	} else {
		for _, kind := range kinds {
			list := inventory[kind].([]string)
			fmt.Fprintf(out, "%s (%d): %s\n", kind, len(list), strings.Join(list, " "))
			if kind == "functions" {
				for _, r := range a.GLW["attributes"] {
					if r.Enum != nil {
						fmt.Fprintf(out, "attribute %s values: %s\n", r.Name, strings.Join(r.Enum, " | "))
					}
				}
			}
		}
	}
	if drift {
		return 1
	}
	return 0
}
