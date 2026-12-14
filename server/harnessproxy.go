package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/egressproxy"
)

// Harness provider traffic through the egress proxy (IMM-3319, part of
// IMM-2985). With the proxy configured (HUDDLE_EGRESS_PROXY_URL, as for the
// API's own provider requests) a launch no longer pins its provider's address
// in the harness NetworkPolicy. The API mints one token for the launch, naming
// the provider's host:port (a subscription launch: the Anthropic hosts) and
// the private allowlist of the provider's tier, and passes the proxy's URL,
// the token and the destinations to the harness in its env. The harness's
// forwarder (harnesses/claude/src/egressProxy.ts) carries those destinations,
// and only those, through the proxy; the NetworkPolicy allows egress to the
// proxy Service for it.

// The env a proxied launch carries. HUDDLE_ is a reserved prefix, so a
// project's secret cannot set them.
const (
	EgressProxyURLEnv   = "HUDDLE_EGRESS_PROXY_URL"
	EgressProxyTokenEnv = "HUDDLE_EGRESS_PROXY_TOKEN"
	EgressProxyDestsEnv = "HUDDLE_EGRESS_PROXY_DESTS"
)

// harnessProxyTokenTTL is how long a launch's token is good for. The proxy
// checks a token when a tunnel is opened, and a harness opens tunnels for as
// long as its pod lives. A session has no deadline (IMM-2638) and the harness
// reads its proxy settings once, at start, so a token cannot be swapped in
// mid-run: this is long enough for any pod we run, and a longer-lived one
// fails closed (the proxy answers 407) until the session is next launched,
// which mints a new token. The token names only the provider's destinations,
// so it is worth no more than the provider credential beside it.
const harnessProxyTokenTTL = 7 * 24 * time.Hour

// LaunchProxy is what one launch is given to reach its provider through the
// proxy.
type LaunchProxy struct {
	// URL is the proxy's address, Token the Proxy-Authorization bearer token
	// and Dests the host:port list the token names.
	URL, Token string
	Dests      []string
}

// Env is the launch's three variables.
func (l *LaunchProxy) Env() map[string]string {
	return map[string]string{
		EgressProxyURLEnv:   l.URL,
		EgressProxyTokenEnv: l.Token,
		EgressProxyDestsEnv: strings.Join(l.Dests, ","),
	}
}

// launch mints the token for dests and private, valid for harnessProxyTokenTTL.
func (px *ProviderProxy) launch(dests []string, private []netip.Prefix) (*LaunchProxy, error) {
	tok, err := egressproxy.Mint(px.key, egressproxy.Claims{Hosts: dests, PrivateCIDRs: prefixStrings(private)}, harnessProxyTokenTTL, px.now())
	if err != nil {
		return nil, err
	}
	return &LaunchProxy{URL: px.url.String(), Token: tok, Dests: dests}, nil
}

// LaunchProxyFor is the proxy settings a launch with provider row row carries,
// nil when the proxy is not configured. The provider's address is checked as
// the API's own requests are (checkProviderDestination), so a provider at a
// range the allowlist does not name refuses the launch rather than reaching
// the proxy.
func (p *ProviderAPI) LaunchProxyFor(ctx context.Context, row sqlc.Provider) (*LaunchProxy, error) {
	if p == nil || p.proxy == nil {
		return nil, nil
	}
	base := row.BaseUrl
	if base == "" {
		base = defaultBaseURLs[ProviderKind(row.Kind)]
	}
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" {
		return nil, fmt.Errorf("%w: base URL has no host", ErrLaunchEgress)
	}
	port, err := portOf(u)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrLaunchEgress, u.Hostname(), err)
	}
	install := isInstallProvider(row.OrganizationID)
	private := p.privateFor(install)()
	if p.allow != nil {
		private = p.allow.For(ctx, install)
	}
	if err := checkProviderDestination(ctx, p.proxy.resolver, u, private); err != nil {
		if errors.Is(err, errProviderAddress) {
			return nil, fmt.Errorf("%w: %s resolved to an address that is not allowed", ErrLaunchEgress, u.Hostname())
		}
		return nil, fmt.Errorf("%w: %s did not resolve", ErrLaunchEgress, u.Hostname())
	}
	return p.proxy.launch([]string{destOf(&url.URL{Scheme: u.Scheme, Host: net.JoinHostPort(u.Hostname(), strconv.Itoa(port))})}, private)
}

// LaunchProxyForHosts is the same for a launch reaching hosts on port 443 (a
// Claude subscription's fixed Anthropic hosts, IMM-2958). No private address
// is allowed.
func (p *ProviderAPI) LaunchProxyForHosts(_ context.Context, hosts []string) (*LaunchProxy, error) {
	if p == nil || p.proxy == nil {
		return nil, nil
	}
	dests := make([]string, 0, len(hosts))
	for _, h := range hosts {
		dests = append(dests, strings.ToLower(net.JoinHostPort(h, "443")))
	}
	return p.proxy.launch(dests, nil)
}

// EgressProxyOn reports whether launches go through the proxy.
func (p *ProviderAPI) EgressProxyOn() bool { return p != nil && p.proxy != nil }
