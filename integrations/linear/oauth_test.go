package linear

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andrewmyhre/huddle/integrations"
)

// fakeLinear answers Linear's token endpoint and GraphQL. It is reached only
// through a transport that rewrites the fixed hosts, so the code under test
// keeps using https://api.linear.app.
type fakeLinear struct {
	srv   *httptest.Server
	mu    sync.Mutex
	hosts []string
	forms []url.Values
	auth  []string
	// tokenStatus overrides the token answer's status (0: 200).
	tokenStatus int
	workspace   string
}

func newFakeLinear(t *testing.T) *fakeLinear {
	f := &fakeLinear{workspace: `{"data":{"organization":{"id":"0b5c3c1e-1111-4222-8333-944455556666","name":"Acme","urlKey":"acme"}}}`}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.auth = append(f.auth, r.Header.Get("Authorization"))
		switch r.URL.Path {
		case "/oauth/token":
			_ = r.ParseForm()
			f.forms = append(f.forms, r.PostForm)
			if f.tokenStatus != 0 {
				w.WriteHeader(f.tokenStatus)
				_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
				return
			}
			_, _ = w.Write([]byte(`{"access_token":"lin_oauth_access_1","token_type":"Bearer","expires_in":86399,"scope":"read","refresh_token":"lin_refresh_1"}`))
		case "/graphql":
			_, _ = w.Write([]byte(f.workspace))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// rewrite sends requests for Linear's fixed hosts to the fake and refuses any
// other host, so a test fails if the code calls somewhere else.
type rewrite struct {
	f    *fakeLinear
	base http.RoundTripper
}

func (r rewrite) RoundTrip(req *http.Request) (*http.Response, error) {
	r.f.mu.Lock()
	r.f.hosts = append(r.f.hosts, req.URL.Scheme+"://"+req.URL.Host)
	r.f.mu.Unlock()
	if req.URL.Scheme != "https" || req.URL.Host != "api.linear.app" {
		return nil, fmt.Errorf("unexpected host %s", req.URL.Host)
	}
	u, _ := url.Parse(r.f.srv.URL)
	req = req.Clone(req.Context())
	req.URL.Scheme, req.URL.Host = u.Scheme, u.Host
	return r.base.RoundTrip(req)
}

func (f *fakeLinear) client() *http.Client {
	return &http.Client{Timeout: 5 * time.Second, Transport: rewrite{f: f, base: f.srv.Client().Transport}}
}

var testApp = AppConfig{ClientID: "lin-client", ClientSecret: "client-secret-do-not-leak"}

func TestAuthorizeURL(t *testing.T) {
	u, err := url.Parse(testApp.AuthorizeURL("https://huddle.example/api/v1/integrations/linear/callback", "st4te"))
	if err != nil {
		t.Fatal(err)
	}
	if u.Scheme != "https" || u.Host != "linear.app" || u.Path != "/oauth/authorize" {
		t.Fatalf("authorize endpoint = %s", u)
	}
	q := u.Query()
	want := map[string]string{"client_id": "lin-client", "redirect_uri": "https://huddle.example/api/v1/integrations/linear/callback",
		"response_type": "code", "scope": "read", "state": "st4te", "actor": "app"}
	for k, v := range want {
		if q.Get(k) != v {
			t.Errorf("%s = %q, want %q", k, q.Get(k), v)
		}
	}
	if strings.Contains(u.String(), testApp.ClientSecret) {
		t.Error("the authorize URL carries the client secret")
	}
}

func TestExchangeCodeAndWorkspace(t *testing.T) {
	f := newFakeLinear(t)
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	c := NewClient(testApp, f.client()).WithClock(func() time.Time { return now })
	tok, err := c.ExchangeCode(context.Background(), "the-code", "https://huddle.example/cb")
	if err != nil {
		t.Fatal(err)
	}
	if tok.Access() != "lin_oauth_access_1" || tok.Refresh() != "lin_refresh_1" {
		t.Fatalf("tokens = %q %q", tok.Access(), tok.Refresh())
	}
	if !tok.AccessExpiresAt.Equal(now.Add(86399*time.Second)) || !tok.RefreshExpiresAt.Equal(now.Add(30*24*time.Hour)) {
		t.Errorf("expiry = %v / %v", tok.AccessExpiresAt, tok.RefreshExpiresAt)
	}
	form := f.forms[0]
	if form.Get("grant_type") != "authorization_code" || form.Get("code") != "the-code" || form.Get("redirect_uri") != "https://huddle.example/cb" ||
		form.Get("client_id") != "lin-client" || form.Get("client_secret") != testApp.ClientSecret {
		t.Errorf("token form = %v", form)
	}
	ws, err := c.Workspace(context.Background(), tok.Access())
	if err != nil {
		t.Fatal(err)
	}
	if ws != (Workspace{ID: "0b5c3c1e-1111-4222-8333-944455556666", URLKey: "acme", Name: "Acme"}) {
		t.Errorf("workspace = %+v", ws)
	}
	if f.auth[1] != "Bearer lin_oauth_access_1" {
		t.Errorf("graphql auth = %q", f.auth[1])
	}
	for _, h := range f.hosts {
		if h != "https://api.linear.app" {
			t.Errorf("called %s, want only https://api.linear.app", h)
		}
	}
}

func TestRefreshRotates(t *testing.T) {
	f := newFakeLinear(t)
	tok, err := NewClient(testApp, f.client()).Refresh(context.Background(), "old-refresh")
	if err != nil || tok.Refresh() != "lin_refresh_1" {
		t.Fatalf("refresh = %v, %v", tok, err)
	}
	if g := f.forms[0]; g.Get("grant_type") != "refresh_token" || g.Get("refresh_token") != "old-refresh" || g.Get("client_secret") != testApp.ClientSecret {
		t.Errorf("refresh form = %v", g)
	}
}

func TestRefusals(t *testing.T) {
	for _, st := range []int{http.StatusBadRequest, http.StatusUnauthorized} {
		f := newFakeLinear(t)
		f.tokenStatus = st
		if _, err := NewClient(testApp, f.client()).ExchangeCode(context.Background(), "bad", "https://x/cb"); err != ErrRefused {
			t.Errorf("status %d: err = %v, want ErrRefused", st, err)
		}
		if _, err := NewClient(testApp, f.client()).Refresh(context.Background(), "spent"); err != ErrRefused {
			t.Errorf("refresh status %d: err = %v, want ErrRefused", st, err)
		}
	}
	f := newFakeLinear(t)
	f.tokenStatus = http.StatusBadGateway
	if _, err := NewClient(testApp, f.client()).ExchangeCode(context.Background(), "c", "https://x/cb"); err == nil || err == ErrRefused {
		t.Errorf("a 502 is not a refusal: %v", err)
	}
	if _, err := NewClient(testApp, f.client()).ExchangeCode(context.Background(), "", "https://x/cb"); err != ErrRefused {
		t.Errorf("an empty code: %v", err)
	}
}

func TestWorkspaceRefusesABadAnswer(t *testing.T) {
	for _, body := range []string{
		`{"data":{"organization":{"id":"not-a-uuid","name":"Acme","urlKey":"acme"}}}`,
		`{"data":{"organization":{"id":"0b5c3c1e-1111-4222-8333-944455556666","name":"Acme","urlKey":"../evil"}}}`,
		`{"data":{"organization":{"id":"0b5c3c1e-1111-4222-8333-944455556666","name":"","urlKey":"acme"}}}`,
	} {
		f := newFakeLinear(t)
		f.workspace = body
		if _, err := NewClient(testApp, f.client()).Workspace(context.Background(), "tok"); err != ErrBadWorkspace {
			t.Errorf("%s: err = %v, want ErrBadWorkspace", body, err)
		}
	}
	f := newFakeLinear(t)
	f.workspace = `{"errors":[{"message":"nope"}]}`
	if _, err := NewClient(testApp, f.client()).Workspace(context.Background(), "tok"); err == nil {
		t.Error("a GraphQL error was accepted")
	}
}

func TestSecretsNeverPrint(t *testing.T) {
	tok := NewTokens("lin_access_secret", "lin_refresh_secret", time.Now(), time.Now())
	b, _ := json.Marshal(tok)
	for _, s := range []string{fmt.Sprint(tok), fmt.Sprintf("%#v %+v", tok, tok), string(b), testApp.String(), fmt.Sprint(testApp)} {
		if strings.Contains(s, "secret") && !strings.Contains(s, "redacted") || strings.Contains(s, "lin_access_secret") || strings.Contains(s, "do-not-leak") {
			t.Errorf("printed a secret: %s", s)
		}
	}
}

func TestAppFromGlobal(t *testing.T) {
	l := New()
	if _, ok := l.App(); ok {
		t.Fatal("an app without global config")
	}
	l.SetGlobal(func() (integrations.Config, bool) {
		return integrations.Config{Public: map[string]any{"client_id": "lin-client"}, Secrets: map[string]string{"client_secret": "s3cretvalue"}}, true
	})
	if a, ok := l.App(); !ok || a.ClientID != "lin-client" || a.ClientSecret != "s3cretvalue" {
		t.Fatalf("app = %v %v", a, ok)
	}
	l.SetGlobal(func() (integrations.Config, bool) {
		return integrations.Config{Public: map[string]any{"client_id": "lin-client"}}, true
	})
	if _, ok := l.App(); ok {
		t.Fatal("an app without a client secret")
	}
}

// No base URL or host is configurable: every Linear address in the package is
// one of the fixed constants.
func TestHostsAreFixed(t *testing.T) {
	src, err := os.ReadFile("oauth.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range regexp.MustCompile(`https?://[A-Za-z0-9.-]+`).FindAllString(string(src), -1) {
		switch m {
		case "https://linear.app", "https://api.linear.app":
		default:
			t.Errorf("unexpected host literal %s in oauth.go", m)
		}
	}
	if strings.Contains(string(src), "base_url") || strings.Contains(string(src), "http.DefaultClient") {
		t.Error("oauth.go names a configurable base URL or the default client")
	}
}
