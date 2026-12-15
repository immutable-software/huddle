//go:build linux

// Command huddle-shell is the PTY server of a session shell pod (IMM-3403,
// design docs/design/session-shell.md sections 1 and 2). It runs as the
// command of the shell pod, in the session's own image: an init container
// from the huddle-go-shell image runs `huddle-shell install /shell`, which
// copies this static binary into a read-only emptyDir, and the shell
// container's command is /shell/huddle-shell.
//
// The API reaches it by pod IP with a per-pod bearer token, as it reaches the
// per-volume files brokers. It starts the image's login shell in a PTY on the
// first attach and serves one WebSocket at a time on /shell. The protocol is
// in server.go and docs/design/session-shell.md (section 2, "The PTY server
// protocol").
//
// Usage:
//
//	huddle-shell                serve (the shell container's command)
//	huddle-shell install <dir>  copy this binary to <dir>/huddle-shell (the init container)
//
// Environment (serve):
//
//	HUDDLE_SHELL_TOKEN      required, at least 32 bytes after trimming whitespace; removed
//	                        from the shell's environment
//	HUDDLE_SHELL_ADDR       listen address (default :7681)
//	HUDDLE_SHELL_DIR        the shell's working directory (default: this process's)
//	HUDDLE_SHELL_IDLE       exit after this long with no client attached (default and
//	                        maximum 10m)
//	HUDDLE_SHELL_MAX_AGE    exit this long after start, attached or not (default and
//	                        maximum 8h)
//	HUDDLE_SHELL_LOG_LEVEL  debug, info, warn, error (default info)
//
// Every HUDDLE_SHELL_* variable is removed from the shell's environment; the
// rest (the project secrets, HOME, the session ids) is passed on unchanged.
// It never logs terminal input or output, at any level.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// MinTokenBytes is the shortest token accepted, as for the files broker.
const MinTokenBytes = 32

// The owner's limits (IMM-3396, 2026-12-15). The environment may lower them,
// never raise them.
const (
	DefaultIdle   = 10 * time.Minute
	DefaultMaxAge = 8 * time.Hour
)

type config struct {
	Token    string
	Addr     string
	Dir      string
	Idle     time.Duration
	MaxAge   time.Duration
	LogLevel slog.Level
}

func loadConfig(get func(string) string) (config, error) {
	c := config{Token: strings.TrimSpace(get("HUDDLE_SHELL_TOKEN")), Addr: get("HUDDLE_SHELL_ADDR"), Dir: get("HUDDLE_SHELL_DIR"), Idle: DefaultIdle, MaxAge: DefaultMaxAge}
	if len(c.Token) < MinTokenBytes {
		return c, fmt.Errorf("HUDDLE_SHELL_TOKEN must be at least %d bytes", MinTokenBytes)
	}
	if c.Addr == "" {
		c.Addr = ":7681"
	}
	for _, d := range []struct {
		env string
		dst *time.Duration
		max time.Duration
	}{{"HUDDLE_SHELL_IDLE", &c.Idle, DefaultIdle}, {"HUDDLE_SHELL_MAX_AGE", &c.MaxAge, DefaultMaxAge}} {
		if v := get(d.env); v != "" {
			n, err := time.ParseDuration(v)
			if err != nil || n < time.Second || n > d.max {
				return c, fmt.Errorf("%s must be a duration from 1s to %s", d.env, d.max)
			}
			*d.dst = n
		}
	}
	if v := get("HUDDLE_SHELL_LOG_LEVEL"); v != "" {
		if err := c.LogLevel.UnmarshalText([]byte(v)); err != nil {
			return c, fmt.Errorf("HUDDLE_SHELL_LOG_LEVEL: %w", err)
		}
	}
	return c, nil
}

// shellEnv is the environment handed to the shell: this process's, minus
// every HUDDLE_SHELL_* variable (the token above all), with a TERM.
func shellEnv(environ []string) []string {
	out := make([]string, 0, len(environ)+1)
	term := false
	for _, kv := range environ {
		if strings.HasPrefix(kv, "HUDDLE_SHELL_") {
			continue
		}
		term = term || strings.HasPrefix(kv, "TERM=")
		out = append(out, kv)
	}
	if !term {
		out = append(out, "TERM=xterm-256color")
	}
	return out
}

// loginShell is the image's login shell: bash if it has one, else sh.
func loginShell(exists func(string) bool) []string {
	for _, p := range []string{"/bin/bash", "/usr/bin/bash"} {
		if exists(p) {
			return []string{p, "-l"}
		}
	}
	return []string{"/bin/sh", "-l"}
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// install copies the running binary to dir/huddle-shell, mode 0555, through
// a temporary file and a rename so a half-written binary is never run.
func install(self, dir string) error {
	src, err := os.Open(self)
	if err != nil {
		return err
	}
	defer src.Close()
	tmp, err := os.CreateTemp(dir, ".huddle-shell-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(tmp, src); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o555); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, "huddle-shell"))
}

func main() {
	if len(os.Args) > 1 {
		if os.Args[1] != "install" || len(os.Args) != 3 {
			fmt.Fprintln(os.Stderr, "usage: huddle-shell [install <dir>]")
			os.Exit(2)
		}
		self, err := os.Executable()
		if err == nil {
			err = install(self, os.Args[2])
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "huddle-shell install:", err)
			os.Exit(1)
		}
		return
	}
	os.Exit(serve())
}

func serve() int {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "huddle-shell:", err)
		return 1
	}
	log := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: cfg.LogLevel})).With("service", "huddle-shell")

	// The shell runs as this process's uid, so without this it could read
	// the token from /proc/<pid>/environ. A non-dumpable process's /proc
	// files are root's; the shell's own exec resets the flag for itself.
	if err := unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0); err != nil {
		log.Error("prctl PR_SET_DUMPABLE", "err", err)
		return 1
	}
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "HUDDLE_SHELL_") {
			os.Unsetenv(k)
		}
	}
	// As PID 1 (the container's command) orphans are reparented here; when
	// not PID 1, become their subreaper so they are still reaped.
	if os.Getpid() != 1 {
		_ = unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0)
	}
	startReaper()

	dir := cfg.Dir
	if dir == "" {
		if dir, err = os.Getwd(); err != nil {
			log.Error("working directory", "err", err)
			return 1
		}
	}
	srv := NewServer(Config{
		Token:  cfg.Token,
		Argv:   loginShell(fileExists),
		Dir:    dir,
		Env:    shellEnv(os.Environ()),
		Idle:   cfg.Idle,
		MaxAge: cfg.MaxAge,
		Log:    log,
	})
	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		log.Error("listen", "addr", cfg.Addr, "err", err)
		return 1
	}
	hs := &http.Server{
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	go func() {
		if err := hs.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("serve", "err", err)
			srv.Stop("serve_failed")
		}
	}()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		<-sig
		srv.Stop("terminated")
	}()
	log.Info("listening", "addr", ln.Addr().String(), "dir", dir, "idle", cfg.Idle.String(), "max_age", cfg.MaxAge.String())
	res := srv.Run()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = hs.Shutdown(ctx)
	log.Info("exit", "reason", res.Reason, "shell_exit_code", res.ExitCode)
	if res.Reason == "start_failed" || res.Reason == "serve_failed" {
		return 1
	}
	return 0
}
