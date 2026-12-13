package main

import (
	"bufio"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

var key = strings.Repeat("k", 32)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestConfigRequiresKey(t *testing.T) {
	for _, k := range []string{"", "short"} {
		if _, err := loadConfig(env(map[string]string{"HUDDLE_EGRESS_PROXY_KEY": k})); err == nil {
			t.Fatalf("started with key %q", k)
		}
	}
}

func TestConfig(t *testing.T) {
	c, err := loadConfig(env(map[string]string{"HUDDLE_EGRESS_PROXY_KEY": key + "\n"}))
	if err != nil || c.Addr != ":3128" || len(c.Key) != 32 || len(c.Guard.Never) != 0 {
		t.Fatalf("%+v %v", c, err)
	}
	c, err = loadConfig(env(map[string]string{"HUDDLE_EGRESS_PROXY_KEY": key, "HUDDLE_EGRESS_PROXY_NEVER_CIDRS": "192.168.77.10/32, 192.168.77.1", "HUDDLE_EGRESS_PROXY_DENY_CIDRS": "10.96.0.0/12", "HUDDLE_EGRESS_PROXY_MAX_TUNNEL": "5m"}))
	if err != nil || len(c.Guard.Never) != 2 || len(c.Guard.Deny) != 1 || c.MaxTunnel.Minutes() != 5 {
		t.Fatalf("%+v %v", c, err)
	}
	for _, bad := range []map[string]string{{"HUDDLE_EGRESS_PROXY_NEVER_CIDRS": "nope"}, {"HUDDLE_EGRESS_PROXY_DENY_CIDRS": "10.0.0.0/99"}, {"HUDDLE_EGRESS_PROXY_MAX_TUNNEL": "0"}, {"HUDDLE_EGRESS_PROXY_LOG_LEVEL": "loud"}} {
		bad["HUDDLE_EGRESS_PROXY_KEY"] = key
		if _, err := loadConfig(env(bad)); err == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
}

func TestConfigLimits(t *testing.T) {
	c, err := loadConfig(env(map[string]string{"HUDDLE_EGRESS_PROXY_KEY": key}))
	if err != nil || c.MaxConns != 512 || c.IdleTunnel != 5*time.Minute || c.MaxBody != 32<<20 || c.RequestTimeout != 10*time.Minute {
		t.Fatalf("defaults: %+v %v", c, err)
	}
	c, err = loadConfig(env(map[string]string{"HUDDLE_EGRESS_PROXY_KEY": key, "HUDDLE_EGRESS_PROXY_MAX_CONNS": "7", "HUDDLE_EGRESS_PROXY_IDLE_TUNNEL": "30s", "HUDDLE_EGRESS_PROXY_MAX_BODY": "1024", "HUDDLE_EGRESS_PROXY_REQUEST_TIMEOUT": "2m"}))
	if err != nil || c.MaxConns != 7 || c.IdleTunnel != 30*time.Second || c.MaxBody != 1024 || c.RequestTimeout != 2*time.Minute {
		t.Fatalf("set: %+v %v", c, err)
	}
	for _, bad := range []map[string]string{{"HUDDLE_EGRESS_PROXY_MAX_CONNS": "0"}, {"HUDDLE_EGRESS_PROXY_MAX_BODY": "-1"}, {"HUDDLE_EGRESS_PROXY_IDLE_TUNNEL": "0"}, {"HUDDLE_EGRESS_PROXY_REQUEST_TIMEOUT": "x"}} {
		bad["HUDDLE_EGRESS_PROXY_KEY"] = key
		if _, err := loadConfig(env(bad)); err == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
}

// With MaxConns 1 a second client is not served until the first goes away.
func TestConnectionLimit(t *testing.T) {
	cfg := config{Key: []byte(key), Addr: "127.0.0.1:0", MaxConns: 1, MaxTunnel: time.Hour, IdleTunnel: time.Minute, MaxBody: 1024, RequestTimeout: time.Minute}
	ln, err := listen(cfg)
	if err != nil {
		t.Fatal(err)
	}
	hs := newHTTPServer(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	go hs.Serve(ln)
	t.Cleanup(func() { hs.Close() })

	first, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	io.WriteString(first, "GET /healthz HTTP/1.1\r\nHost: x\r\n\r\n")
	if _, err := http.ReadResponse(bufio.NewReader(first), nil); err != nil {
		t.Fatal(err)
	}
	second, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	io.WriteString(second, "GET /healthz HTTP/1.1\r\nHost: x\r\n\r\n")
	second.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
	if _, err := http.ReadResponse(bufio.NewReader(second), nil); err == nil {
		t.Fatal("second connection was served while the first held the only slot")
	}
	first.Close()
	second.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := http.ReadResponse(bufio.NewReader(second), nil); err != nil {
		t.Fatalf("second connection not served after the first closed: %v", err)
	}
}
