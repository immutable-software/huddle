//go:build linux

package main

// The PTY server protocol (docs/session-shell-server.md; design
// docs/design/session-shell.md, section 2).
//
// Routes:
//
//	GET /healthz  200 "ok", no auth: the readiness probe.
//	GET /shell    a WebSocket upgrade with `Authorization: Bearer <token>`
//	              (constant-time compare). 401 without a valid token, before
//	              the upgrade; 410 once the server is shutting down.
//
// One client at a time: a new attach displaces the current one, which gets
// status closed with reason "displaced". The shell starts on the first
// attach, in the configured directory and environment, at 80x24.
//
// Frames:
//
//   - Binary, client to server: terminal input, written to the PTY as is.
//     At most 64 KiB per frame; a larger one closes the socket with 1009.
//   - Binary, server to client: terminal output, at most 32 KiB per frame.
//   - Text, client to server, one JSON object with a "type":
//     {"type":"resize","cols":N,"rows":N}  1 to 1000 each, applied to the PTY
//     {"type":"pause"}                     stop reading the PTY
//     {"type":"resume"}                    read it again
//     {"type":"ping"}                      answered with {"type":"pong"}
//     Unknown types are ignored; malformed JSON closes with 1003.
//   - Text, server to client:
//     {"type":"status","state":"ready"}    first frame after an attach,
//     followed by the replay: up to 256 KiB of the most recent output
//     {"type":"pong"}
//     {"type":"status","state":"closed","reason":R[,"code":N]}  last frame
//     R is exited (code: the shell's exit status), displaced, idle,
//     max_age, terminated, keepalive, write_timeout or start_failed.
//
// Keepalive: a WebSocket ping every 25 seconds; two missed pongs close the
// socket. Backpressure: one goroutine reads the PTY into a bounded queue of
// four 32 KiB chunks per client and blocks when it is full, so the PTY is
// read only as fast as the socket drains, and not at all while paused; with
// no client attached it reads into the replay ring only. Output is limited
// to 4 MiB/s. Limits: 10 minutes with no client attached, 8 hours in all;
// either ends the shell (SIGHUP to its process group, SIGKILL 5 seconds
// later) and the server. The server also exits when the shell exits.
//
// Terminal input and output are never logged, at any level: the log carries
// events, sizes and byte counts only.

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/creack/pty"
)

// Protocol limits.
const (
	MaxInputFrame   = 64 << 10
	OutputChunk     = 32 << 10
	RingBytes       = 256 << 10
	OutputRate      = 4 << 20
	OutputQueue     = 4
	MaxDimension    = 1000
	DefaultPing     = 25 * time.Second
	DefaultKill     = 5 * time.Second
	DefaultWriteMax = 60 * time.Second
)

// Config is one server's settings. Zero durations take the defaults.
type Config struct {
	Token  string
	Argv   []string
	Dir    string
	Env    []string
	Idle   time.Duration
	MaxAge time.Duration
	Log    *slog.Logger

	PingInterval time.Duration // DefaultPing
	KillGrace    time.Duration // DefaultKill
	WriteTimeout time.Duration // DefaultWriteMax
	Rate         int           // bytes per second, OutputRate
}

// Result is how the server ended.
type Result struct {
	Reason   string
	ExitCode int // the shell's exit status, -1 if it did not exit by itself
}

// Server is one shell and its single attached client.
type Server struct {
	cfg  Config
	log  *slog.Logger
	mux  *http.ServeMux
	stop chan string
	done chan struct{}

	mu       sync.Mutex
	client   *client
	ring     ring
	started  bool
	finished bool
	ptmx     *os.File
	pid      int
	exit     <-chan syscall.WaitStatus
	idle     *time.Timer
	// startedCh is closed when the shell has started; readerDone when
	// the PTY reader has stopped.
	startedCh, readerDone chan struct{}

	inBytes, outBytes, attaches atomic.Int64
}

type client struct {
	conn    *websocket.Conn
	out     chan []byte // terminal output, bounded
	ctl     chan []byte // pong replies
	done    chan struct{}
	written chan struct{} // closed when the writer has ended (close handshake included)
	sent    chan struct{} // closed when the writer has sent its last frame or failed
	once    sync.Once
	reason  string
	code    *int
	paused  bool // under Server.mu
	wake    chan struct{}
}

func (c *client) finish(reason string, code *int) {
	c.once.Do(func() {
		c.reason, c.code = reason, code
		close(c.done)
	})
}

// NewServer returns a server; Run starts its clocks.
func NewServer(cfg Config) *Server {
	if cfg.Idle <= 0 {
		cfg.Idle = DefaultIdle
	}
	if cfg.MaxAge <= 0 {
		cfg.MaxAge = DefaultMaxAge
	}
	if cfg.PingInterval <= 0 {
		cfg.PingInterval = DefaultPing
	}
	if cfg.KillGrace <= 0 {
		cfg.KillGrace = DefaultKill
	}
	if cfg.WriteTimeout <= 0 {
		cfg.WriteTimeout = DefaultWriteMax
	}
	if cfg.Rate <= 0 {
		cfg.Rate = OutputRate
	}
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	s := &Server{cfg: cfg, log: cfg.Log, stop: make(chan string, 1), done: make(chan struct{}), startedCh: make(chan struct{}), ring: ring{max: RingBytes}}
	// The idle clock runs from the start: nobody may attach at all.
	s.idle = time.AfterFunc(cfg.Idle, func() { s.Stop("idle") })
	s.mux = http.NewServeMux()
	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("ok"))
	})
	s.mux.HandleFunc("GET /shell", s.handleShell)
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.mux.ServeHTTP(w, r) }

// Stop asks Run to end the shell with reason. The first reason wins.
func (s *Server) Stop(reason string) {
	select {
	case s.stop <- reason:
	default:
	}
}

func (s *Server) authorized(r *http.Request) bool {
	h := r.Header.Get("Authorization")
	const p = "Bearer "
	if len(h) < len(p) || !strings.EqualFold(h[:len(p)], p) {
		return false
	}
	got := sha256.Sum256([]byte(h[len(p):]))
	want := sha256.Sum256([]byte(s.cfg.Token))
	return subtle.ConstantTimeCompare(got[:], want[:]) == 1
}

// Run runs the shell's lifetime: it waits for the first of the shell's exit,
// the idle timeout, the maximum age or Stop, ends the shell, closes the
// client and returns.
func (s *Server) Run() Result {
	maxAge := time.AfterFunc(s.cfg.MaxAge, func() { s.Stop("max_age") })
	defer maxAge.Stop()
	res := Result{ExitCode: -1}
	var exit <-chan syscall.WaitStatus
	select {
	case <-s.startedCh:
		s.mu.Lock()
		exit = s.exit
		s.mu.Unlock()
	case res.Reason = <-s.stop:
	}
	if exit != nil {
		select {
		case ws := <-exit:
			res.Reason, res.ExitCode = "exited", exitCode(ws)
		case res.Reason = <-s.stop:
			res.ExitCode = s.kill(exit)
		}
	}

	s.mu.Lock()
	s.finished = true
	s.idle.Stop()
	c, ptmx := s.client, s.ptmx
	s.mu.Unlock()
	if ptmx != nil {
		// Let the reader drain what the shell wrote before it exited; a
		// background job still holding the terminal does not hold us.
		select {
		case <-s.ptyDone():
		case <-time.After(2 * time.Second):
		}
		ptmx.Close()
		s.mu.Lock()
		pid := s.pid
		s.mu.Unlock()
		// Whatever the shell left in its process group goes with it.
		killGroup(pid, syscall.SIGKILL)
	}
	if c != nil {
		var code *int
		if res.Reason == "exited" {
			code = &res.ExitCode
		}
		c.finish(res.Reason, code)
		// Wait for the closed status to be written, not for the close
		// handshake, which a client that stopped reading never completes.
		select {
		case <-c.sent:
		case <-time.After(5 * time.Second):
		}
	}
	close(s.done)
	return res
}

// kill ends the shell's process group: SIGHUP, as a closed terminal would,
// then SIGKILL after the grace period. It returns -1: the shell was stopped.
func (s *Server) kill(exit <-chan syscall.WaitStatus) int {
	s.mu.Lock()
	pid := s.pid
	s.mu.Unlock()
	killGroup(pid, syscall.SIGHUP)
	select {
	case <-exit:
		return -1
	case <-time.After(s.cfg.KillGrace):
	}
	killGroup(pid, syscall.SIGKILL)
	select {
	case <-exit:
	case <-time.After(s.cfg.KillGrace):
	}
	return -1
}

// killGroup signals the shell's process group (the shell is its session and
// group leader). pid 0 would be this process's own group, so it is refused.
func killGroup(pid int, sig syscall.Signal) {
	if pid > 1 {
		_ = syscall.Kill(-pid, sig)
	}
}

func exitCode(ws syscall.WaitStatus) int {
	if ws.Exited() {
		return ws.ExitStatus()
	}
	if ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return -1
}

func (s *Server) ptyDone() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readerDone
}

// start starts the shell in a PTY. Called with s.mu held.
func (s *Server) start() error {
	cmd := exec.Command(s.cfg.Argv[0], s.cfg.Argv[1:]...)
	cmd.Dir = s.cfg.Dir
	cmd.Env = s.cfg.Env
	var ptmx *os.File
	exit, err := startChild(func() (int, error) {
		f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: 80, Rows: 24})
		if err != nil {
			return 0, err
		}
		ptmx = f
		return cmd.Process.Pid, nil
	})
	if err != nil {
		return err
	}
	s.ptmx, s.pid, s.exit, s.started = ptmx, cmd.Process.Pid, exit, true
	s.readerDone = make(chan struct{})
	go s.readPTY(ptmx, s.readerDone)
	close(s.startedCh)
	return nil
}

// readPTY is the one reader of the PTY: into the ring always, and into the
// attached client's bounded queue, blocking while it is full or paused.
func (s *Server) readPTY(ptmx *os.File, done chan struct{}) {
	defer close(done)
	lim := newLimiter(s.cfg.Rate)
	buf := make([]byte, OutputChunk)
	for {
		s.waitUnpaused()
		n, err := ptmx.Read(buf)
		if n > 0 {
			time.Sleep(lim.take(n, time.Now()))
			chunk := append([]byte(nil), buf[:n]...)
			s.outBytes.Add(int64(n))
			s.mu.Lock()
			s.ring.write(chunk)
			c := s.client
			s.mu.Unlock()
			if c != nil {
				select {
				case c.out <- chunk:
				case <-c.done:
				}
			}
		}
		if err != nil {
			return
		}
	}
}

func (s *Server) waitUnpaused() {
	for {
		s.mu.Lock()
		c := s.client
		paused := c != nil && c.paused
		s.mu.Unlock()
		if !paused {
			return
		}
		select {
		case <-c.wake:
		case <-c.done:
		case <-s.done:
			return
		}
	}
}

func (s *Server) handleShell(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(r) {
		s.log.Warn("refused", "remote", r.RemoteAddr)
		w.Header().Set("WWW-Authenticate", "Bearer")
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	s.mu.Lock()
	finished := s.finished
	s.mu.Unlock()
	if finished {
		http.Error(w, "shell closed", http.StatusGone)
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		s.log.Warn("upgrade failed", "remote", r.RemoteAddr, "err", err)
		return
	}
	conn.SetReadLimit(MaxInputFrame)
	c := &client{conn: conn, out: make(chan []byte, OutputQueue), ctl: make(chan []byte, 4), done: make(chan struct{}), written: make(chan struct{}), sent: make(chan struct{}), wake: make(chan struct{}, 1)}

	s.mu.Lock()
	if s.finished {
		s.mu.Unlock()
		conn.Close(websocket.StatusGoingAway, "shell closed")
		return
	}
	var startErr error
	if !s.started {
		if startErr = s.start(); startErr != nil {
			s.log.Error("shell start failed", "err", startErr)
		}
	}
	old := s.client
	replay := s.ring.bytes()
	s.client = c
	s.idle.Stop()
	s.mu.Unlock()

	n := s.attaches.Add(1)
	if old != nil {
		old.finish("displaced", nil)
	}
	s.log.Info("attach", "remote", r.RemoteAddr, "attaches", n)
	go s.writeLoop(c, replay)
	if startErr != nil {
		c.finish("start_failed", nil)
		s.Stop("start_failed")
	} else {
		go s.keepalive(c)
		s.readLoop(c)
	}
	<-c.written

	// Log before the client is released: anything that sees s.client cleared may then rely on the line being written.
	s.log.Info("detach", "remote", r.RemoteAddr, "reason", c.reason, "bytes_in_total", s.inBytes.Load(), "bytes_out_total", s.outBytes.Load())
	s.mu.Lock()
	if s.client == c {
		s.client = nil
		if !s.finished {
			s.idle.Reset(s.cfg.Idle)
		}
	}
	s.mu.Unlock()
}

type control struct {
	Type string `json:"type"`
	Cols int    `json:"cols,omitempty"`
	Rows int    `json:"rows,omitempty"`
}

// readLoop reads the client's frames until the socket closes.
func (s *Server) readLoop(c *client) {
	for {
		typ, data, err := c.conn.Read(context.Background())
		if err != nil {
			if websocket.CloseStatus(err) == websocket.StatusMessageTooBig {
				c.finish("input_too_large", nil)
			}
			c.finish("client", nil)
			return
		}
		select {
		case <-c.done:
			return
		default:
		}
		if typ == websocket.MessageBinary {
			s.inBytes.Add(int64(len(data)))
			s.mu.Lock()
			ptmx := s.ptmx
			s.mu.Unlock()
			if _, err := ptmx.Write(data); err != nil {
				c.finish("client", nil)
				return
			}
			continue
		}
		var m control
		if err := json.Unmarshal(data, &m); err != nil {
			c.conn.Close(websocket.StatusUnsupportedData, "bad control frame")
			c.finish("bad_control", nil)
			return
		}
		switch m.Type {
		case "resize":
			if m.Cols < 1 || m.Rows < 1 || m.Cols > MaxDimension || m.Rows > MaxDimension {
				continue
			}
			s.mu.Lock()
			ptmx := s.ptmx
			s.mu.Unlock()
			_ = pty.Setsize(ptmx, &pty.Winsize{Cols: uint16(m.Cols), Rows: uint16(m.Rows)})
			s.log.Debug("resize", "cols", m.Cols, "rows", m.Rows)
		case "pause", "resume":
			s.mu.Lock()
			c.paused = m.Type == "pause"
			s.mu.Unlock()
			select {
			case c.wake <- struct{}{}:
			default:
			}
		case "ping":
			select {
			case c.ctl <- []byte(`{"type":"pong"}`):
			default:
			}
		}
	}
}

// writeLoop is the client's only writer of data frames: the ready status,
// the replay, then output and pongs, and on finish whatever output is
// queued and the closed status.
func (s *Server) writeLoop(c *client, replay []byte) {
	defer close(c.written)
	defer c.conn.Close(websocket.StatusNormalClosure, "")
	var sentOnce sync.Once
	defer sentOnce.Do(func() { close(c.sent) })
	write := func(typ websocket.MessageType, b []byte) bool {
		ctx, cancel := context.WithTimeout(context.Background(), s.cfg.WriteTimeout)
		defer cancel()
		if err := c.conn.Write(ctx, typ, b); err != nil {
			if ctx.Err() != nil {
				c.finish("write_timeout", nil)
			} else {
				c.finish("client", nil)
			}
			return false
		}
		return true
	}
	ok := write(websocket.MessageText, []byte(`{"type":"status","state":"ready"}`))
	for len(replay) > 0 && ok {
		n := min(len(replay), OutputChunk)
		ok = write(websocket.MessageBinary, replay[:n])
		replay = replay[n:]
	}
	for ok {
		select {
		case b := <-c.out:
			ok = write(websocket.MessageBinary, b)
		case b := <-c.ctl:
			ok = write(websocket.MessageText, b)
		case <-c.done:
		drain:
			for ok {
				select {
				case b := <-c.out:
					ok = write(websocket.MessageBinary, b)
				default:
					break drain
				}
			}
			if ok {
				st, _ := json.Marshal(struct {
					Type   string `json:"type"`
					State  string `json:"state"`
					Reason string `json:"reason"`
					Code   *int   `json:"code,omitempty"`
				}{"status", "closed", c.reason, c.code})
				write(websocket.MessageText, st)
				sentOnce.Do(func() { close(c.sent) })
				c.conn.Close(websocket.StatusNormalClosure, c.reason)
			}
			return
		}
	}
}

// keepalive pings every interval; two missed pongs in a row finish the client.
func (s *Server) keepalive(c *client) {
	t := time.NewTicker(s.cfg.PingInterval)
	defer t.Stop()
	missed := 0
	for {
		select {
		case <-c.done:
			return
		case <-t.C:
		}
		ctx, cancel := context.WithTimeout(context.Background(), s.cfg.PingInterval)
		err := c.conn.Ping(ctx)
		cancel()
		if err == nil {
			missed = 0
			continue
		}
		if missed++; missed >= 2 {
			c.finish("keepalive", nil)
			c.conn.CloseNow()
			return
		}
	}
}

// ring keeps the most recent max bytes of output for the replay, in a
// circular buffer allocated on the first write.
type ring struct {
	max      int
	buf      []byte
	start, n int
}

func (r *ring) write(b []byte) {
	if r.buf == nil {
		r.buf = make([]byte, r.max)
	}
	if len(b) >= r.max {
		copy(r.buf, b[len(b)-r.max:])
		r.start, r.n = 0, r.max
		return
	}
	end := (r.start + r.n) % r.max
	k := copy(r.buf[end:], b)
	copy(r.buf, b[k:])
	r.n += len(b)
	if r.n > r.max {
		r.start = (r.start + r.n - r.max) % r.max
		r.n = r.max
	}
}

func (r *ring) bytes() []byte {
	out := make([]byte, r.n)
	k := copy(out, r.buf[r.start:min(r.start+r.n, len(r.buf))])
	copy(out[k:], r.buf[:r.n-k])
	return out
}

// limiter is a token bucket of rate bytes per second with a one-second burst.
type limiter struct {
	rate   float64
	tokens float64
	last   time.Time
}

func newLimiter(rate int) *limiter { return &limiter{rate: float64(rate), tokens: float64(rate)} }

// take spends n bytes at now and returns how long to wait before using them.
func (l *limiter) take(n int, now time.Time) time.Duration {
	if !l.last.IsZero() {
		l.tokens = min(l.rate, l.tokens+now.Sub(l.last).Seconds()*l.rate)
	}
	l.last = now
	l.tokens -= float64(n)
	if l.tokens >= 0 {
		return 0
	}
	return time.Duration(-l.tokens / l.rate * float64(time.Second))
}
