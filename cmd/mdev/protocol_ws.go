package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type protocolWS struct {
	net.Conn
	r *bufio.Reader
}

func protocolConnect(ctx context.Context, host, port string, dial func(context.Context, string, string) (net.Conn, error)) (*protocolWS, error) {
	addr, e := netip.ParseAddr(host)
	n, pe := strconv.Atoi(port)
	if e != nil || addr.Zone() != "" || !addr.Unmap().IsLoopback() || pe != nil || n < 1 || n > 65535 {
		return nil, fmt.Errorf("STPP requires literal loopback and valid port")
	}
	destination := net.JoinHostPort(host, port)
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	c, e := dial(ctx, "tcp", destination)
	if e != nil {
		return nil, e
	}
	ok := false
	defer func() {
		if !ok {
			_ = c.Close()
		}
	}()
	if d, yes := ctx.Deadline(); yes {
		_ = c.SetDeadline(d)
	}
	key := make([]byte, 16)
	if _, e = rand.Read(key); e != nil {
		return nil, e
	}
	encoded := base64.StdEncoding.EncodeToString(key)
	_, e = fmt.Fprintf(c, "GET /api/stpp HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n\r\n", destination, encoded)
	if e != nil {
		return nil, e
	}
	limit := &io.LimitedReader{R: c, N: 32 << 10}
	r := bufio.NewReader(limit)
	response, e := http.ReadResponse(r, &http.Request{Method: "GET"})
	if e != nil {
		return nil, e
	}
	check := sha1.Sum([]byte(encoded + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	if response.StatusCode != 101 || !strings.EqualFold(response.Header.Get("Upgrade"), "websocket") || !strings.EqualFold(response.Header.Get("Connection"), "upgrade") || response.Header.Get("Sec-WebSocket-Accept") != base64.StdEncoding.EncodeToString(check[:]) {
		return nil, fmt.Errorf("invalid STPP websocket upgrade")
	}
	limit.N = 1 << 62
	ok = true
	return &protocolWS{c, r}, nil
}
func (w *protocolWS) send(op byte, p []byte) error {
	if len(p) > 65535 {
		return fmt.Errorf("STPP frame too large")
	}
	h := []byte{128 | op}
	if len(p) < 126 {
		h = append(h, 128|byte(len(p)))
	} else {
		h = append(h, 254, byte(len(p)>>8), byte(len(p)))
	}
	var mask [4]byte
	if _, e := rand.Read(mask[:]); e != nil {
		return e
	}
	h = append(h, mask[:]...)
	for i, b := range p {
		h = append(h, b^mask[i%4])
	}
	n, e := w.Write(h)
	if e == nil && n != len(h) {
		return io.ErrShortWrite
	}
	return e
}
func (w *protocolWS) receive() (byte, []byte, error) {
	var h [8]byte
	if _, e := io.ReadFull(w.r, h[:2]); e != nil {
		return 0, nil, e
	}
	op := h[0] & 15
	if h[0]&240 != 128 || h[1]&128 != 0 {
		return 0, nil, fmt.Errorf("unsupported STPP frame")
	}
	n := uint64(h[1])
	switch n {
	case 126:
		if _, e := io.ReadFull(w.r, h[:2]); e != nil {
			return 0, nil, e
		}
		n = uint64(binary.BigEndian.Uint16(h[:2]))
	case 127:
		if _, e := io.ReadFull(w.r, h[:]); e != nil {
			return 0, nil, e
		}
		n = binary.BigEndian.Uint64(h[:])
	}
	if n > 1<<20 || (op >= 8 && n > 125) {
		return 0, nil, fmt.Errorf("oversized STPP frame")
	}
	p := make([]byte, int(n))
	_, e := io.ReadFull(w.r, p)
	return op, p, e
}
func protocolSTPP(ctx context.Context, args []string, out, errOut io.Writer) int {
	f := flag.NewFlagSet("stpp", flag.ContinueOnError)
	f.SetOutput(errOut)
	host := f.String("host", "127.0.0.1", "literal loopback IP")
	port := f.String("port", "", "port")
	base := f.String("base-url", "", "HTTP loopback origin (read-only compatibility)")
	var selection attachOptions
	selection.flags(f, true)
	duration := f.Float64("timeout", 5, "connection timeout in seconds")
	seconds := f.Float64("seconds", 0, "stream for this many seconds")
	hello := f.Bool("binary-hello", false, "send STPP v3 hello")
	watch := f.Bool("watch", false, "emit timestamped subscription records")
	strict := f.Bool("strict-json", false, "reject invalid JSON frames")
	var sets protocolList
	f.Var(&sets, "set", "explicit property write PATH=VALUE")
	fail := func(code int, e any) int { fmt.Fprintln(errOut, "mdev stpp:", e); return code }
	if e := f.Parse(protocolInterspersed(f, args)); e != nil {
		if e == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if e := namedSelectorConflict(f, "host", "port", "base-url"); e != nil {
		return fail(2, e)
	}
	var named attachedTarget
	var configured target
	if selection.session != "" {
		var e error
		named, e = selection.resolve(ctx)
		if e != nil {
			return fail(2, e)
		}
		u, _ := url.Parse(named.URL)
		*host, *port = u.Hostname(), u.Port()
	} else if *base != "" || selection.config != "" || selection.target != "" || len(sets) > 0 {
		var rawAddress bool
		f.Visit(func(flag *flag.Flag) {
			if flag.Name == "host" || flag.Name == "port" {
				rawAddress = true
			}
		})
		if rawAddress && (selection.config != "" || selection.target != "" || *base != "" || len(sets) > 0) {
			return fail(2, "choose either a named target or a raw read-only address")
		}
		var e error
		configured, e = protocolSelectTarget(selection.config, selection.target, *base, len(sets) > 0)
		if e != nil {
			return fail(2, e)
		}
		u, _ := url.Parse(configured.URL)
		if u.Scheme != "http" {
			return fail(2, "STPP requires http origin")
		}
		*host, *port = u.Hostname(), u.Port()
	}

	if *watch {
		if *port == "" {
			*port = "42000"
		}
		if *seconds == 0 {
			*seconds = 10
		}
		if *hello || len(sets) > 0 {
			return fail(2, "watch only supports subscriptions")
		}
	}
	if !(*duration > 0 && *duration <= 30 && *seconds >= 0 && *seconds <= 30) || len(sets)+f.NArg() > 64 {
		return fail(2, "invalid timeout, duration or path count")
	}
	var paths []string
	seenPath := map[string]bool{}
	add := func(s string) bool {
		if len(s) == 0 || len(s) > 1024 || hasControl(s) {
			return false
		}
		if !seenPath[s] {
			seenPath[s] = true
			paths = append(paths, s)
		}
		return true
	}
	for _, s := range f.Args() {
		if !add(s) {
			return fail(2, "invalid STPP path")
		}
	}
	for _, x := range sets {
		k, v, ok := strings.Cut(x, "=")
		if !ok || !add(k) || len(v) > 8192 {
			return fail(2, "expected --set PATH=VALUE")
		}
	}
	if len(paths) == 0 && !*hello {
		return fail(2, "specify STPP paths or --binary-hello")
	}
	if *hello && len(paths) > 0 {
		return fail(2, "--binary-hello cannot subscribe or mutate")
	}
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, protocolDuration(*duration))
	defer cancel()
	if len(sets) > 0 && selection.session == "" {
		c := newClient()
		defer c.CloseIdleConnections()
		if _, e := c.probe(ctx, selection.target, configured); e != nil {
			return fail(1, e)
		}
	}
	w, e := protocolConnect(ctx, *host, *port, named.dial)
	if e != nil {
		return fail(1, e)
	}
	defer w.Close()
	if *watch {
		_ = w.SetDeadline(time.Now().Add(protocolDuration(*seconds)))
		ctx = parent
	}
	stop := context.AfterFunc(ctx, func() { _ = w.SetDeadline(time.Now()) })
	defer stop()
	if *hello {
		if e = w.send(2, []byte{0, 3, 0}); e != nil {
			return fail(1, e)
		}
		op, b, e := w.receive()
		if e != nil {
			return fail(1, e)
		}
		if len(b) != 19 || op != 2 || b[0] != 0 || b[1] != 3 {
			return fail(1, "invalid STPP v3 hello")
		}
		return encode(out, errOut, map[string]any{"opcode": op, "command": b[0], "length": len(b), "version": b[1], "running_instance": hex.EncodeToString(b[2:18]), "flags": b[18]})
	}
	send := func(xs ...any) error {
		b, e := json.Marshal(xs)
		if e != nil {
			return e
		}
		return w.send(1, b)
	}
	if *seconds > 0 && !*watch {
		d := time.Now().Add(protocolDuration(*seconds))
		deadline, _ := ctx.Deadline()
		if d.Before(deadline) {
			_ = w.SetDeadline(d)
		}
	}
	for _, x := range sets {
		k, v, _ := strings.Cut(x, "=")
		if e = send(3, 0, k, v); e != nil {
			return fail(1, e)
		}
	}
	count := 0
	defer func() {
		_ = w.SetWriteDeadline(time.Now().Add(100 * time.Millisecond))
		for i := 1; i <= count; i++ {
			if send(2, i) != nil {
				break
			}
		}
		_ = w.send(8, []byte{3, 232})
	}()
	for _, p := range paths {
		if e = send(1, count+1, 0, p); e != nil {
			return fail(1, e)
		}
		count++
	}
	seen := map[int]bool{}
	invalid := false
	for i := 0; i < 1024; i++ {
		op, b, e := w.receive()
		if e != nil {
			if ne, yes := e.(net.Error); yes && ne.Timeout() && (*watch || len(seen) == count) {
				break
			}
			return fail(1, e)
		}
		if op == 8 {
			break
		}
		if op == 9 {
			if e = w.send(10, b); e != nil {
				return fail(1, e)
			}
			continue
		}
		if op != 1 {
			continue
		}
		if !json.Valid(b) {
			invalid = true
			continue
		}
		if *watch {
			if e := json.NewEncoder(out).Encode(map[string]any{"opcode": op, "length": len(b), "json": json.RawMessage(b), "received_at": time.Now().UTC().Format(time.RFC3339Nano)}); e != nil {
				return fail(1, e)
			}
		} else if _, e := fmt.Fprintln(out, string(b)); e != nil {
			return fail(1, e)
		}
		var msg []json.RawMessage
		if json.Unmarshal(b, &msg) == nil && len(msg) >= 2 && string(msg[0]) == "4" {
			var id int
			if json.Unmarshal(msg[1], &id) == nil && id >= 1 && id <= count {
				seen[id] = true
			}
		}
		if len(seen) == count && *seconds == 0 {
			if !*strict {
				break
			}
			_ = w.SetReadDeadline(time.Now().Add(250 * time.Millisecond))
		}
	}
	if (!*watch && len(seen) != count) || (*strict && invalid) {
		return fail(1, "incomplete or invalid STPP subscription")
	}
	return 0
}
