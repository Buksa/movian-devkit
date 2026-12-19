package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

const maxPropBytes = 128 << 10

var (
	propSegment = regexp.MustCompile(`^[a-zA-Z0-9_:@.-]{1,128}$`)
	propIndex   = regexp.MustCompile(`^\*[0-9]{1,9}$`)
	propHeader  = regexp.MustCompile(`^(.{1,128}) \(ref:([0-9]+) xref:([0-9]+)\) is a(?: (.*))?$`)
	modelType   = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_.-]{0,63}$`)
)

type client struct{ *http.Client }

func newClient() client {
	tr := &http.Transport{
		Proxy:                  nil,
		MaxResponseHeaderBytes: 32 << 10,
		DisableCompression:     true,
	}
	return client{&http.Client{
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}
}

type property struct {
	Path     string   `json:"path,omitempty"`
	Name     string   `json:"name"`
	Value    string   `json:"value"`
	Children []string `json:"children,omitempty"`
	lines    int
}

func (p property) hasValue() bool    { return p.lines == 1 && definedScalar(p.Value) && !p.isDirectory() }
func (p property) isDirectory() bool { return p.Value == "directory" }

// A bare "directory" marker is identical on the wire to a string with
// that value. Only a caller that knows it expects a scalar may interpret
// it as text. Tree readers and identity witnesses keep the strict view.
func (p property) hasScalar() bool {
	return p.hasValue() || (p.isDirectory() && len(p.Children) == 0)
}

const currentPagePath = "global/navigators/current/currentpage/"

func definedScalar(s string) bool {
	switch strings.TrimSpace(s) {
	case "", "(void)", "(zombie)", "(prop)", "(proxy)":
		return false
	default:
		return true
	}
}

func validPropPath(p string) bool {
	if len(p) > 1024 || !strings.HasPrefix(p, "global/") {
		return false
	}
	for _, segment := range strings.Split(p, "/") {
		if segment == "." || segment == ".." || !(propSegment.MatchString(segment) || propIndex.MatchString(segment)) {
			return false
		}
	}
	return true
}

type propertyStatus int

func (s propertyStatus) Error() string { return fmt.Sprintf("HTTP %d", s) }

func (c client) prop(ctx context.Context, origin, path string) (property, error) {
	var zero property
	if !validPropPath(path) {
		return zero, errors.New("invalid property path")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+"/api/prop/"+path, nil)
	if err != nil {
		return zero, fmt.Errorf("property %q: invalid request", path)
	}
	req.Header.Set("Accept", "text/plain")
	resp, err := c.Do(req)
	if err != nil {
		return zero, fmt.Errorf("property %q: %w", path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return zero, fmt.Errorf("property %q: %w", path, propertyStatus(resp.StatusCode))
	}
	mimeType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || mimeType != "text/plain" {
		return zero, fmt.Errorf("property %q: expected text/plain Movian response", path)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPropBytes+1))
	if err != nil {
		return zero, fmt.Errorf("property %q: read response: %w", path, err)
	}
	if len(body) > maxPropBytes {
		return zero, fmt.Errorf("property %q: response too large", path)
	}
	p, err := parseProperty(body, path)
	if err != nil {
		return zero, fmt.Errorf("property %q: %w", path, err)
	}
	return p, nil
}

func parseProperty(data []byte, path string) (property, error) {
	var zero property
	if !utf8.Valid(data) || len(data) == 0 {
		return zero, errors.New("empty or invalid UTF-8 response")
	}
	payload := strings.ReplaceAll(string(data), "\r\n", "\n")
	lines := strings.Split(strings.TrimSuffix(payload, "\n"), "\n")
	m := propHeader.FindStringSubmatch(lines[0])
	if len(m) == 0 || hasControl(lines[0]) {
		return zero, errors.New("unexpected Movian property header")
	}
	leaf := path[strings.LastIndexByte(path, '/')+1:]
	if m[1] != leaf && !(propIndex.MatchString(leaf) && m[1] == "<unnamed>") {
		return zero, errors.New("response names a different property")
	}
	p := property{Name: m[1], Value: m[4], lines: len(lines)}
	if p.isDirectory() {
		for _, line := range lines[1:] {
			// In Movian 6 native subscriber sections follow the property.
			if line == "Value Subscribers:" || line == "Canonical Subscribers:" {
				break
			}
			if !strings.HasPrefix(line, "  ") || hasControl(line) || strings.TrimSpace(line) == "" {
				return zero, errors.New("unexpected Movian property directory row")
			}
			p.Children = append(p.Children, strings.TrimSpace(line))
		}
	} else {
		// Consumer receives the first scalar only. Ignore recognizable M6
		// inspector metadata, never treat arbitrary trailing lines as value.
		for _, line := range lines[1:] {
			if line == "" {
				continue
			}
			if line == "Value Subscribers:" || line == "Canonical Subscribers:" {
				p.lines = 1
				break
			}
			return zero, errors.New("unexpected lines after Movian scalar")
		}
	}
	return p, nil
}

type probeResult struct {
	Target            string `json:"target"`
	ConfiguredRuntime string `json:"configured_runtime"`
	ConfiguredURL     string `json:"configured_url"`
	Transport         string `json:"transport"`
	Identity          string `json:"identity"`
	RuntimeAttested   bool   `json:"runtime_attested"`
	NavigationScheme  string `json:"navigation_scheme"`
	NavigationType    string `json:"navigation_type"`
	navigationURL     string
}

func (c client) probe(ctx context.Context, name string, t target) (probeResult, error) {
	out := probeResult{
		Target: name, ConfiguredRuntime: t.Runtime, ConfiguredURL: t.URL,
		Transport: "movian_prop_http", Identity: "not_checked",
	}
	expected := make(map[string]string, len(t.ExpectedProperties)+1)
	for path, value := range t.ExpectedProperties {
		expected[path] = value
	}
	if t.ExpectedSystemName != "" {
		expected["global/app/systemname"] = t.ExpectedSystemName
	}
	keys := make([]string, 0, len(expected))
	for path := range expected {
		keys = append(keys, path)
	}
	sort.Strings(keys)
	observed := make(map[string]property, len(keys))
	for _, path := range keys {
		p, err := c.prop(ctx, t.URL, path)
		if err != nil {
			return out, fmt.Errorf("identity witness unavailable: %w", err)
		}
		if !p.hasValue() || p.Value != expected[path] {
			return out, fmt.Errorf("identity witness did not match configured property %q", path)
		}
		observed[path] = p
	}
	if _, named := c.Transport.(attachedTransport); named {
		out.Identity = "named_session_witness_matched"
	} else if len(keys) != 0 {
		out.Identity = "configured_witnesses_matched"
	}
	read := func(path string) (property, error) {
		if p, exists := observed[path]; exists {
			return p, nil
		}
		return c.prop(ctx, t.URL, path)
	}
	navURL, err := read(currentPagePath + "url")
	if err != nil {
		return out, err
	}
	navType, err := read(currentPagePath + "model/type")
	if err != nil {
		return out, err
	}
	if !navURL.hasScalar() || !looksLikeNavigationURL(navURL.Value) ||
		!navType.hasScalar() || !modelType.MatchString(navType.Value) {
		return out, errors.New("navigation properties are empty, void or not recognizable")
	}
	out.NavigationScheme, _, _ = strings.Cut(navURL.Value, ":")
	out.NavigationType = navType.Value
	out.navigationURL = navURL.Value
	return out, nil
}

func looksLikeNavigationURL(s string) bool {
	i := strings.IndexByte(s, ':')
	return i > 0 && modelType.MatchString(s[:i])
}
