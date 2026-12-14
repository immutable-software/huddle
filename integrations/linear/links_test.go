package linear

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/andrewmyhre/huddle/integrations"
)

const (
	wsID    = "0b5c3c1e-1111-4222-8333-944455556666"
	teamA   = "11111111-aaaa-4bbb-8ccc-000000000001"
	teamB   = "11111111-aaaa-4bbb-8ccc-000000000002"
	teamsJS = `{"data":{"organization":{"id":"` + wsID + `"},"teams":{"nodes":[` +
		`{"id":"` + teamA + `","key":"IMM","name":"Huddle"},` +
		`{"id":"` + teamB + `","key":"OPS","name":"Operations"},` +
		`{"id":"bad","key":"X","name":"Dropped"}]}}}`
)

type linkHostStub struct{ hc *http.Client }

func (h linkHostStub) Open([]byte) (map[string]string, error) { return nil, nil }
func (h linkHostStub) Audit(string, string) error             { return nil }
func (h linkHostStub) HTTP() *http.Client                     { return h.hc }

type fakeTokens struct {
	err        error
	reconnects int
	orgs       []string
}

func (f *fakeTokens) AccessToken(_ context.Context, org string) (string, error) {
	f.orgs = append(f.orgs, org)
	return "lin_oauth_access_1", f.err
}
func (f *fakeTokens) MarkNeedsReconnect(context.Context, string) error { f.reconnects++; return nil }

func linkedKind(t *testing.T, ts TokenSource) *Linear {
	l := New()
	l.SetGlobal(func() (integrations.Config, bool) {
		return integrations.Config{Public: map[string]any{"client_id": "lin-client"}, Secrets: map[string]string{"client_secret": "s3cretvalue"}}, true
	})
	l.SetTokens(ts)
	return l
}

func orgCfg(pub map[string]any) integrations.Config {
	if pub == nil {
		pub = map[string]any{"workspace_id": wsID}
	}
	return integrations.Config{Public: pub, OrganizationID: "org-1"}
}

func TestCandidatesListTeams(t *testing.T) {
	f := newFakeLinear(t)
	f.workspace = teamsJS
	ts := &fakeTokens{}
	rs, err := linkedKind(t, ts).Candidates(context.Background(), linkHostStub{f.client()}, orgCfg(nil), "u")
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 2 {
		t.Fatalf("candidates = %+v, want the two valid teams", rs)
	}
	if r := rs[0]; r.Kind != "team" || r.ID != teamA || r.ExternalID != "IMM" || r.Label != "IMM Huddle" || r.Attrs["key"] != "IMM" {
		t.Errorf("first = %+v", r)
	}
	if f.auth[0] != "Bearer lin_oauth_access_1" || len(ts.orgs) != 1 || ts.orgs[0] != "org-1" {
		t.Errorf("auth %v orgs %v", f.auth, ts.orgs)
	}
	for _, h := range f.hosts {
		if h != "https://api.linear.app" {
			t.Errorf("called %s", h)
		}
	}
}

func TestAllowed(t *testing.T) {
	f := newFakeLinear(t)
	f.workspace = teamsJS
	l := linkedKind(t, &fakeTokens{})
	h := linkHostStub{f.client()}
	ok := integrations.Resource{Kind: "team", ID: teamB, ExternalID: "OPS"}
	if err := l.Allowed(context.Background(), h, orgCfg(nil), ok); err != nil {
		t.Fatalf("a workspace team is refused: %v", err)
	}
	for name, r := range map[string]integrations.Resource{
		"other workspace's team": {Kind: "team", ID: "22222222-aaaa-4bbb-8ccc-000000000009", ExternalID: "OPS"},
		"wrong key":              {Kind: "team", ID: teamB, ExternalID: "IMM"},
		"wrong kind":             {Kind: "repository", ID: teamB, ExternalID: "OPS"},
		"not a uuid":             {Kind: "team", ID: "../x", ExternalID: "OPS"},
		"no key":                 {Kind: "team", ID: teamB},
	} {
		if err := l.Allowed(context.Background(), h, orgCfg(nil), r); err == nil {
			t.Errorf("%s was allowed", name)
		}
	}
}

func TestWorkspaceMismatchRefused(t *testing.T) {
	f := newFakeLinear(t)
	f.workspace = teamsJS
	cfg := orgCfg(map[string]any{"workspace_id": "99999999-1111-4222-8333-944455556666"})
	_, err := linkedKind(t, &fakeTokens{}).Candidates(context.Background(), linkHostStub{f.client()}, cfg, "u")
	var ref integrations.Refusal
	if !errors.As(err, &ref) {
		t.Fatalf("err = %v, want a refusal", err)
	}
}

func TestNotConnectedAndReconnect(t *testing.T) {
	f := newFakeLinear(t)
	f.workspace = teamsJS
	h := linkHostStub{f.client()}
	ctx := context.Background()
	cases := map[string]struct {
		l    *Linear
		cfg  integrations.Config
		want string
	}{
		"no workspace":        {linkedKind(t, &fakeTokens{}), orgCfg(map[string]any{}), "not connected"},
		"needs_reconnect":     {linkedKind(t, &fakeTokens{}), orgCfg(map[string]any{"workspace_id": wsID, "needs_reconnect": true}), "connect Linear again"},
		"token missing":       {linkedKind(t, &fakeTokens{err: ErrNotConnected}), orgCfg(nil), "not connected"},
		"token needs reconn.": {linkedKind(t, &fakeTokens{err: ErrReconnect}), orgCfg(nil), "connect Linear again"},
		"no token source":     {linkedKind(t, nil), orgCfg(nil), "not configured"},
	}
	for name, c := range cases {
		rs, err := c.l.Candidates(ctx, h, c.cfg, "u")
		var ref integrations.Refusal
		if !errors.As(err, &ref) || !strings.Contains(string(ref), c.want) || len(rs) != 0 {
			t.Errorf("%s: rs=%v err=%v, want a refusal containing %q", name, rs, err, c.want)
		}
		if err := c.l.Allowed(ctx, h, c.cfg, integrations.Resource{Kind: "team", ID: teamA, ExternalID: "IMM"}); !errors.As(err, &ref) {
			t.Errorf("%s: Allowed err = %v, want a refusal", name, err)
		}
	}
	if len(f.auth) != 0 {
		t.Errorf("Linear was called %d times with no usable grant", len(f.auth))
	}
}

func TestLinearRefusingTheTokenMarksReconnect(t *testing.T) {
	f := newFakeLinear(t)
	srv := f.srv.Config.Handler
	f.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/graphql" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		srv.ServeHTTP(w, r)
	})
	ts := &fakeTokens{}
	_, err := linkedKind(t, ts).Candidates(context.Background(), linkHostStub{f.client()}, orgCfg(nil), "u")
	var ref integrations.Refusal
	if !errors.As(err, &ref) || ts.reconnects != 1 {
		t.Fatalf("err = %v reconnects = %d", err, ts.reconnects)
	}
}
