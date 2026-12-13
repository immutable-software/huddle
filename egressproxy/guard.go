package egressproxy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

// hardBlocked are never reachable, whatever a token says: unspecified,
// loopback, link-local (169.254.169.254 and fe80::/10), the IPv6 metadata
// address fd00:ec2::254, multicast and reserved space.
// It also covers documentation, benchmarking and protocol-assignment space
// (192.0.0.0/24, 192.0.2.0/24, 198.18.0.0/15, 198.51.100.0/24, 203.0.113.0/24),
// Teredo (2001::/32), IPv4-compatible ::/96 (which includes :: and ::1), the
// local-use NAT64 prefix 64:ff9b:1::/48 and the discard prefix 100::/64.
var hardBlocked = mustPrefixes("0.0.0.0/8", "127.0.0.0/8", "169.254.0.0/16", "224.0.0.0/4", "240.0.0.0/4",
	"192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24",
	"::/96", "::/128", "::1/128", "fe80::/10", "ff00::/8", "fd00:ec2::/32",
	"2001::/32", "64:ff9b:1::/48", "100::/64")

// privateRanges need a token's PrivateCIDRs: RFC 1918, CGNAT, IPv6 ULA.
var privateRanges = mustPrefixes("10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10", "fc00::/7")

// nat64 is the well-known prefix; the embedded IPv4 is checked instead.
var nat64 = netip.MustParsePrefix("64:ff9b::/96")

// sixToFour carries an IPv4 address in bits 16-47.
var sixToFour = netip.MustParsePrefix("2002::/16")

func mustPrefixes(s ...string) []netip.Prefix {
	var out []netip.Prefix
	for _, p := range s {
		out = append(out, netip.MustParsePrefix(p))
	}
	return out
}

// ParseCIDRs parses a comma-separated CIDR list; a bare address is a host route.
func ParseCIDRs(csv string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, f := range strings.Split(csv, ",") {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if p, err := netip.ParsePrefix(f); err == nil {
			out = append(out, p.Masked())
			continue
		}
		a, err := netip.ParseAddr(f)
		if err != nil {
			return nil, fmt.Errorf("%q is not a CIDR or an address", f)
		}
		out = append(out, netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen()))
	}
	return out, nil
}

func inAny(ps []netip.Prefix, a netip.Addr) bool {
	for _, p := range ps {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// Guard decides which addresses the proxy may dial.
type Guard struct {
	// Never are ranges no token can open: the nodes and the control host.
	Never []netip.Prefix
	// Deny are ranges a token's PrivateCIDRs can open: the cluster's Service
	// and pod ranges.
	Deny []netip.Prefix
}

// embedded returns the IPv4 address a transition form carries, if any.
func embedded(a netip.Addr) (netip.Addr, bool) {
	b := a.As16()
	switch {
	case nat64.Contains(a):
		return netip.AddrFrom4([4]byte{b[12], b[13], b[14], b[15]}), true
	case sixToFour.Contains(a):
		return netip.AddrFrom4([4]byte{b[2], b[3], b[4], b[5]}), true
	}
	return netip.Addr{}, false
}

// CheckIP returns nil when the proxy may dial ip given the token's private
// allowlist, and the reason otherwise.
func (g Guard) CheckIP(ip netip.Addr, allow []netip.Prefix) error {
	ip = ip.Unmap().WithZone("")
	if ip.Is6() {
		if v4, ok := embedded(ip); ok {
			if err := g.CheckIP(v4, allow); err != nil {
				return err
			}
		}
	}
	if inAny(hardBlocked, ip) || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return fmt.Errorf("%s is a loopback, link-local, metadata or reserved address", ip)
	}
	if inAny(g.Never, ip) {
		return fmt.Errorf("%s is a node or the control host", ip)
	}
	if inAny(g.Deny, ip) || inAny(privateRanges, ip) || ip.IsPrivate() {
		if !inAny(allow, ip) {
			return fmt.Errorf("%s is a private or cluster address outside the allowlist", ip)
		}
	}
	return nil
}

// splitHostPort splits a host:port (IPv6 in brackets), requiring a port of
// 1-65535 and a host that is a DNS name or a canonical IP literal. A numeric
// look-alike (2130706433, 0177.0.0.1, 0x7f.1) is refused: resolvers and
// libc disagree about those, so the proxy accepts only the canonical form.
func splitHostPort(s string) (string, uint16, error) {
	host, ps, err := net.SplitHostPort(s)
	if err != nil {
		return "", 0, err
	}
	port, err := strconv.ParseUint(ps, 10, 16)
	if err != nil || port == 0 {
		return "", 0, errors.New("bad port")
	}
	if host == "" {
		return "", 0, errors.New("empty host")
	}
	if strings.Contains(host, "%") {
		return "", 0, errors.New("zoned address")
	}
	if a, err := netip.ParseAddr(host); err == nil {
		if a.Is4In6() || a.String() != host {
			return "", 0, errors.New("non-canonical IP literal")
		}
		return host, uint16(port), nil
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "" || looksNumeric(host) {
		return "", 0, errors.New("non-canonical IP literal")
	}
	return host, uint16(port), nil
}

// looksNumeric reports a host made only of digits, dots and hex marks, or
// whose last label is numeric: the shapes inet_aton accepts.
func looksNumeric(h string) bool {
	last := h[strings.LastIndexByte(h, '.')+1:]
	if last == "" {
		return false
	}
	lo := strings.ToLower(last)
	if strings.HasPrefix(lo, "0x") {
		return true
	}
	for _, r := range last {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// Resolver is the part of net.Resolver the proxy uses.
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// Dialer resolves names itself, checks every address it got and dials the
// checked IP, never the name, so a second lookup cannot rebind the target.
type Dialer struct {
	Guard    Guard
	Resolver Resolver
	Timeout  time.Duration
	// Dial dials a checked ip:port; nil uses net.Dialer.
	Dial func(ctx context.Context, network, addr string) (net.Conn, error)
}

// DialChecked dials hostport, a destination already matched against the
// token. It refuses when any resolved address is not allowed.
func (d *Dialer) DialChecked(ctx context.Context, hostport string, allow []netip.Prefix) (net.Conn, error) {
	host, port, err := splitHostPort(hostport)
	if err != nil {
		return nil, err
	}
	var ips []netip.Addr
	if a, err := netip.ParseAddr(host); err == nil {
		ips = []netip.Addr{a}
	} else {
		res := d.Resolver
		if res == nil {
			res = net.DefaultResolver
		}
		// The trailing dot makes the name fully qualified, so the resolver does
		// not try the cluster's search domains first (a name with fewer dots
		// than ndots would otherwise resolve inside the cluster).
		ips, err = res.LookupNetIP(ctx, "ip", host+".")
		if err != nil {
			return nil, fmt.Errorf("resolve %s: %w", host, err)
		}
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("resolve %s: no addresses", host)
	}
	for _, ip := range ips {
		if err := d.Guard.CheckIP(ip, allow); err != nil {
			return nil, fmt.Errorf("%s: %w", host, err)
		}
	}
	timeout := d.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	dial := d.Dial
	if dial == nil {
		dial = (&net.Dialer{Timeout: timeout}).DialContext
	}
	var last error
	for _, ip := range ips {
		c, err := dial(ctx, "tcp", netip.AddrPortFrom(ip.Unmap(), port).String())
		if err == nil {
			return c, nil
		}
		last = err
	}
	return nil, last
}
