package mcpauth

import (
	"context"
	"net/url"
	"testing"
	"time"
)

func authQuery(t *testing.T, st State) url.Values {
	t.Helper()
	ctx := context.Background()
	ms := NewMemStore()
	c, err := New(Options{Store: ms})
	if err != nil {
		t.Fatal(err)
	}
	ms.Save(ctx, "s", &st)
	u, err := c.BuildAuthURL(ctx, "s", "state", "verifier")
	if err != nil {
		t.Fatal(err)
	}
	pu, err := url.Parse(u)
	if err != nil {
		t.Fatal(err)
	}
	return pu.Query()
}

func baseState(issuer, endpoint string) State {
	return State{Resource: "https://r.example/mcp", Issuer: issuer, AuthorizationEndpoint: endpoint,
		RedirectURI: "https://h.example/cb", ClientID: "c", Scope: "a b"}
}

func TestGoogleAuthURLAsksForOfflineAccess(t *testing.T) {
	q := authQuery(t, baseState("https://accounts.google.com", "https://accounts.google.com/o/oauth2/v2/auth"))
	if q.Get("access_type") != "offline" || q.Get("prompt") != "consent" {
		t.Fatalf("google request lacks offline access: %v", q)
	}
	if q.Get("scope") != "a b" {
		t.Fatalf("scope changed: %q", q.Get("scope"))
	}
}

func TestOtherIssuerKeepsRequestUnchanged(t *testing.T) {
	q := authQuery(t, baseState("https://auth.example", "https://auth.example/authorize"))
	if q.Has("access_type") || q.Has("prompt") || q.Get("scope") != "a b" {
		t.Fatalf("unexpected params: %v", q)
	}
}

func TestOfflineAccessScopeWhenAdvertised(t *testing.T) {
	st := baseState("https://auth.example", "https://auth.example/authorize")
	st.ScopesSupported = []string{"a", "offline_access"}
	if got := authQuery(t, st).Get("scope"); got != "a b offline_access" {
		t.Fatalf("scope %q", got)
	}
	st.Scope = "a offline_access"
	if got := authQuery(t, st).Get("scope"); got != "a offline_access" {
		t.Fatalf("scope duplicated: %q", got)
	}
}

func TestExpiredAccessWithoutRefreshIsNotConnected(t *testing.T) {
	now := time.Now()
	cases := []struct {
		name string
		st   State
		want bool
	}{
		{"none", State{}, false},
		{"fresh access", State{AccessToken: "x", Expiry: now.Add(time.Hour)}, true},
		{"no expiry known", State{AccessToken: "x"}, true},
		{"expired access only", State{AccessToken: "x", Expiry: now.Add(-time.Minute)}, false},
		{"expired access with refresh", State{AccessToken: "x", RefreshToken: "r", Expiry: now.Add(-time.Minute)}, true},
	}
	for _, c := range cases {
		if got := c.st.ConnectedAt(now); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}

func TestCallbackRefreshTokenIsStoredAndUsed(t *testing.T) {
	f := newFakeAS(t)
	rs := newFakeRS(t, f)
	c, st := newTestClient(t)
	ctx := context.Background()
	connect(t, c, f, rs, "s")
	got, _ := st.Load(ctx, "s")
	if got.RefreshToken == "" {
		t.Fatal("refresh token from the callback not stored")
	}
	got.Expiry = time.Now().Add(-time.Hour)
	st.Save(ctx, "s", got)
	if tok, err := c.AccessToken(ctx, "s"); err != nil || tok == "" {
		t.Fatalf("refresh not used: %v", err)
	}
}
