package main

import (
	"strings"
	"testing"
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
