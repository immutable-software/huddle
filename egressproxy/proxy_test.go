package egressproxy

import (
	"bufio"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type fakeResolver map[string][]string

func (f fakeResolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	v, ok := f[host]
	if !ok {
		return nil, fmt.Errorf("no such host %s", host)
	}
	var out []netip.Addr
	for _, s := range v {
		out = append(out, netip.MustParseAddr(s))
	}
	return out, nil
}

var testGuard = Guard{
	Never: mustPrefixes("192.168.77.10/32", "192.168.77.1/32"),
	Deny:  mustPrefixes("10.96.0.0/12", "10.244.0.0/16"),
}

func TestCheckIP(t *testing.T) {
	allow := mustPrefixes("192.168.77.29/32", "10.96.5.0/24")
	cases := []struct {
		ip    string
		allow []netip.Prefix
		ok    bool
	}{
		{"8.8.8.8", nil, true},
		{"2606:4700::1111", nil, true},
		{"169.254.169.254", nil, false},
		{"169.254.169.254", mustPrefixes("169.254.0.0/16", "0.0.0.0/0"), false},
		{"fd00:ec2::254", nil, false},
		{"fd00:ec2::254", mustPrefixes("fc00::/7"), false},
		{"fe80::1", nil, false},
		{"127.0.0.1", nil, false},
		{"127.0.0.1", mustPrefixes("127.0.0.0/8"), false},
		{"::1", nil, false},
		{"0.0.0.0", nil, false},
		{"::", nil, false},
		{"::ffff:127.0.0.1", nil, false},
		{"::ffff:169.254.169.254", nil, false},
		{"::ffff:10.96.0.1", nil, false},
		{"64:ff9b::7f00:1", nil, false},
		{"2002:7f00:1::1", nil, false},
		{"224.0.0.1", nil, false},
		{"10.96.0.1", nil, false},
		{"10.244.3.4", nil, false},
		{"10.96.5.9", allow, true},
		{"10.96.6.9", allow, false},
		{"192.168.77.10", nil, false},
		{"192.168.77.10", mustPrefixes("192.168.77.0/24"), false},
		{"192.168.77.1", mustPrefixes("0.0.0.0/0"), false},
		{"192.168.77.29", nil, false},
		{"192.168.77.29", allow, true},
		{"::ffff:192.168.77.29", allow, true},
		{"172.20.0.5", nil, false},
		{"100.64.1.1", nil, false},
		{"fd12::1", nil, false},
		{"fd12::1", mustPrefixes("fd00::/8"), true},
	}
	for _, c := range cases {
		err := testGuard.CheckIP(netip.MustParseAddr(c.ip), c.allow)
		if (err == nil) != c.ok {
			t.Errorf("%s allow=%v: err=%v, want ok=%v", c.ip, c.allow, err, c.ok)
		}
	}
}

func TestSplitHostPortRefusesLookalikes(t *testing.T) {
	for _, bad := range []string{
		"2130706433:80", "0x7f000001:80", "0177.0.0.1:80", "127.1:80", "0x7f.1:80", "127.0.0.01:80",
		"[::ffff:7f00:1]:80", "[::ffff:127.0.0.1]:80", "[fe80::1%25eth0]:80", "[::1%eth0]:80",
		"a.example", "a.example:0", "a.example:99999", ":80", "a.example:http", "10.0.0.1.:80",
	} {
		if h, _, err := splitHostPort(bad); err == nil {
			t.Errorf("%q accepted as %q", bad, h)
		}
	}
	for _, good := range []string{"a.example:443", "A.Example.:443", "1.2.3.4:80", "[2606:4700::1111]:443", "[::1]:80"} {
		if _, _, err := splitHostPort(good); err != nil {
			t.Errorf("%q: %v", good, err)
		}
	}
}

// dialSpy records the address the proxy dialed and refuses to use the network.
type dialSpy struct {
	addrs []string
	conn  net.Conn
}

func (s *dialSpy) dial(_ context.Context, _, addr string) (net.Conn, error) {
	s.addrs = append(s.addrs, addr)
	if s.conn == nil {
		return nil, fmt.Errorf("no network in tests")
	}
	return s.conn, nil
}

func TestDialCheckedDNS(t *testing.T) {
	res := fakeResolver{
		"private.example": {"10.96.0.7"},
		"meta.example":    {"169.254.169.254"},
		"mixed.example":   {"8.8.8.8", "127.0.0.1"},
		"lan.example":     {"192.168.77.29"},
		"public.example":  {"8.8.4.4"},
		"v6map.example":   {"::ffff:10.96.0.7"},
	}
	cases := []struct {
		dest  string
		allow []netip.Prefix
		ok    bool
		dial  string
	}{
		{"private.example:443", nil, false, ""},
		{"meta.example:80", mustPrefixes("169.254.0.0/16"), false, ""},
		{"mixed.example:443", nil, false, ""},
		{"v6map.example:443", nil, false, ""},
		{"nosuch.example:443", nil, false, ""},
		{"lan.example:9100", nil, false, ""},
		{"lan.example:9100", mustPrefixes("192.168.77.0/24"), true, "192.168.77.29:9100"},
		{"public.example:443", nil, true, "8.8.4.4:443"},
		{"8.8.8.8:443", nil, true, "8.8.8.8:443"},
		{"127.0.0.1:80", nil, false, ""},
		{"[::1]:80", nil, false, ""},
		{"169.254.169.254:80", nil, false, ""},
		{"[fd00:ec2::254]:80", nil, false, ""},
		{"2130706433:80", nil, false, ""},
		{"0177.0.0.1:80", nil, false, ""},
	}
	for _, c := range cases {
		spy := &dialSpy{conn: dummyConn{}}
		d := &Dialer{Guard: testGuard, Resolver: res, Dial: spy.dial}
		conn, err := d.DialChecked(context.Background(), c.dest, c.allow)
		if (err == nil) != c.ok {
			t.Errorf("%s: err=%v want ok=%v", c.dest, err, c.ok)
			continue
		}
		if c.ok {
			conn.Close()
			if len(spy.addrs) != 1 || spy.addrs[0] != c.dial {
				t.Errorf("%s: dialed %v, want the checked IP %s", c.dest, spy.addrs, c.dial)
			}
		} else if len(spy.addrs) != 0 {
			t.Errorf("%s: refused but dialed %v", c.dest, spy.addrs)
		}
	}
}

type dummyConn struct{ net.Conn }

func (dummyConn) Close() error { return nil }

// rebindResolver answers a public IP first and a private one afterwards.
type rebindResolver struct{ n atomic.Int32 }

func (r *rebindResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	if r.n.Add(1) == 1 {
		return []netip.Addr{netip.MustParseAddr("8.8.8.8")}, nil
	}
	return []netip.Addr{netip.MustParseAddr("10.96.0.1")}, nil
}

func TestNoRebinding(t *testing.T) {
	r := &rebindResolver{}
	spy := &dialSpy{conn: dummyConn{}}
	d := &Dialer{Guard: testGuard, Resolver: r, Dial: spy.dial}
	if _, err := d.DialChecked(context.Background(), "rebind.example:443", nil); err != nil {
		t.Fatal(err)
	}
	if r.n.Load() != 1 || len(spy.addrs) != 1 || spy.addrs[0] != "8.8.8.8:443" {
		t.Fatalf("lookups=%d dialed=%v: the dial must use the checked IP with no second lookup", r.n.Load(), spy.addrs)
	}
}

// ---- end to end through the handler ----

// upstream is a local server standing in for a provider. The guard blocks
// loopback, so the test dials it through Dial after the check against a
// public stand-in address.
type harness struct {
	proxy *httptest.Server
	up    *httptest.Server
	spy   *dialSpy
}

func newHarness(t *testing.T, res fakeResolver) *harness {
	t.Helper()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "http://169.254.169.254/latest", http.StatusFound)
			return
		}
		if r.Header.Get("Proxy-Authorization") != "" {
			http.Error(w, "leaked the proxy credential", 500)
			return
		}
		io.WriteString(w, "provider says hi")
	}))
	t.Cleanup(up.Close)
	upAddr := up.Listener.Addr().String()
	d := &Dialer{Guard: testGuard, Resolver: res}
	spy := &dialSpy{}
	d.Dial = func(ctx context.Context, n, addr string) (net.Conn, error) {
		spy.addrs = append(spy.addrs, addr)
		return (&net.Dialer{}).DialContext(ctx, n, upAddr)
	}
	p := &Proxy{Key: testKey, Dialer: d, Now: func() time.Time { return t0 }}
	ps := httptest.NewServer(p)
	t.Cleanup(ps.Close)
	return &harness{proxy: ps, up: up, spy: spy}
}

func (h *harness) token(t *testing.T, hosts []string, cidrs ...string) string {
	t.Helper()
	tok, err := Mint(testKey, Claims{Hosts: hosts, PrivateCIDRs: cidrs}, time.Hour, t0)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// connect sends CONNECT to the proxy and returns the status line.
func (h *harness) connect(t *testing.T, dest, auth string) (int, net.Conn, *bufio.Reader) {
	t.Helper()
	c, err := net.Dial("tcp", h.proxy.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	req := fmt.Sprintf("CONNECT %s HTTP/1.1\r\nHost: %s\r\n", dest, dest)
	if auth != "" {
		req += "Proxy-Authorization: " + auth + "\r\n"
	}
	io.WriteString(c, req+"\r\n")
	br := bufio.NewReader(c)
	resp, err := http.ReadResponse(br, &http.Request{Method: "CONNECT"})
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, c, br
}

func TestConnectAllowedAndRefused(t *testing.T) {
	res := fakeResolver{
		"provider.example": {"8.8.8.8"},
		"cluster.example":  {"10.96.0.1"},
		"meta.example":     {"169.254.169.254"},
		"lan.example":      {"192.168.77.29"},
	}
	h := newHarness(t, res)
	list := []string{"provider.example:443", "cluster.example:443", "meta.example:443", "lan.example:9100", "127.0.0.1:443", "[::1]:443", "169.254.169.254:80"}
	bearer := "Bearer " + h.token(t, list)
	lan := "Bearer " + h.token(t, list, "192.168.77.0/24")

	status, c, br := h.connect(t, "provider.example:443", bearer)
	if status != 200 {
		t.Fatalf("allowed CONNECT: %d", status)
	}
	io.WriteString(c, "GET / HTTP/1.0\r\nHost: provider.example\r\n\r\n")
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(resp.Body); string(b) != "provider says hi" {
		t.Fatalf("tunnel body %q", b)
	}
	if len(h.spy.addrs) != 1 || h.spy.addrs[0] != "8.8.8.8:443" {
		t.Fatalf("dialed %v", h.spy.addrs)
	}

	basic := "Basic " + base64.StdEncoding.EncodeToString([]byte("huddle:"+h.token(t, list)))
	if s, _, _ := h.connect(t, "provider.example:443", basic); s != 200 {
		t.Errorf("basic auth: %d", s)
	}

	before := len(h.spy.addrs)
	for _, tc := range []struct {
		name, dest, auth string
		want             int
	}{
		{"no auth", "provider.example:443", "", 407},
		{"garbage auth", "provider.example:443", "Bearer nope", 407},
		{"unlisted port", "provider.example:8443", bearer, 403},
		{"unlisted host", "other.example:443", bearer, 403},
		{"cluster range", "cluster.example:443", bearer, 403},
		{"metadata via dns", "meta.example:443", bearer, 403},
		{"metadata literal", "169.254.169.254:80", bearer, 403},
		{"loopback literal", "127.0.0.1:443", bearer, 403},
		{"v6 loopback", "[::1]:443", bearer, 403},
		{"decimal literal", "2130706433:443", bearer, 400},
		{"private not allowlisted", "lan.example:9100", bearer, 403},
	} {
		if s, _, _ := h.connect(t, tc.dest, tc.auth); s != tc.want {
			t.Errorf("%s: %d, want %d", tc.name, s, tc.want)
		}
	}
	if len(h.spy.addrs) != before {
		t.Errorf("refused requests dialed %v", h.spy.addrs[before:])
	}
	if s, _, _ := h.connect(t, "lan.example:9100", lan); s != 200 {
		t.Errorf("allowlisted private range: %d", s)
	}
	if got := h.spy.addrs[len(h.spy.addrs)-1]; got != "192.168.77.29:9100" {
		t.Errorf("dialed %s", got)
	}
}

func TestConnectExpiredToken(t *testing.T) {
	h := newHarness(t, fakeResolver{"provider.example": {"8.8.8.8"}})
	old, _ := Mint(testKey, Claims{Hosts: []string{"provider.example:443"}}, time.Minute, t0.Add(-time.Hour))
	if s, _, _ := h.connect(t, "provider.example:443", "Bearer "+old); s != 407 {
		t.Fatalf("expired: %d", s)
	}
}

func TestPlainHTTPAndNoRedirects(t *testing.T) {
	h := newHarness(t, fakeResolver{"provider.example": {"8.8.8.8"}})
	tok := h.token(t, []string{"provider.example:80"})
	get := func(target, auth string) (*http.Response, string) {
		req, _ := http.NewRequest("GET", target, nil)
		if auth != "" {
			req.Header.Set("Proxy-Authorization", auth)
		}
		cl := &http.Client{
			Transport:     &http.Transport{Proxy: func(*http.Request) (*url.URL, error) { return url.Parse(h.proxy.URL) }},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
		resp, err := cl.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, string(b)
	}
	if resp, body := get("http://provider.example/x", "Bearer "+tok); resp.StatusCode != 200 || body != "provider says hi" {
		t.Fatalf("%d %q", resp.StatusCode, body)
	}
	resp, _ := get("http://provider.example/redirect", "Bearer "+tok)
	if resp.StatusCode != 302 || !strings.HasPrefix(resp.Header.Get("Location"), "http://169.254") {
		t.Fatalf("the redirect must be returned, not followed: %d %v", resp.StatusCode, resp.Header)
	}
	if n := len(h.spy.addrs); n != 2 {
		t.Fatalf("dialed %d times, want 2 (no redirect followed): %v", n, h.spy.addrs)
	}
	if resp, _ := get("http://provider.example/x", ""); resp.StatusCode != 407 {
		t.Fatalf("no auth: %d", resp.StatusCode)
	}
	if resp, _ := get("http://other.example/x", "Bearer "+tok); resp.StatusCode != 403 {
		t.Fatalf("unlisted: %d", resp.StatusCode)
	}
	if resp, _ := get("http://provider.example:8080/x", "Bearer "+tok); resp.StatusCode != 403 {
		t.Fatalf("unlisted port: %d", resp.StatusCode)
	}
	if resp, _ := get("http://127.0.0.1/x", "Bearer "+tok); resp.StatusCode != 403 {
		t.Fatalf("loopback: %d", resp.StatusCode)
	}
}

func TestHealthz(t *testing.T) {
	h := newHarness(t, nil)
	resp, err := http.Get(h.proxy.URL + "/healthz")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("%v %v", resp, err)
	}
}
