package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"time"
)

type attachOptions struct {
	config, target, session string
}

func (a *attachOptions) flags(f *flag.FlagSet, named bool) {
	f.StringVar(&a.config, "config", "", "target registry")
	f.StringVar(&a.target, "target", "", "configured target name")
	if named {
		f.StringVar(&a.session, "name", "", "owned named session (instead of --config/--target)")
	}
}

func namedSelectorConflict(f *flag.FlagSet, extra ...string) error {
	names := map[string]bool{}
	f.Visit(func(v *flag.Flag) { names[v.Name] = true })
	if names["name"] {
		for _, flag := range append([]string{"config", "target"}, extra...) {
			if names[flag] {
				return fmt.Errorf("--name and --%s are mutually exclusive", flag)
			}
		}
		if f.Lookup("name").Value.String() == "" {
			return errors.New("--name cannot be empty")
		}
	}
	return nil
}

func (a attachOptions) args() []string {
	if a.session != "" {
		return []string{"--name", a.session}
	}
	return []string{"--config", a.config, "--target", a.target}
}

type attachedTarget struct {
	Name, Log                            string
	Plugins                              []string
	PreviewHelper, PreviewStage, Profile string
	sessionWitness                       string
	previewLock                          func() (io.Closer, error)
	target
	dial  func(context.Context, string, string) (net.Conn, error)
	check func() error
}

type namedAttachKey struct{}

func (a attachedTarget) pin(ctx context.Context) context.Context {
	if a.check != nil {
		return context.WithValue(ctx, namedAttachKey{}, a)
	}
	return ctx
}

func (a attachOptions) resolve(ctx context.Context) (attachedTarget, error) {
	if a.session != "" {
		if pinned, ok := ctx.Value(namedAttachKey{}).(attachedTarget); ok {
			if pinned.Name != a.session {
				return attachedTarget{}, errors.New("nested command cannot select a different session")
			}
			return pinned, pinned.check()
		}
		return resolveNamedTarget(a.session)
	}
	if a.config == "" || a.target == "" {
		return attachedTarget{}, errors.New("use --name or --config and --target together")
	}
	t, err := loadTarget(a.config, a.target)
	return attachedTarget{Name: a.target, target: t}, err
}

func (a attachedTarget) hasWitness() bool { return a.dial != nil || a.target.hasWitness() }

func (a attachedTarget) client() client {
	c := newClient()
	if a.dial != nil {
		tr := c.Transport.(*http.Transport)
		tr.DialContext = a.dial
		c.Transport = attachedTransport{tr, a.check}
	}
	return c
}

type attachedTransport struct {
	*http.Transport
	check func() error
}

func (t attachedTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if err := t.check(); err != nil {
		return nil, err
	}
	return t.Transport.RoundTrip(r)
}

const namedWitnessProp = "global/app/systemname"

// Identify the runtime before writing a control request, on the very same
// TCP connection. A new listener on this port cannot receive requests for a
// previously witnessed connection; every fresh dial repeats the check.
func dialNamedWitness(ctx context.Context, address, token string, check func() error) (net.Conn, error) {
	if err := check(); err != nil {
		return nil, err
	}
	dialCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(dialCtx, "tcp4", address)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = conn.Close()
		}
	}()
	deadline, _ := dialCtx.Deadline()
	_ = conn.SetDeadline(deadline)
	stop := context.AfterFunc(dialCtx, func() { _ = conn.Close() })
	defer stop()
	if _, err = io.WriteString(conn, "GET /api/prop/"+namedWitnessProp+" HTTP/1.1\r\nHost: "+address+"\r\nAccept: text/plain\r\nConnection: keep-alive\r\n\r\n"); err != nil {
		return nil, err
	}
	reader := bufio.NewReader(&io.LimitedReader{R: conn, N: 32 << 10})
	response, err := http.ReadResponse(reader, &http.Request{Method: http.MethodGet})
	if err != nil {
		return nil, fmt.Errorf("session identity witness unavailable: %w", err)
	}
	// On errors just close the connection: draining an unrelated response
	// could block or consume a large body.
	mimeType, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if response.StatusCode != http.StatusOK || response.Close || mimeType != "text/plain" {
		return nil, errors.New("session identity witness unavailable on a persistent connection")
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 1025))
	if err != nil || len(data) > 1024 || reader.Buffered() != 0 {
		return nil, errors.New("invalid session identity response")
	}
	_ = response.Body.Close()
	property, err := parseProperty(data, namedWitnessProp)
	if err != nil || !property.hasValue() || property.Value != "mdev-"+token {
		return nil, errors.New("session identity witness did not match; refusing to use this port")
	}
	if err = check(); err != nil {
		return nil, err
	}
	if !stop() {
		return nil, dialCtx.Err()
	}
	if err = conn.SetDeadline(time.Time{}); err != nil {
		return nil, err
	}
	ok = true
	return conn, nil
}
