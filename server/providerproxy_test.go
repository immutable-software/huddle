package server

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andrewmyhre/huddle/db"
	"github.com/andrewmyhre/huddle/egressproxy"
)

// IMM-3318: the API's provider requests through the egress proxy.

const testProxyKey = "0123456789abcdef0123456789abcdef-proxy-key"

// fakeProxy verifies each request's token with egressproxy.Verify, as the real
// proxy does, and records what it saw. CONNECT tunnels to upstream, a plain
// request is answered itself.
type fakeProxy struct {
	*httptest.Server
	mu     sync.Mutex
	seen   []fakeProxyHit
	tunnel string // the address a CONNECT is forwarded to
}

type fakeProxyHit struct {
	method string
	url    string
	claims egressproxy.Claims
	err    error
}

func newFakeProxy(t *testing.T, tunnel string) *fakeProxy {
	t.Helper()
	fp := &fakeProxy{tunnel: tunnel}
	fp.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok := strings.TrimPrefix(r.Header.Get("Proxy-Authorization"), "Bearer ")
		c, err := egressproxy.Verify([]byte(testProxyKey), tok, time.Now())
		dest := r.URL.String()
		if r.Method == http.MethodConnect {
			dest = r.Host
		}
		fp.mu.Lock()
		fp.seen = append(fp.seen, fakeProxyHit{method: r.Method, url: dest, claims: c, err: err})
		fp.mu.Unlock()
		if err != nil {
			http.Error(w, err.Error(), http.StatusProxyAuthRequired)
			return
		}
		if r.Method != http.MethodConnect {
			_, _ = io.WriteString(w, `{"data":[]}`)
			return
		}
		up, err := net.Dial("tcp", fp.tunnel)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		cl, buf, _ := w.(http.Hijacker).Hijack()
		_, _ = io.WriteString(cl, "HTTP/1.1 200 Connection Established\r\n\r\n")
		go func() { _, _ = io.Copy(up, buf); _ = up.Close() }()
		_, _ = io.Copy(cl, bufio.NewReader(up))
		_ = cl.Close()
	}))
	t.Cleanup(fp.Close)
	return fp
}

func (fp *fakeProxy) hits() []fakeProxyHit {
	fp.mu.Lock()
	defer fp.mu.Unlock()
	return append([]fakeProxyHit(nil), fp.seen...)
}

func testProviderProxy(t *testing.T, fp *fakeProxy) *ProviderProxy {
	t.Helper()
	px, err := NewProviderProxy(fp.URL, testProxyKey)
	if err != nil {
		t.Fatal(err)
	}
	return px
}

func privateFn(cidrs ...string) func() []netip.Prefix {
	var out []netip.Prefix
	for _, c := range cidrs {
		out = append(out, netip.MustParsePrefix(c))
	}
	return func() []netip.Prefix { return out }
}

func TestProviderClientUsesProxyWithTokenForHTTP(t *testing.T) {
	t.Parallel()
	fp := newFakeProxy(t, "")
	c := newProviderClientVia(privateFn("10.96.0.0/12", "192.168.77.11/32"), testProviderProxy(t, fp))
	// A private provider address the allowlist names: the request leaves for
	// the proxy, not for the address.
	resp, err := c.Get("http://192.168.77.11:9100/v1/models")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	hits := fp.hits()
	if len(hits) != 1 {
		t.Fatalf("proxy saw %d requests, want 1", len(hits))
	}
	h := hits[0]
	if h.err != nil {
		t.Fatalf("token refused by Verify: %v", h.err)
	}
	if h.url != "http://192.168.77.11:9100/v1/models" {
		t.Errorf("proxy request = %q, want the absolute provider URL", h.url)
	}
	if len(h.claims.Hosts) != 1 || h.claims.Hosts[0] != "192.168.77.11:9100" {
		t.Errorf("hosts = %v, want exactly the destination host:port", h.claims.Hosts)
	}
	if got := strings.Join(h.claims.PrivateCIDRs, ","); got != "10.96.0.0/12,192.168.77.11/32" {
		t.Errorf("private CIDRs = %q, want the allowlist", got)
	}
	if h.claims.Expires <= time.Now().Unix() {
		t.Error("token already expired")
	}
}

func TestProviderClientUsesProxyWithTokenForHTTPS(t *testing.T) {
	t.Parallel()
	up := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"data":[{"id":"m"}]}`)
	}))
	t.Cleanup(up.Close)
	fp := newFakeProxy(t, up.Listener.Addr().String())
	px := testProviderProxy(t, fp)
	pool := x509.NewCertPool()
	pool.AddCert(up.Certificate())
	c := newProviderClientVia(privateFn("127.0.0.0/8"), px)
	c.Transport.(*proxiedTransport).rt.TLSClientConfig = &tls.Config{RootCAs: pool}
	resp, err := c.Get(up.URL + "/v1/models")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !strings.Contains(string(body), `"m"`) {
		t.Errorf("body = %s, want the upstream's through the tunnel", body)
	}
	hits := fp.hits()
	if len(hits) != 1 || hits[0].method != http.MethodConnect || hits[0].err != nil {
		t.Fatalf("hits = %+v, want one CONNECT with a valid token", hits)
	}
	u, _ := url.Parse(up.URL)
	if len(hits[0].claims.Hosts) != 1 || hits[0].claims.Hosts[0] != u.Host {
		t.Errorf("hosts = %v, want %s", hits[0].claims.Hosts, u.Host)
	}
	if got := strings.Join(hits[0].claims.PrivateCIDRs, ","); got != "127.0.0.0/8" {
		t.Errorf("private CIDRs = %q", got)
	}
}

func TestProviderClientGoesDirectWithoutProxy(t *testing.T) {
	t.Parallel()
	fp := newFakeProxy(t, "")
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != "" {
			t.Error("a direct request carried a proxy token")
		}
		_, _ = io.WriteString(w, `ok`)
	}))
	t.Cleanup(up.Close)
	p, err := NewProviderAPI(nil, nil, nil).WithPrivateCIDRs("127.0.0.0/8")
	if err != nil {
		t.Fatal(err)
	}
	tr, ok := p.clientFor(mustUUID(t, db.InstallOrganizationID)).Transport.(*http.Transport)
	if !ok || tr.Proxy != nil {
		t.Fatalf("transport = %T, want a plain transport with no Proxy", p.clientFor(mustUUID(t, db.InstallOrganizationID)).Transport)
	}
	resp, err := p.clientFor(mustUUID(t, db.InstallOrganizationID)).Get(up.URL)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if n := len(fp.hits()); n != 0 {
		t.Errorf("proxy saw %d requests, want none while it is off", n)
	}
	// The direct dialer still refuses a private address that is not listed.
	if _, err := newProviderClient(nil).Get(up.URL); !errors.Is(err, errProviderAddress) {
		t.Errorf("unlisted loopback dial = %v, want errProviderAddress", err)
	}
}

func TestProviderAPIWithEgressProxyRoutesBothTiers(t *testing.T) {
	t.Parallel()
	fp := newFakeProxy(t, "")
	p := NewProviderAPI(nil, nil, nil).
		WithAllowlist(NewProviderAllowlist(&memAllowlistStore{row: true, install: []string{"192.168.77.11/32"}, org: []string{"192.168.77.11/32"}}, nil)).
		WithEgressProxy(testProviderProxy(t, fp))
	for name, org := range map[string]string{"install": db.InstallOrganizationID, "organization": "11111111-1111-4111-8111-111111111111"} {
		resp, err := p.clientFor(mustUUID(t, org)).Get("http://192.168.77.11:9100/v1/models")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		_ = resp.Body.Close()
	}
	if n := len(fp.hits()); n != 2 {
		t.Errorf("proxy saw %d requests, want both tiers' through it", n)
	}
	// And the proxy comes off again: back to a direct transport.
	if _, ok := p.WithEgressProxy(nil).clientFor(mustUUID(t, db.InstallOrganizationID)).Transport.(*http.Transport); !ok {
		t.Error("WithEgressProxy(nil) did not restore the direct transport")
	}
}

// The API keeps its URL check when the proxy dials: a provider URL at a
// cluster, loopback, link-local or metadata address, or a name that resolves
// to one, is refused before anything reaches the proxy, using the database
// allowlist.
func TestProviderURLAtClusterRangeRefusedByAPICheck(t *testing.T) {
	t.Parallel()
	fp := newFakeProxy(t, "")
	px := testProviderProxy(t, fp)
	px.resolver = &stubResolver{answers: map[string][]string{"db.internal.example.": {"10.96.0.10"}, "mixed.example.": {"93.184.216.34", "10.0.0.5"}}}
	c := newProviderClientVia(privateFn("192.168.77.11/32"), px)
	for _, u := range []string{
		"http://10.96.0.1/v1/models",         // the Kubernetes Service range
		"https://10.244.1.7:8443/v1/models",  // a pod
		"http://127.0.0.1:9100/v1/models",    // loopback
		"http://169.254.169.254/latest/meta", // metadata
		"http://[fd00:ec2::254]/",            // IPv6 metadata
		"http://192.168.77.12:9100/",         // next to the listed /32
		"http://db.internal.example/",        // a name at a cluster address
		"http://mixed.example/",              // one bad answer refuses all
	} {
		_, err := c.Get(u)
		if !errors.Is(err, errProviderAddress) {
			t.Errorf("%s: err = %v, want errProviderAddress", u, err)
		}
	}
	if n := len(fp.hits()); n != 0 {
		t.Errorf("proxy saw %d refused requests, want none", n)
	}
	// The listed /32 goes through.
	resp, err := c.Get("http://192.168.77.11:9100/v1/models")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if n := len(fp.hits()); n != 1 {
		t.Errorf("proxy saw %d requests, want 1 for the listed address", n)
	}
}

func TestNewProviderProxyValidates(t *testing.T) {
	t.Parallel()
	for _, u := range []string{"", "ftp://x:3128", "http://", "http://u:p@x:3128", "x:3128"} {
		if _, err := NewProviderProxy(u, testProxyKey); err == nil {
			t.Errorf("%q accepted", u)
		}
	}
	if _, err := NewProviderProxy("http://huddle-egress-proxy.ns.svc.cluster.local:3128", "short"); err == nil {
		t.Error("a short key was accepted")
	}
	if _, err := NewProviderProxy("http://huddle-egress-proxy:3128", testProxyKey+"\n"); err != nil {
		t.Errorf("a key with a trailing newline refused: %v", err)
	}
}
