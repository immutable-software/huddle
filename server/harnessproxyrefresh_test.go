package server

import (
	"context"
	"net/netip"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/egressproxy"
	harnessv1 "github.com/andrewmyhre/huddle/harness/gen/harnessv1"
)

// IMM-3319: a harness re-asks for its short-lived egress proxy token while the
// session lives, and a stopped session is never given another.

type proxyTokenSession struct {
	LabSession
	got []*harnessv1.ProxyToken
}

func (s *proxyTokenSession) RespondProxyToken(_ context.Context, r *harnessv1.ProxyToken) error {
	s.got = append(s.got, r)
	return nil
}

func proxyRun(t *testing.T) *sessionRun {
	t.Helper()
	px, err := NewProviderProxy("http://huddle-egress-proxy.ns.svc.cluster.local:3128", testProxyKey)
	if err != nil {
		t.Fatal(err)
	}
	lp, err := px.launch([]string{"llama.example:9100"}, []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16")})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return &sessionRun{ctx: ctx, log: zap.NewNop(), proxy: lp}
}

func ask(r *sessionRun, s *proxyTokenSession, id string) *harnessv1.ProxyToken {
	r.serveProxyToken(s, &harnessv1.FromHarness{Msg: &harnessv1.FromHarness_ProxyTokenRequest{ProxyTokenRequest: &harnessv1.ProxyTokenRequest{RequestId: id}}})
	return s.got[len(s.got)-1]
}

func TestProxyTokenIsReissuedWhileLive(t *testing.T) {
	t.Parallel()
	r, s := proxyRun(t), &proxyTokenSession{}
	res := ask(r, s, "a")
	if res.GetRequestId() != "a" || res.GetError() != "" || res.GetToken() == "" || res.GetTtlSeconds() != int64(harnessProxyTokenTTL.Seconds()) {
		t.Fatalf("answer = %+v", res)
	}
	c, err := egressproxy.Verify([]byte(testProxyKey), res.GetToken(), time.Now())
	if err != nil || len(c.Hosts) != 1 || c.Hosts[0] != "llama.example:9100" || len(c.PrivateCIDRs) != 1 {
		t.Fatalf("the proxy refuses the fresh token or it names other claims: %+v, %v", c, err)
	}
	if harnessProxyTokenTTL > time.Hour {
		t.Errorf("token ttl %v, want at most an hour", harnessProxyTokenTTL)
	}
}

func TestProxyTokenRefusedAfterStop(t *testing.T) {
	t.Parallel()
	stops := map[string]func(r *sessionRun){
		"stopping":  func(r *sessionRun) { r.stopping = true },
		"closing":   func(r *sessionRun) { r.closing = true },
		"stopped":   func(r *sessionRun) { r.userStopped = true },
		"cancelled": func(r *sessionRun) { r.ctx = canceled() },
	}
	for name, stop := range stops {
		r, s := proxyRun(t), &proxyTokenSession{}
		if res := ask(r, s, "1"); res.GetToken() == "" {
			t.Fatalf("%s: no token before the stop", name)
		}
		r.mu.Lock()
		stop(r)
		r.mu.Unlock()
		if res := ask(r, s, "2"); res.GetToken() != "" || res.GetError() == "" || res.GetRequestId() != "2" {
			t.Errorf("%s: answer after the stop = %+v, want an error and no token", name, res)
		}
	}
}

func canceled() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

func TestProxyTokenNotIssuedWithoutProxy(t *testing.T) {
	t.Parallel()
	r, s := proxyRun(t), &proxyTokenSession{}
	r.proxy = nil
	if res := ask(r, s, "1"); res.GetToken() != "" || res.GetError() == "" {
		t.Errorf("answer = %+v", res)
	}
}
