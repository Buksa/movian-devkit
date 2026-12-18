package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var seedSegment = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_.@-]{0,127}$`)
var seedDecimal = regexp.MustCompile(`^-?[0-9]+$`)

func runtimeSeedPlan(binary, language, langDir, dev string, plugins, specs []string) (map[string]map[string]any, error) {
	plan := map[string]map[string]any{}
	if language != "" {
		value := language
		if language == "en" {
			value = "none"
		} else {
			if !seedSegment.MatchString(language) {
				return nil, errors.New("invalid --language identifier")
			}
			if langDir == "" {
				langDir = filepath.Join(filepath.Dir(filepath.Dir(binary)), "lang")
			}
			info, e := os.Stat(filepath.Join(langDir, language+".lang"))
			if e != nil || !info.Mode().IsRegular() {
				return nil, errors.New("unknown --language; supply the core lang directory with --lang-dir")
			}
		}
		plan["settings/i18n"] = map[string]any{"language": value}
	}
	if dev != "" {
		flags := map[string]any{}
		for _, pair := range strings.Split(dev, ",") {
			pair = strings.TrimSpace(pair)
			if pair == "" {
				continue
			}
			key, value, ok := strings.Cut(pair, "=")
			if !ok || key == "" || hasControl(key) {
				return nil, errors.New("--dev-flags expects comma-separated k=v pairs")
			}
			converted, e := runtimeSeedScalar(value, false)
			if e != nil {
				return nil, e
			}
			flags[key] = converted
		}
		if len(flags) == 0 {
			return nil, errors.New("--dev-flags must contain a setting")
		}
		plan["settings/dev"] = flags
	}
	if len(specs) == 0 {
		return plan, nil
	}
	known := map[string]string{}
	for _, dir := range plugins {
		data, e := runtimeReadBounded(filepath.Join(dir, "plugin.json"), 256<<10)
		if e != nil {
			return nil, errors.New("cannot read a dev plugin manifest")
		}
		decoder := json.NewDecoder(strings.NewReader(string(data)))
		opening, e := decoder.Token()
		if e != nil || opening != json.Delim('{') {
			return nil, errors.New("invalid dev plugin manifest")
		}
		seen := map[string]bool{}
		id, kind := "", ""
		for decoder.More() {
			token, e := decoder.Token()
			key, ok := token.(string)
			if e != nil || !ok || seen[key] {
				return nil, errors.New("invalid or duplicate dev plugin manifest key")
			}
			seen[key] = true
			var raw json.RawMessage
			if e = decoder.Decode(&raw); e != nil {
				return nil, errors.New("invalid dev plugin manifest")
			}
			if key == "id" && json.Unmarshal(raw, &id) != nil {
				return nil, errors.New("invalid dev plugin id")
			}
			if key == "type" && json.Unmarshal(raw, &kind) != nil {
				return nil, errors.New("invalid dev plugin type")
			}
		}
		if _, e = decoder.Token(); e != nil {
			return nil, errors.New("invalid dev plugin manifest")
		}
		if _, e = decoder.Token(); e != io.EOF {
			return nil, errors.New("invalid trailing manifest content")
		}
		if !seedSegment.MatchString(id) || kind == "" {
			return nil, errors.New("plugin seeding requires a simple ASCII id and a declared type")
		}
		if _, ok := known[id]; ok {
			return nil, errors.New("duplicate dev plugin id")
		}
		known[id] = kind
	}
	for _, spec := range specs {
		id, rest, a := strings.Cut(spec, ":")
		group, rest, b := strings.Cut(rest, ":")
		key, value, c := strings.Cut(rest, "=")
		prefix := "--plugin-setting"
		if !a || !b || !c || !seedSegment.MatchString(id) || !seedSegment.MatchString(group) || key == "" || hasControl(key) {
			return nil, errors.New(prefix + " expects PLUGIN:GROUP:KEY=VALUE; plugin and group must be simple path components")
		}
		if known[id] != "ecmascript" {
			return nil, errors.New(prefix + " must reference an ecmascript plugin loaded with --plugin")
		}
		scalar, e := runtimeSeedScalar(value, true)
		if e != nil {
			return nil, e
		}
		rel := filepath.Join("plugins", id+"@dev", "settings", group)
		if plan[rel] == nil {
			plan[rel] = map[string]any{}
		}
		plan[rel][key] = scalar
	}
	return plan, nil
}

func runtimeSeedScalar(value string, plugin bool) (any, error) {
	if plugin {
		if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
			return value[1 : len(value)-1], nil
		}
		if value == "true" {
			return 1, nil
		}
		if value == "false" {
			return 0, nil
		}
	}
	if !seedDecimal.MatchString(value) {
		return value, nil
	}
	integer, e := strconv.ParseInt(value, 10, 64)
	if e != nil || (plugin && (integer < -9007199254740991 || integer > 9007199254740991)) {
		return nil, errors.New("integer setting is out of range; quote plugin settings to keep literal strings")
	}
	return integer, nil
}

func runtimeWriteSeeds(persistent string, plan map[string]map[string]any) error {
	for rel, settings := range plan {
		path := filepath.Join(persistent, rel)
		data, e := json.Marshal(settings)
		if e != nil {
			return e
		}
		if e = os.MkdirAll(filepath.Dir(path), 0700); e != nil {
			return e
		}
		if e = os.WriteFile(path, data, 0600); e != nil {
			return e
		}
	}
	return nil
}
