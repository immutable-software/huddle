package server

import (
	"context"
	"net/netip"
	"strings"
	"testing"

	"github.com/andrewmyhre/huddle/egress"
)

// The url policy (IMM-2673, mcpurl.go): one case per class of address the
// API must never be pointed at, and the controls that show the policy
// admits a public url.

func mcpTestPolicy() mcpURLPolicy { return mcpURLPolicy{resolve: mcpResolve} }

// TestMCPURLPolicy refuses every class and admits the public controls.
func TestMCPURLPolicy(t *testing.T) {
	t.Parallel()
	p := mcpTestPolicy()
	for _, c := range []struct{ class, url string }{
		// An IPv6 literal with a zone.
		{"IPv6 with a zone", "https://[fe80::1%25eth0]/mcp"},
		// An address in a spelling the resolver may accept and netip does not.
		{"decimal address", "https://2130706433/mcp"},
		{"hex address", "https://0x7f000001/mcp"},
		{"octal-ish address", "https://0177.0.0.1/mcp"},
		// Shape.
		{"ftp", "ftp://api.example.com/mcp"},
		{"no scheme", "api.example.com/mcp"},
		{"userinfo", "https://user:pw@api.example.com/mcp"},
		{"user only", "https://user@api.example.com/mcp"},
		{"userinfo disguising the host", "https://api.example.com@127.0.0.1/mcp"},
		{"query", "https://api.example.com/mcp?key=abc"},
		{"empty query", "https://api.example.com/mcp?"},
		{"fragment", "https://api.example.com/mcp#x"},
		{"no host", "https:///mcp"},
		{"bad port", "https://api.example.com:99999/mcp"},
		{"port zero", "https://api.example.com:0/mcp"},
		{"space", "https://api.example.com/m cp"},
		{"newline", "https://api.example.com/mcp\n"},
		{"empty", ""},
		{"too long", "https://api.example.com/" + strings.Repeat("a", maxMCPURL)},
		{"does not resolve", "https://nowhere.example.net/mcp"},
		{"resolves to nothing", "https://empty.example.com/mcp"},
		{"opaque url", "https:example.com/mcp"},
	} {
		err := p.Validate(context.Background(), c.url)
		if err == nil {
			t.Errorf("%s: %q was admitted", c.class, c.url)
			continue
		}
		if _, ok := err.(errMCPURL); !ok {
			t.Errorf("%s: error %v is not an errMCPURL (it would be a 500)", c.class, err)
		}
		// The refusal says the class, never the address behind a name.
		if strings.Contains(err.Error(), "10.0.0.5") || strings.Contains(err.Error(), "192.168.77.10") {
			t.Errorf("%s: the refusal quotes an address: %v", c.class, err)
		}
	}
	// Controls: the policy admits a public url, or the refusals above prove nothing.
	for _, u := range []string{
		"https://api.example.com/mcp",
		"https://api.example.com",
		"https://api.example.com:8443/v1/mcp",
		"https://mcp.example.org/sse",
		"https://93.184.216.34/mcp",
		"https://[2606:2800:220:1:248:1893:25c8:1946]/mcp",
		"https://API.EXAMPLE.COM./mcp",
	} {
		if err := p.Validate(context.Background(), u); err != nil {
			t.Errorf("public url %q refused: %v", u, err)
		}
	}
	// http is admitted (IMM-3625).
	if err := (mcpURLPolicy{resolve: mcpResolve}).Validate(context.Background(), "http://api.example.com/mcp"); err != nil {
		t.Errorf("http = %v", err)
	}
	for _, u := range []string{"http://user:pw@api.example.com/mcp", "http://api.example.com/mcp?k=v", "ftp://api.example.com/mcp"} {
		if err := (mcpURLPolicy{resolve: mcpResolve}).Validate(context.Background(), u); err == nil {
			t.Errorf("%q admitted", u)
		}
	}
}

// TestMCPURLRefusalNames: a few refusals say why, by message, so a user can
// act on them.
func TestMCPURLRefusalNames(t *testing.T) {
	t.Parallel()
	p := mcpTestPolicy()
	for url, want := range map[string]string{
		"https:///mcp":                    "no host",
		"ftp://api.example.com/mcp":       "http or https",
		"https://u:p@api.example.com/mcp": "user name or password",
		"https://api.example.com/mcp?k=v": "query",
		"https://[fe80::1%25eth0]/mcp":    "interface zone",
		"https://nowhere.example.net/mcp": "could not be resolved",
	} {
		if err := p.Validate(context.Background(), url); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s = %v, want a refusal mentioning %q", url, err, want)
		}
	}
	if err := CheckMCPServerAddr(netip.Addr{}); err == nil {
		t.Error("the zero address was admitted")
	}
}

// TestMCPURLAcceptsNonPublic (IMM-3625): the owner allows private, loopback
// and cluster hosts on every tier; the shape rules still apply.
func TestMCPURLAcceptsNonPublic(t *testing.T) {
	t.Parallel()
	for name, p := range map[string]mcpURLPolicy{"project": mcpTestPolicy(), "personal": {resolve: mcpResolve, personal: true}} {
		for _, u := range []string{
			"https://10.1.2.3/mcp", "http://192.168.77.10:8080/mcp", "http://127.0.0.1:3000/mcp",
			"https://[::1]/mcp", "https://169.254.169.254/mcp", "https://[fd12:3456::1]/mcp",
			"http://litellm.llm.svc.cluster.local:4000/mcp", "https://localhost/mcp", "https://rebind.example.com/mcp",
		} {
			if err := p.Validate(context.Background(), u); err != nil {
				t.Errorf("%s: %q refused: %v", name, u, err)
			}
		}
		for _, u := range []string{"http://10.0.0.5/mcp?k=v", "http://u:p@10.0.0.5/mcp", "http://10.0.0.5/mcp#x"} {
			if err := p.Validate(context.Background(), u); err == nil {
				t.Errorf("%s: %q admitted", name, u)
			}
		}
	}
	for _, a := range []string{"127.0.0.1", "10.0.0.1", "169.254.169.254", "::1", "fd00::1"} {
		if err := CheckMCPServerAddr(netip.MustParseAddr(a)); err != nil {
			t.Errorf("%s refused: %v", a, err)
		}
	}
	if err := CheckMCPServerAddr(netip.MustParseAddr("fe80::1%eth0")); err == nil {
		t.Error("a zoned address was admitted")
	}
}

// TestMCPURLPolicyCoversTheEgressExceptList: every block the internet egress
// rule leaves out is refused here too, at its first and last address, so the
// two lists cannot drift apart silently.
func TestMCPURLPolicyCoversTheEgressExceptList(t *testing.T) {
	t.Parallel()
	blocks := egress.InternetExceptV4()
	if len(blocks) < 10 {
		t.Fatalf("the egress except list has %d entries; the control is broken", len(blocks))
	}
	for _, c := range blocks {
		pfx := netip.MustParsePrefix(c)
		first := pfx.Masked().Addr()
		last := first
		for i := 0; i < 32-pfx.Bits(); i++ {
			// walk to the top of the block bit by bit
			b := last.As4()
			bit := i
			b[3-bit/8] |= 1 << (bit % 8)
			last = netip.AddrFrom4(b)
		}
		for _, a := range []netip.Addr{first, last} {
			if err := CheckMCPAddr(a); err == nil {
				t.Errorf("%s of %s is admitted", a, c)
			}
		}
		// And one past each end is not caught by accident of a wide rule,
		// unless it is itself in another listed block.
	}
	// Controls on the neighbours: the addresses just outside the private
	// blocks are public.
	for _, ok := range []string{"9.255.255.255", "11.0.0.0", "172.15.255.255", "172.32.0.0", "192.167.255.255", "192.169.0.0", "100.63.255.255", "100.128.0.0", "126.255.255.255", "128.0.0.0"} {
		if err := CheckMCPAddr(netip.MustParseAddr(ok)); err != nil {
			t.Errorf("%s is public and was refused: %v", ok, err)
		}
	}
}

// TestAbsoluteMCPHost: the name handed to the resolver ends in one dot, so
// search domains never apply; LookupMCPHost and the policy both use it.
func TestAbsoluteMCPHost(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{"redis": "redis.", "api.example.com": "api.example.com.", "api.example.com.": "api.example.com."} {
		if got := absoluteMCPHost(in); got != want {
			t.Errorf("absoluteMCPHost(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestMCPURLPersonalPolicy (IMM-2746): a personal server has no header secret,
// so the advice for a credential in the url must not send the user to one, and
// a personal user cannot tell an unresolvable host from a non-public one.
func TestMCPURLPersonalPolicy(t *testing.T) {
	t.Parallel()
	shared, personal := mcpTestPolicy(), mcpURLPolicy{resolve: mcpResolve, personal: true}
	for _, u := range []string{"https://u:p@api.example.com/mcp", "https://api.example.com/mcp?key=abc", "https://api.example.com/mcp#x"} {
		if err := shared.Validate(context.Background(), u); err == nil || !strings.Contains(err.Error(), "header secret") {
			t.Errorf("project policy, %s = %v, want advice naming a header secret", u, err)
		}
		err := personal.Validate(context.Background(), u)
		if err == nil || strings.Contains(err.Error(), "header") || !strings.Contains(err.Error(), "personal server cannot") {
			t.Errorf("personal policy, %s = %v, want advice with no header secret", u, err)
		}
	}
	// Every address refusal reads the same at the personal tier.
	var want string
	for _, u := range []string{
		"https://nowhere.example.net/mcp", // does not resolve
		"https://empty.example.com/mcp",   // resolves to nothing
		"https://[fe80::1%25eth0]/mcp",    // a zoned literal
	} {
		err := personal.Validate(context.Background(), u)
		if err == nil {
			t.Fatalf("personal policy admitted %s", u)
		}
		if want == "" {
			want = err.Error()
		}
		if err.Error() != want || want != "the address is not reachable" {
			t.Errorf("personal policy, %s = %q, want the one generic message", u, err)
		}
	}
	// The project tier keeps telling them apart, which is the control.
	a, b := shared.Validate(context.Background(), "https://nowhere.example.net/mcp"), shared.Validate(context.Background(), "https://[fe80::1%25eth0]/mcp")
	if a == nil || b == nil || a.Error() == b.Error() {
		t.Errorf("project policy answers %v and %v, want two different answers", a, b)
	}
	// A success is still a success.
	if err := personal.Validate(context.Background(), "https://api.example.com/mcp"); err != nil {
		t.Errorf("personal policy refused a public url: %v", err)
	}
}
