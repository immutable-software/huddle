//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

const testToken = "0123456789abcdef0123456789abcdef-test"

// syncBuffer is a log sink safe for the server's goroutines.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

type harness struct {
	srv  *Server
	http *httptest.Server
	log  *syncBuffer
	res  chan Result
}

func newHarness(t *testing.T, cfg Config) *harness {
	t.Helper()
	logs := &syncBuffer{}
	cfg.Token = testToken
	if cfg.Dir == "" {
		cfg.Dir = t.TempDir()
	}
	if cfg.Env == nil {
		cfg.Env = []string{"PATH=/usr/bin:/bin", "TERM=dumb", "HOME=" + cfg.Dir}
	}
	cfg.Log = slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	if cfg.KillGrace == 0 {
		cfg.KillGrace = 500 * time.Millisecond
	}
	h := &harness{srv: NewServer(cfg), log: logs, res: make(chan Result, 1)}
	h.http = httptest.NewServer(h.srv)
	go func() { h.res <- h.srv.Run() }()
	t.Cleanup(func() {
		h.srv.Stop("terminated")
		select {
		case <-h.res:
		case <-time.After(10 * time.Second):
			t.Error("server did not stop")
		}
		h.http.Close()
	})
	return h
}

func (h *harness) dial(t *testing.T, token string) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	hdr := http.Header{}
	if token != "" {
		hdr.Set("Authorization", "Bearer "+token)
	}
	c, resp, err := websocket.Dial(ctx, strings.Replace(h.http.URL, "http", "ws", 1)+"/shell", &websocket.DialOptions{HTTPHeader: hdr})
	if c != nil {
		c.SetReadLimit(1 << 20)
	}
	return c, resp, err
}

func (h *harness) attach(t *testing.T) *websocket.Conn {
	t.Helper()
	c, _, err := h.dial(t, testToken)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { c.CloseNow() })
	typ, b := read(t, c)
	if typ != websocket.MessageText || string(b) != `{"type":"status","state":"ready"}` {
		t.Fatalf("first frame = %v %q, want the ready status", typ, b)
	}
	return c
}

func read(t *testing.T, c *websocket.Conn) (websocket.MessageType, []byte) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	typ, b, err := c.Read(ctx)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return typ, b
}

type status struct {
	Type, State, Reason string
	Code                *int
}

// collect reads until the closed status or the socket ends, returning the
// output and the closed status (nil if none came).
func collect(t *testing.T, c *websocket.Conn, until string) (string, *status) {
	t.Helper()
	var out strings.Builder
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	for {
		typ, b, err := c.Read(ctx)
		if err != nil {
			return out.String(), nil
		}
		if typ == websocket.MessageBinary {
			out.Write(b)
			if until != "" && strings.Contains(out.String(), until) {
				return out.String(), nil
			}
			continue
		}
		var st status
		if err := json.Unmarshal(b, &st); err != nil {
			t.Fatalf("bad text frame %q: %v", b, err)
		}
		if st.Type == "status" && st.State == "closed" {
			return out.String(), &st
		}
	}
}

func write(t *testing.T, c *websocket.Conn, typ websocket.MessageType, b string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.Write(ctx, typ, []byte(b)); err != nil {
		t.Fatalf("write: %v", err)
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (h *harness) result(t *testing.T) Result {
	t.Helper()
	select {
	case r := <-h.res:
		h.res <- r
		return r
	case <-time.After(10 * time.Second):
		t.Fatal("server did not end")
		return Result{}
	}
}

func TestEchoAndExit(t *testing.T) {
	h := newHarness(t, Config{Argv: []string{"/bin/sh", "-c", "echo hi"}})
	c := h.attach(t)
	out, st := collect(t, c, "")
	if !strings.Contains(out, "hi") {
		t.Errorf("output = %q, want hi", out)
	}
	if st == nil || st.Reason != "exited" || st.Code == nil || *st.Code != 0 {
		t.Fatalf("closed status = %+v, want exited with code 0", st)
	}
	if r := h.result(t); r.Reason != "exited" || r.ExitCode != 0 {
		t.Errorf("Run = %+v, want exited 0", r)
	}
}

func TestExitCodeAndWorkingDirectory(t *testing.T) {
	dir := t.TempDir()
	h := newHarness(t, Config{Dir: dir, Argv: []string{"/bin/sh", "-c", "pwd; exit 3"}})
	out, st := collect(t, h.attach(t), "")
	if !strings.Contains(out, dir) {
		t.Errorf("output = %q, want the working directory %s", out, dir)
	}
	if st == nil || st.Code == nil || *st.Code != 3 {
		t.Fatalf("closed status = %+v, want code 3", st)
	}
}

func TestInputReachesTheShell(t *testing.T) {
	h := newHarness(t, Config{Argv: []string{"/bin/sh", "-c", "read x; echo got-$x"}})
	c := h.attach(t)
	write(t, c, websocket.MessageBinary, "abc\n")
	out, st := collect(t, c, "")
	if !strings.Contains(out, "got-abc") || st == nil || st.Reason != "exited" {
		t.Fatalf("output %q status %+v, want got-abc and exited", out, st)
	}
}

func TestResize(t *testing.T) {
	h := newHarness(t, Config{Argv: []string{"/bin/sh", "-c", "read x; stty size"}})
	c := h.attach(t)
	write(t, c, websocket.MessageText, `{"type":"resize","cols":123,"rows":45}`)
	write(t, c, websocket.MessageText, `{"type":"resize","cols":0,"rows":99999}`) // out of range: ignored
	write(t, c, websocket.MessageBinary, "\n")
	if out, _ := collect(t, c, ""); !strings.Contains(out, "45 123") {
		t.Fatalf("stty size output = %q, want 45 123", out)
	}
}

func TestPingPong(t *testing.T) {
	h := newHarness(t, Config{Argv: []string{"/bin/sh", "-c", "read x"}})
	c := h.attach(t)
	write(t, c, websocket.MessageText, `{"type":"ping"}`)
	for {
		typ, b := read(t, c)
		if typ == websocket.MessageText {
			if string(b) != `{"type":"pong"}` {
				t.Fatalf("got %q, want the pong", b)
			}
			return
		}
	}
}

func TestTokenRefused(t *testing.T) {
	h := newHarness(t, Config{Argv: []string{"/bin/sh", "-c", "echo hi"}})
	for _, tc := range []struct{ name, auth string }{
		{"none", ""},
		{"wrong", "Bearer " + strings.Repeat("x", len(testToken))},
		{"prefix", "Bearer " + testToken[:len(testToken)-1]},
		{"longer", "Bearer " + testToken + "x"},
		{"scheme", "Basic " + testToken},
		{"bare", testToken},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, _ := http.NewRequest("GET", h.http.URL+"/shell", nil)
			req.Header.Set("Connection", "Upgrade")
			req.Header.Set("Upgrade", "websocket")
			req.Header.Set("Sec-WebSocket-Version", "13")
			req.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
			if tc.auth != "" {
				req.Header.Set("Authorization", tc.auth)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", resp.StatusCode)
			}
		})
	}
	if h.srv.attaches.Load() != 0 {
		t.Errorf("a refused request attached")
	}
	select {
	case <-h.srv.startedCh:
		t.Error("a refused request started the shell")
	default:
	}
	// The health probe needs no token.
	resp, err := http.Get(h.http.URL + "/healthz")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("healthz = %v %v, want 200", resp, err)
	}
	resp.Body.Close()
}

func TestIdleTimeoutWithNoClient(t *testing.T) {
	h := newHarness(t, Config{Idle: 200 * time.Millisecond, Argv: []string{"/bin/sh", "-c", "sleep 60"}})
	if r := h.result(t); r.Reason != "idle" {
		t.Fatalf("Run = %+v, want idle", r)
	}
	if _, resp, err := h.dial(t, testToken); err == nil || resp == nil || resp.StatusCode != http.StatusGone {
		t.Fatalf("attach after the end: %v %v, want 410", resp, err)
	}
}

func TestIdleTimeoutAfterDetach(t *testing.T) {
	h := newHarness(t, Config{Idle: 300 * time.Millisecond, Argv: []string{"/bin/sh", "-c", "sleep 60"}})
	c := h.attach(t)
	time.Sleep(500 * time.Millisecond) // attached: the idle clock is stopped
	select {
	case r := <-h.res:
		t.Fatalf("ended while attached: %+v", r)
	default:
	}
	c.Close(websocket.StatusNormalClosure, "")
	start := time.Now()
	if r := h.result(t); r.Reason != "idle" || r.ExitCode != -1 {
		t.Fatalf("Run = %+v, want idle", r)
	}
	if d := time.Since(start); d < 200*time.Millisecond {
		t.Errorf("ended %v after detach, want about the idle timeout", d)
	}
}

func TestMaxAge(t *testing.T) {
	h := newHarness(t, Config{MaxAge: 400 * time.Millisecond, Argv: []string{"/bin/sh", "-c", "sleep 60"}})
	c := h.attach(t)
	if _, st := collect(t, c, ""); st == nil || st.Reason != "max_age" || st.Code != nil {
		t.Fatalf("closed status = %+v, want max_age with no code", st)
	}
	if r := h.result(t); r.Reason != "max_age" {
		t.Fatalf("Run = %+v, want max_age", r)
	}
}

func TestShellIgnoringHangupIsKilled(t *testing.T) {
	h := newHarness(t, Config{Idle: 100 * time.Millisecond, Argv: []string{"/bin/sh", "-c", "trap '' HUP; sleep 60"}})
	h.attach(t).Close(websocket.StatusNormalClosure, "")
	if r := h.result(t); r.Reason != "idle" {
		t.Fatalf("Run = %+v, want idle", r)
	}
}

func TestDisplaced(t *testing.T) {
	h := newHarness(t, Config{Argv: []string{"/bin/sh", "-c", "echo first; read x; echo second-$x"}})
	a := h.attach(t)
	if out, _ := collect(t, a, "first"); !strings.Contains(out, "first") {
		t.Fatalf("a output = %q", out)
	}
	b := h.attach(t)
	if _, st := collect(t, a, ""); st == nil || st.Reason != "displaced" {
		t.Fatalf("a closed status = %+v, want displaced", st)
	}
	// The replay brings the new client what the shell already printed.
	write(t, b, websocket.MessageBinary, "z\n")
	out, st := collect(t, b, "")
	if !strings.Contains(out, "first") || !strings.Contains(out, "second-z") || st == nil || st.Reason != "exited" {
		t.Fatalf("b output %q status %+v, want the replay, second-z and exited", out, st)
	}
}

func TestBackpressurePause(t *testing.T) {
	h := newHarness(t, Config{Argv: []string{"/bin/sh", "-c", "while :; do echo 0123456789abcdef0123456789abcdef; done"}})
	c := h.attach(t)
	read(t, c)
	write(t, c, websocket.MessageText, `{"type":"pause"}`)
	// Drain what was queued before the pause took effect; then the reader
	// must stop, so the count of bytes read from the PTY stops growing.
	go func() {
		for {
			if _, _, err := c.Read(context.Background()); err != nil {
				return
			}
		}
	}()
	var last int64 = -1
	waitFor(t, "the PTY reader to stop while paused", func() bool {
		time.Sleep(200 * time.Millisecond)
		n := h.srv.outBytes.Load()
		same := n == last
		last = n
		return same
	})
	time.Sleep(300 * time.Millisecond)
	if n := h.srv.outBytes.Load(); n != last {
		t.Fatalf("read %d more bytes from the PTY while paused", n-last)
	}
	write(t, c, websocket.MessageText, `{"type":"resume"}`)
	waitFor(t, "the PTY reader to resume", func() bool { return h.srv.outBytes.Load() > last })
}

func TestBackpressureSlowClient(t *testing.T) {
	h := newHarness(t, Config{Argv: []string{"/bin/sh", "-c", "while :; do echo 0123456789abcdef0123456789abcdef; done"}})
	c := h.attach(t)
	// The client stops reading. The socket buffers fill and then the bounded
	// queue does, after which the PTY is not read any further.
	var last int64 = -1
	waitFor(t, "the PTY reader to block on a slow client", func() bool {
		time.Sleep(300 * time.Millisecond)
		n := h.srv.outBytes.Load()
		same := n == last
		last = n
		return same
	})
	_ = c
}

func TestInputFrameTooLarge(t *testing.T) {
	h := newHarness(t, Config{Argv: []string{"/bin/sh", "-c", "sleep 60"}})
	c := h.attach(t)
	write(t, c, websocket.MessageBinary, strings.Repeat("a", MaxInputFrame+1))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for {
		_, _, err := c.Read(ctx)
		if err == nil {
			continue
		}
		if s := websocket.CloseStatus(err); s != websocket.StatusMessageTooBig {
			t.Fatalf("close = %v (%v), want 1009", s, err)
		}
		return
	}
}

func TestBadControlFrame(t *testing.T) {
	h := newHarness(t, Config{Argv: []string{"/bin/sh", "-c", "sleep 60"}})
	c := h.attach(t)
	write(t, c, websocket.MessageText, `{not json`)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for {
		if _, _, err := c.Read(ctx); err != nil {
			if s := websocket.CloseStatus(err); s != websocket.StatusUnsupportedData {
				t.Fatalf("close = %v (%v), want 1003", s, err)
			}
			return
		}
	}
}

func TestKeepaliveDropsDeadClient(t *testing.T) {
	h := newHarness(t, Config{PingInterval: 100 * time.Millisecond, Argv: []string{"/bin/sh", "-c", "sleep 60"}})
	c := h.attach(t)
	_ = c // never read again, so no pong is ever processed
	waitFor(t, "the dead client to be dropped", func() bool {
		h.srv.mu.Lock()
		defer h.srv.mu.Unlock()
		return h.srv.client == nil
	})
	if !strings.Contains(h.log.String(), `"reason":"keepalive"`) {
		t.Errorf("detach log does not name keepalive:\n%s", h.log.String())
	}
}

func TestStartFailure(t *testing.T) {
	h := newHarness(t, Config{Argv: []string{"/nonexistent/shell"}})
	if _, st := collect(t, h.attach(t), ""); st == nil || st.Reason != "start_failed" {
		t.Fatalf("closed status = %+v, want start_failed", st)
	}
	if r := h.result(t); r.Reason != "start_failed" {
		t.Fatalf("Run = %+v, want start_failed", r)
	}
}

// TestNoTerminalBytesInLogs drives input and output carrying markers through
// the server at debug level and checks that neither reaches the log.
func TestNoTerminalBytesInLogs(t *testing.T) {
	h := newHarness(t, Config{Argv: []string{"/bin/sh", "-c", `read x; echo "OUT$x"; read y`}})
	c := h.attach(t)
	write(t, c, websocket.MessageText, `{"type":"resize","cols":90,"rows":30}`)
	write(t, c, websocket.MessageBinary, "inputmarker7731\n")
	if out, _ := collect(t, c, "OUTinputmarker7731"); !strings.Contains(out, "OUTinputmarker7731") {
		t.Fatalf("output = %q", out)
	}
	write(t, c, websocket.MessageBinary, "hunter2-password\n")
	if _, st := collect(t, c, ""); st == nil {
		t.Fatal("no closed status")
	}
	logs := h.log.String()
	if !strings.Contains(logs, `"msg":"attach"`) || !strings.Contains(logs, `"msg":"resize"`) {
		t.Fatalf("expected attach and resize events in the log:\n%s", logs)
	}
	for _, m := range []string{"inputmarker7731", "hunter2", "OUTinput", testToken} {
		if strings.Contains(logs, m) {
			t.Errorf("log contains %q:\n%s", m, logs)
		}
	}
}

func TestRing(t *testing.T) {
	r := ring{max: 8}
	if got := r.bytes(); len(got) != 0 {
		t.Fatalf("empty ring = %q", got)
	}
	r.write([]byte("abc"))
	r.write([]byte("defg"))
	if got := string(r.bytes()); got != "abcdefg" {
		t.Fatalf("got %q", got)
	}
	r.write([]byte("hij"))
	if got := string(r.bytes()); got != "cdefghij" {
		t.Fatalf("got %q, want the last 8 bytes", got)
	}
	r.write([]byte("0123456789"))
	if got := string(r.bytes()); got != "23456789" {
		t.Fatalf("got %q, want the last 8 bytes of a long write", got)
	}
	r.write([]byte("x"))
	if got := string(r.bytes()); got != "3456789x" {
		t.Fatalf("got %q", got)
	}
}

func TestLimiter(t *testing.T) {
	now := time.Unix(1000, 0)
	l := newLimiter(1000)
	if d := l.take(1000, now); d != 0 {
		t.Fatalf("the first second's burst waited %v", d)
	}
	if d := l.take(500, now); d != 500*time.Millisecond {
		t.Fatalf("over the burst: wait %v, want 500ms", d)
	}
	// 1.5 s later the debt of 500 is repaid and 1000 is back (capped).
	if d := l.take(1000, now.Add(1500*time.Millisecond)); d != 0 {
		t.Fatalf("after refill: wait %v, want 0", d)
	}
}
