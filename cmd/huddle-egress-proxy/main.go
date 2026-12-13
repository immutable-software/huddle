// Command huddle-egress-proxy is the provider egress proxy (IMM-3317): a
// stateless forward proxy that dials only what a signed Proxy-Authorization
// token from the API allows, and never a node, the control host, loopback,
// link-local or metadata address, or a cluster range the token does not open.
//
// Environment:
//
//	HUDDLE_EGRESS_PROXY_KEY         required, at least 32 bytes: the HMAC key shared with the API
//	HUDDLE_EGRESS_PROXY_ADDR        listen address (default :3128)
//	HUDDLE_EGRESS_PROXY_NEVER_CIDRS comma list the token can never open: the nodes and the control host
//	HUDDLE_EGRESS_PROXY_DENY_CIDRS  comma list a token's private CIDRs can open: Service and pod ranges
//	HUDDLE_EGRESS_PROXY_MAX_TUNNEL  longest CONNECT tunnel (default 1h)
//	HUDDLE_EGRESS_PROXY_IDLE_TUNNEL close a CONNECT tunnel after this long with no bytes either way (default 5m)
//	HUDDLE_EGRESS_PROXY_MAX_CONNS   most simultaneous client connections (default 512)
//	HUDDLE_EGRESS_PROXY_MAX_BODY    largest plain-HTTP request body in bytes (default 33554432)
//	HUDDLE_EGRESS_PROXY_REQUEST_TIMEOUT longest plain-HTTP exchange (default 10m)
//	HUDDLE_EGRESS_PROXY_LOG_LEVEL   debug, info, warn, error (default info)
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/net/netutil"

	"github.com/andrewmyhre/huddle/egressproxy"
)

type config struct {
	Key       []byte
	Addr      string
	Guard     egressproxy.Guard
	MaxTunnel time.Duration
	// IdleTunnel closes a quiet CONNECT tunnel.
	IdleTunnel time.Duration
	// MaxConns caps simultaneous client connections.
	MaxConns int
	// MaxBody caps a plain-HTTP request body in bytes.
	MaxBody int64
	// RequestTimeout bounds a plain-HTTP exchange.
	RequestTimeout time.Duration
	LogLevel       slog.Level
}

func loadConfig(get func(string) string) (config, error) {
	c := config{Addr: get("HUDDLE_EGRESS_PROXY_ADDR"), MaxTunnel: time.Hour,
		IdleTunnel: 5 * time.Minute, MaxConns: 512, MaxBody: 32 << 20, RequestTimeout: 10 * time.Minute}
	key, err := egressproxy.CheckKey(get("HUDDLE_EGRESS_PROXY_KEY"))
	if err != nil {
		return c, fmt.Errorf("HUDDLE_EGRESS_PROXY_KEY: %w", err)
	}
	c.Key = key
	if c.Addr == "" {
		c.Addr = ":3128"
	}
	if c.Guard.Never, err = egressproxy.ParseCIDRs(get("HUDDLE_EGRESS_PROXY_NEVER_CIDRS")); err != nil {
		return c, fmt.Errorf("HUDDLE_EGRESS_PROXY_NEVER_CIDRS: %w", err)
	}
	if c.Guard.Deny, err = egressproxy.ParseCIDRs(get("HUDDLE_EGRESS_PROXY_DENY_CIDRS")); err != nil {
		return c, fmt.Errorf("HUDDLE_EGRESS_PROXY_DENY_CIDRS: %w", err)
	}
	if v := get("HUDDLE_EGRESS_PROXY_MAX_TUNNEL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < time.Second {
			return c, errors.New("HUDDLE_EGRESS_PROXY_MAX_TUNNEL must be a duration of at least 1s, e.g. 1h")
		}
		c.MaxTunnel = d
	}
	if v := get("HUDDLE_EGRESS_PROXY_IDLE_TUNNEL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < time.Second {
			return c, errors.New("HUDDLE_EGRESS_PROXY_IDLE_TUNNEL must be a duration of at least 1s, e.g. 5m")
		}
		c.IdleTunnel = d
	}
	if v := get("HUDDLE_EGRESS_PROXY_REQUEST_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < time.Second {
			return c, errors.New("HUDDLE_EGRESS_PROXY_REQUEST_TIMEOUT must be a duration of at least 1s, e.g. 10m")
		}
		c.RequestTimeout = d
	}
	if v := get("HUDDLE_EGRESS_PROXY_MAX_CONNS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return c, errors.New("HUDDLE_EGRESS_PROXY_MAX_CONNS must be a positive integer")
		}
		c.MaxConns = n
	}
	if v := get("HUDDLE_EGRESS_PROXY_MAX_BODY"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 {
			return c, errors.New("HUDDLE_EGRESS_PROXY_MAX_BODY must be a positive number of bytes")
		}
		c.MaxBody = n
	}
	if v := get("HUDDLE_EGRESS_PROXY_LOG_LEVEL"); v != "" {
		if err := c.LogLevel.UnmarshalText([]byte(v)); err != nil {
			return c, fmt.Errorf("HUDDLE_EGRESS_PROXY_LOG_LEVEL: %w", err)
		}
	}
	return c, nil
}

func newHTTPServer(cfg config, log *slog.Logger) *http.Server {
	p := &egressproxy.Proxy{Key: cfg.Key, Dialer: &egressproxy.Dialer{Guard: cfg.Guard}, Log: log, MaxTunnel: cfg.MaxTunnel,
		IdleTunnel: cfg.IdleTunnel, MaxBody: cfg.MaxBody, RequestTimeout: cfg.RequestTimeout}
	return &http.Server{
		Addr: cfg.Addr, Handler: p,
		ReadHeaderTimeout: 10 * time.Second,
		// A hijacked CONNECT tunnel is outside these; the handler's own
		// deadlines bound it.
		ReadTimeout:    cfg.RequestTimeout + 30*time.Second,
		WriteTimeout:   cfg.RequestTimeout + 30*time.Second,
		IdleTimeout:    60 * time.Second,
		MaxHeaderBytes: 16 << 10,
	}
}

// listen opens the listener, serving at most cfg.MaxConns connections at once;
// further clients wait in the accept backlog until one finishes.
func listen(cfg config) (net.Listener, error) {
	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return nil, err
	}
	return netutil.LimitListener(ln, cfg.MaxConns), nil
}

func main() {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "huddle-egress-proxy:", err)
		os.Exit(1)
	}
	log := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: cfg.LogLevel})).With("service", "huddle-egress-proxy")
	hs := newHTTPServer(cfg, log)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		sctx, c := context.WithTimeout(context.Background(), 10*time.Second)
		defer c()
		hs.Shutdown(sctx)
	}()
	ln, err := listen(cfg)
	if err != nil {
		log.Error("listen", "err", err)
		os.Exit(1)
	}
	log.Info("listening", "addr", cfg.Addr, "maxConns", cfg.MaxConns)
	if err := hs.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error("exiting", "err", err)
		os.Exit(1)
	}
}
