package server

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/andrewmyhre/huddle/db"
	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/egressproxy"
)

// IMM-3319: a launch's provider traffic through the egress proxy.

const testOrgID = "11111111-1111-4111-8111-111111111111"

func launchProxyAPI(t *testing.T, res HostResolver) *ProviderAPI {
	t.Helper()
	px, err := NewProviderProxy("http://huddle-egress-proxy.ns.svc.cluster.local:3128", testProxyKey)
	if err != nil {
		t.Fatal(err)
	}
	px.resolver = res
	return NewProviderAPI(nil, nil, nil).
		WithAllowlist(NewProviderAllowlist(&memAllowlistStore{row: true, install: []string{"192.168.77.11/32"}, org: []string{"10.20.0.0/16"}}, nil)).
		WithEgressProxy(px)
}

func verifyLaunch(t *testing.T, lp *LaunchProxy) egressproxy.Claims {
	t.Helper()
	c, err := egressproxy.Verify([]byte(testProxyKey), lp.Token, time.Now())
	if err != nil {
		t.Fatalf("the proxy refuses the launch's token: %v", err)
	}
	return c
}

func TestLaunchProxyForClaims(t *testing.T) {
	t.Parallel()
	res := &stubResolver{answers: map[string][]string{"models.example.": {"203.0.113.7"}}}
	api := launchProxyAPI(t, res)
	inst := sqlc.Provider{Kind: "openai_compatible", BaseUrl: "http://192.168.77.11:9100", OrganizationID: mustUUID(t, db.InstallOrganizationID)}
	lp, err := api.LaunchProxyFor(context.Background(), inst)
	if err != nil || lp == nil {
		t.Fatalf("install provider: %v, %v", lp, err)
	}
	c := verifyLaunch(t, lp)
	if !reflect.DeepEqual(c.Hosts, []string{"192.168.77.11:9100"}) || !reflect.DeepEqual(c.PrivateCIDRs, []string{"192.168.77.11/32"}) {
		t.Errorf("claims = %+v, want the provider's destination and the install allowlist", c)
	}
	// The expiry is the launch's: long enough for a session, and finite.
	if exp := time.Unix(c.Expires, 0); exp.Before(time.Now().Add(harnessProxyTokenTTL-time.Minute)) || exp.After(time.Now().Add(harnessProxyTokenTTL+time.Minute)) {
		t.Errorf("token expires %v, want about %v from now", exp, harnessProxyTokenTTL)
	}
	if lp.URL != "http://huddle-egress-proxy.ns.svc.cluster.local:3128" {
		t.Errorf("url = %q", lp.URL)
	}
	env := lp.Env()
	if env[EgressProxyDestsEnv] != "192.168.77.11:9100" || env[EgressProxyTokenEnv] != lp.Token || env[EgressProxyURLEnv] != lp.URL {
		t.Errorf("env = %v", env)
	}
	// An organization's provider gets the organization's list, never the install's.
	org := sqlc.Provider{Kind: "openai_compatible", BaseUrl: "https://models.example/v1", OrganizationID: mustUUID(t, testOrgID)}
	lp, err = api.LaunchProxyFor(context.Background(), org)
	if err != nil {
		t.Fatal(err)
	}
	c = verifyLaunch(t, lp)
	if !reflect.DeepEqual(c.Hosts, []string{"models.example:443"}) || !reflect.DeepEqual(c.PrivateCIDRs, []string{"10.20.0.0/16"}) {
		t.Errorf("org claims = %+v", c)
	}
}

func TestLaunchProxyForRefusesAddressOutsideAllowlist(t *testing.T) {
	t.Parallel()
	api := launchProxyAPI(t, &stubResolver{answers: map[string][]string{"evil.example.": {"10.96.0.1"}}})
	for name, base := range map[string]string{
		"cluster address by name": "https://evil.example",
		"private literal":         "http://192.168.77.12:9100",
		"metadata":                "http://169.254.169.254",
	} {
		_, err := api.LaunchProxyFor(context.Background(), sqlc.Provider{Kind: "openai_compatible", BaseUrl: base, OrganizationID: mustUUID(t, db.InstallOrganizationID)})
		if !errors.Is(err, ErrLaunchEgress) {
			t.Errorf("%s: err = %v, want ErrLaunchEgress", name, err)
		}
	}
}

func TestLaunchProxyForSubscriptionHosts(t *testing.T) {
	t.Parallel()
	api := launchProxyAPI(t, &stubResolver{})
	lp, err := api.LaunchProxyForHosts(context.Background(), SubscriptionHosts)
	if err != nil {
		t.Fatal(err)
	}
	c := verifyLaunch(t, lp)
	if !reflect.DeepEqual(c.Hosts, []string{"api.anthropic.com:443", "platform.claude.com:443"}) || len(c.PrivateCIDRs) != 0 {
		t.Errorf("claims = %+v, want the Anthropic hosts and no private range", c)
	}
}

func TestLaunchProxyOffIsNil(t *testing.T) {
	t.Parallel()
	var nilAPI *ProviderAPI
	for name, p := range map[string]*ProviderAPI{"nil": nilAPI, "unset": {}} {
		if p.EgressProxyOn() {
			t.Errorf("%s: proxy reported on", name)
		}
		if lp, err := p.LaunchProxyFor(context.Background(), sqlc.Provider{}); lp != nil || err != nil {
			t.Errorf("%s: %v, %v", name, lp, err)
		}
		if lp, err := p.LaunchProxyForHosts(context.Background(), SubscriptionHosts); lp != nil || err != nil {
			t.Errorf("%s hosts: %v, %v", name, lp, err)
		}
	}
}

func TestWithEgressProxyFillsEnvInPlaceOfAddresses(t *testing.T) {
	t.Parallel()
	api := launchProxyAPI(t, &stubResolver{}).WithLaunchEgress(&LaunchEgress{Resolver: &stubResolver{}})
	l := &HarnessPlanner{providers: api}
	row := sqlc.Provider{Kind: "openai_compatible", BaseUrl: "http://192.168.77.11:9100", OrganizationID: mustUUID(t, db.InstallOrganizationID)}
	in := labPlan{provider: row, env: map[string]string{"HUDDLE_MODEL": "m"}, egress: nil}
	out, err := l.withEgress(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if out.proxy == nil || len(out.egress) != 0 {
		t.Fatalf("proxy = %v, egress = %v: want the proxy and no pinned address", out.proxy, out.egress)
	}
	if out.env["HUDDLE_MODEL"] != "m" || out.env[EgressProxyDestsEnv] != "192.168.77.11:9100" || !strings.Contains(out.env[EgressProxyTokenEnv], ".") {
		t.Errorf("env = %v", out.env)
	}
	if _, set := in.env[EgressProxyTokenEnv]; set {
		t.Error("the planner's env map was changed in place")
	}
	// Off: today's behaviour, no proxy env.
	off, err := (&HarnessPlanner{providers: NewProviderAPI(nil, nil, nil)}).withEgress(context.Background(), in)
	if err != nil || off.proxy != nil || off.env[EgressProxyURLEnv] != "" {
		t.Errorf("proxy off: %+v, %v", off, err)
	}
}
