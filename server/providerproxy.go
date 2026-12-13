package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/andrewmyhre/huddle/egressproxy"
)

// The API's provider requests through the egress proxy (IMM-3318). When the
// proxy is configured every provider request the API makes (the models
// listing, a model's capabilities, a context window) leaves through it
// instead of being dialled from the API pod. Each request carries a
// Proxy-Authorization token minted for that destination and the private
// allowlist of the provider's tier; the proxy dials, checks the address it
// resolved and refuses what the token does not allow. The API keeps its own
// URL check on top (checkProviderDestination), as defence in depth.

// providerTokenTTL is how long a minted token is good for. A token is minted
// per request (per CONNECT for HTTPS, and a tunnel outlives its token: the
// proxy checks it only when the tunnel is opened).
const providerTokenTTL = time.Minute

// ProviderProxy is the egress proxy's address and the key tokens are signed
// with.
type ProviderProxy struct {
	url *url.URL
	key []byte
	now func() time.Time
	// resolver answers the API's own check of a destination name.
	resolver HostResolver
}

// NewProviderProxy returns the proxy at rawURL (http or https, a host, no user
// info), signing tokens with key (at least egressproxy.MinKeyLen bytes after
// trimming).
func NewProviderProxy(rawURL, key string) (*ProviderProxy, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return nil, errors.New("the egress proxy URL must be http or https with a host and no user info")
	}
	k, err := egressproxy.CheckKey(key)
	if err != nil {
		return nil, err
	}
	return &ProviderProxy{url: u, key: k, now: time.Now, resolver: netResolver()}, nil
}

// token mints the token for one request to dest (host:port).
func (px *ProviderProxy) token(dest string, private []netip.Prefix) (string, error) {
	return egressproxy.Mint(px.key, egressproxy.Claims{Hosts: []string{dest}, PrivateCIDRs: prefixStrings(private)}, providerTokenTTL, px.now())
}

// proxiedTransport is the provider client's transport when the proxy is on.
type proxiedTransport struct {
	px      *ProviderProxy
	private func() []netip.Prefix
	rt      *http.Transport
}

func newProxiedTransport(px *ProviderProxy, private func() []netip.Prefix) *proxiedTransport {
	t := &proxiedTransport{px: px, private: private}
	t.rt = &http.Transport{
		// The only address the API dials is the proxy's, so there is no
		// address hook here: the proxy checks the provider's.
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
		Proxy:                 func(*http.Request) (*url.URL, error) { return px.url, nil },
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          8,
		IdleConnTimeout:       30 * time.Second,
		// An HTTPS request opens a CONNECT tunnel: the token goes on it.
		GetProxyConnectHeader: func(_ context.Context, _ *url.URL, target string) (http.Header, error) {
			tok, err := px.token(strings.ToLower(target), private())
			if err != nil {
				return nil, err
			}
			return http.Header{"Proxy-Authorization": {"Bearer " + tok}}, nil
		},
	}
	return t
}

// RoundTrip checks the destination, then sends the request through the proxy.
func (t *proxiedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	private := t.private()
	if err := checkProviderDestination(req.Context(), t.px.resolver, req.URL, private); err != nil {
		return nil, err
	}
	if req.URL.Scheme == "http" {
		// Plain HTTP goes as an absolute-URI request; the token rides on it.
		tok, err := t.px.token(destOf(req.URL), private)
		if err != nil {
			return nil, err
		}
		req = req.Clone(req.Context())
		req.Header.Set("Proxy-Authorization", "Bearer "+tok)
	}
	return t.rt.RoundTrip(req)
}

// destOf is u's host:port, lower case, the port always given.
func destOf(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = map[string]string{"https": "443", "http": "80"}[u.Scheme]
	}
	return strings.ToLower(net.JoinHostPort(u.Hostname(), port))
}

// checkProviderDestination is the API's own URL check, kept as defence in
// depth when the proxy dials: every address the host is or resolves to must be
// public or inside private, with the rule the direct dialer applies at connect
// time. The proxy resolves again and checks again, so this is not what stops a
// rebinding name; it stops a provider URL at a private or cluster range early,
// with the allowlist in the database.
func checkProviderDestination(ctx context.Context, res HostResolver, u *url.URL, private []netip.Prefix) error {
	host := u.Hostname()
	if host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return errProviderAddress
	}
	if a, err := netip.ParseAddr(host); err == nil {
		if a.Zone() != "" || !addrAllowed(a, private) {
			return errProviderAddress
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	// Fully qualified, as the proxy looks it up, so a cluster search domain
	// is never tried first.
	addrs, err := res.LookupNetIP(ctx, "ip", strings.TrimSuffix(host, ".")+".")
	if err != nil {
		return fmt.Errorf("resolve the provider's host: %w", err)
	}
	if len(addrs) == 0 {
		return errProviderAddress
	}
	for _, a := range addrs {
		if !addrAllowed(a, private) {
			return errProviderAddress
		}
	}
	return nil
}
