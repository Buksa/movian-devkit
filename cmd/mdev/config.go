package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxConfigBytes = 256 << 10

var namePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

type registry struct {
	Version int               `json:"version"`
	Targets map[string]target `json:"targets"`
}

type target struct {
	Runtime            string            `json:"runtime"`
	URL                string            `json:"url,omitempty"`
	ExpectedProperties map[string]string `json:"expected_properties,omitempty"`
	ExpectedSystemName string            `json:"expected_system_name,omitempty"`
	LegacyExecutable   string            `json:"legacy_executable,omitempty"`
}

func loadTarget(path, name string) (target, error) {
	var zero target
	preInfo, err := os.Stat(path)
	if err != nil {
		return zero, fmt.Errorf("stat config: %w", err)
	}
	if !preInfo.Mode().IsRegular() || preInfo.Size() > maxConfigBytes {
		return zero, errors.New("config must be a regular file no larger than 256 KiB")
	}
	f, err := os.Open(path)
	if err != nil {
		return zero, fmt.Errorf("open config: %w", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return zero, errors.New("config must be a regular file")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxConfigBytes+1))
	if err != nil {
		return zero, fmt.Errorf("read config: %w", err)
	}
	if len(data) > maxConfigBytes || !utf8.Valid(data) {
		return zero, errors.New("config is too large or not UTF-8")
	}
	var reg registry
	if err := validateJSON(data); err != nil {
		return zero, fmt.Errorf("invalid config: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&reg); err != nil {
		return zero, fmt.Errorf("invalid config: %w", err)
	}
	if reg.Version != 1 {
		return zero, errors.New("config version must be 1")
	}
	if len(reg.Targets) == 0 {
		return zero, errors.New("config must define at least one target")
	}
	// Validate the selected target after structural validation of every entry.
	// An unrelated platform-specific executable path need not be usable here.
	for n := range reg.Targets {
		if !namePattern.MatchString(n) {
			return zero, fmt.Errorf("invalid target name %q", n)
		}
	}
	t, ok := reg.Targets[name]
	if !ok {
		return zero, fmt.Errorf("unknown target %q", name)
	}
	if err := t.validate(); err != nil {
		return zero, fmt.Errorf("target %q: %w", name, err)
	}
	return t, nil
}

// validateJSON rejects duplicate keys and case-insensitive field aliases
// before decoding. v1 has exactly these three object layers; it cannot nest
// arbitrary JSON.
func validateJSON(data []byte) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if err := validateObject(d, 0); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return errors.New("extra content after config object")
	}
	return nil
}

func validateObject(d *json.Decoder, layer int) error {
	first, err := d.Token()
	if err != nil {
		return err
	}
	if first != json.Delim('{') {
		return errors.New("expected a config object")
	}
	keys := map[string]bool{}
	for d.More() {
		token, err := d.Token()
		if err != nil {
			return err
		}
		key, ok := token.(string)
		if !ok {
			return errors.New("expected an object key")
		}
		if keys[key] {
			return fmt.Errorf("duplicate key %q", key)
		}
		keys[key] = true
		switch layer {
		case 0:
			switch key {
			case "version":
				token, err := d.Token()
				if err != nil {
					return err
				}
				if token != json.Number("1") {
					return errors.New("config version must be 1")
				}
			case "targets":
				if err := validateObject(d, 1); err != nil {
					return err
				}
			default:
				return fmt.Errorf("unknown config key %q", key)
			}
		case 1:
			if !namePattern.MatchString(key) {
				return fmt.Errorf("invalid target name %q", key)
			}
			if err := validateObject(d, 2); err != nil {
				return fmt.Errorf("target %q: %w", key, err)
			}
		case 2:
			switch key {
			case "expected_properties":
				if err := validateObject(d, 3); err != nil {
					return fmt.Errorf("expected_properties: %w", err)
				}
			case "runtime", "url", "expected_system_name", "legacy_executable":
				token, err := d.Token()
				if err != nil {
					return err
				}
				if _, ok := token.(string); !ok {
					return fmt.Errorf("%s must be a string", key)
				}
			default:
				return fmt.Errorf("unknown target key %q", key)
			}
		case 3:
			token, err := d.Token()
			if err != nil {
				return err
			}
			if _, ok := token.(string); !ok {
				return errors.New("property witness must be a string")
			}
		}
	}
	last, err := d.Token()
	if err != nil {
		return err
	}
	if last != json.Delim('}') {
		return errors.New("expected end of config object")
	}
	if layer == 0 && (!keys["version"] || !keys["targets"]) {
		return errors.New("version and targets are required")
	}
	if layer == 2 && !keys["runtime"] {
		return errors.New("runtime is required")
	}
	return nil
}

func (t target) hasWitness() bool {
	return t.ExpectedSystemName != "" || len(t.ExpectedProperties) > 0
}

func (t *target) validate() error {
	switch t.Runtime {
	case "movian6", "m7", "movian-go":
	default:
		return errors.New("runtime must be movian6, m7 or movian-go")
	}
	if t.URL == "" && t.LegacyExecutable == "" {
		return errors.New("url or legacy_executable is required")
	}
	if t.LegacyExecutable != "" && (!filepath.IsAbs(t.LegacyExecutable) || hasControl(t.LegacyExecutable)) {
		return errors.New("legacy_executable must be an absolute path without control characters")
	}
	if t.ExpectedSystemName != "" {
		if t.URL == "" || len(t.ExpectedSystemName) > 256 || hasControl(t.ExpectedSystemName) ||
			strings.TrimSpace(t.ExpectedSystemName) != t.ExpectedSystemName || !definedScalar(t.ExpectedSystemName) {
			return errors.New("expected_system_name must be one nonempty printable value and requires url")
		}
	}
	if len(t.ExpectedProperties) > 8 || (len(t.ExpectedProperties) > 0 && t.URL == "") {
		return errors.New("at most eight expected_properties may be configured, and they require url")
	}
	for path, value := range t.ExpectedProperties {
		if !validPropPath(path) || !definedScalar(value) || value == "directory" ||
			len(value) > 256 || hasControl(value) || strings.TrimSpace(value) != value {
			return errors.New("expected_properties require valid paths and nonempty printable scalar values")
		}
		if path == "global/app/systemname" && t.ExpectedSystemName != "" && t.ExpectedSystemName != value {
			return errors.New("conflicting system name witnesses")
		}
	}
	if t.URL == "" {
		return nil
	}
	u, err := url.Parse(t.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") ||
		u.Opaque != "" || u.User != nil || u.RawQuery != "" || u.ForceQuery ||
		strings.Contains(t.URL, "#") || u.RawPath != "" || (u.Path != "" && u.Path != "/") {
		return errors.New("url must be a plain HTTP(S) origin without user info, path, query or fragment")
	}
	addr, err := netip.ParseAddr(u.Hostname())
	if err != nil || addr.Zone() != "" || !addr.Unmap().IsLoopback() {
		return errors.New("url host must be a literal loopback address; use a trusted local tunnel for remote devices")
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1 || port > 65535 {
		return errors.New("url requires an explicit TCP port between 1 and 65535")
	}
	u.Path = ""
	t.URL = u.String()
	return nil
}

func hasControl(s string) bool {
	return strings.IndexFunc(s, unicode.IsControl) >= 0
}
