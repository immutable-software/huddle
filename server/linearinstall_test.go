package server

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/integrations"
	"github.com/andrewmyhre/huddle/integrations/linear"
	"github.com/andrewmyhre/huddle/secretbox"
)

// The Linear OAuth install (IMM-3368) without a database: the sealed grant,
// the server-set secrets a save keeps, and the fake Linear the DB tests use.

const (
	fakeLinearAccess  = "lin_oauth_access_do_not_leak"
	fakeLinearRefresh = "lin_oauth_refresh_do_not_leak"
	fakeLinearCode    = "linear-good-code"
	fakeLinearSecret  = "linear-client-secret-do-not-leak"
	fakeWorkspaceID   = "0b5c3c1e-1111-4222-8333-944455556666"
)

// fakeLinearAPI answers Linear's token endpoint and GraphQL, reached only
// through linearRewrite, which refuses every host but api.linear.app.
type fakeLinearAPI struct {
	srv   *httptest.Server
	mu    sync.Mutex
	calls []string
	hosts []string
	forms []url.Values
	// refuse makes the token endpoint answer 400 invalid_grant.
	refuse bool
	// seq numbers the grants handed out, so a refresh is told from the first.
	seq         int
	workspaceID string
	urlKey      string
	// issues answers the issue state query (IMM-3370) when set.
	issues func(w http.ResponseWriter, body []byte)
}

func newFakeLinearAPI(t *testing.T) *fakeLinearAPI {
	f := &fakeLinearAPI{workspaceID: fakeWorkspaceID, urlKey: "acme"}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.calls = append(f.calls, r.Method+" "+r.URL.Path)
		switch r.URL.Path {
		case "/oauth/token":
			_ = r.ParseForm()
			f.forms = append(f.forms, r.PostForm)
			ok := r.PostForm.Get("client_id") == "lin-client" && r.PostForm.Get("client_secret") == fakeLinearSecret
			switch r.PostForm.Get("grant_type") {
			case "authorization_code":
				ok = ok && r.PostForm.Get("code") == fakeLinearCode
			case "refresh_token":
				ok = ok && strings.HasPrefix(r.PostForm.Get("refresh_token"), fakeLinearRefresh)
			default:
				ok = false
			}
			if !ok || f.refuse {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
				return
			}
			f.seq++
			_, _ = fmt.Fprintf(w, `{"access_token":"%s-%d","token_type":"Bearer","expires_in":86399,"scope":"read","refresh_token":"%s-%d"}`,
				fakeLinearAccess, f.seq, fakeLinearRefresh, f.seq)
		case "/graphql":
			if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer "+fakeLinearAccess) {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if body, _ := io.ReadAll(r.Body); f.issues != nil && bytes.Contains(body, []byte("HuddleIssues")) {
				f.issues(w, body)
				return
			}
			_, _ = fmt.Fprintf(w, `{"data":{"organization":{"id":"%s","name":"Acme Inc","urlKey":"%s"}}}`, f.workspaceID, f.urlKey)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

type linearRewrite struct{ f *fakeLinearAPI }

func (r linearRewrite) RoundTrip(req *http.Request) (*http.Response, error) {
	r.f.mu.Lock()
	r.f.hosts = append(r.f.hosts, req.URL.Scheme+"://"+req.URL.Host)
	r.f.mu.Unlock()
	if req.URL.Scheme != "https" || req.URL.Host != "api.linear.app" {
		return nil, fmt.Errorf("unexpected host %q", req.URL.Host)
	}
	u, _ := url.Parse(r.f.srv.URL)
	req = req.Clone(req.Context())
	req.URL.Scheme, req.URL.Host = u.Scheme, u.Host
	return r.f.srv.Client().Transport.RoundTrip(req)
}

// client is the seam: the code keeps Linear's fixed hosts and the transport
// sends them to the fake.
func (f *fakeLinearAPI) client() *http.Client {
	return &http.Client{Timeout: 5 * time.Second, Transport: linearRewrite{f: f}}
}

func (f *fakeLinearAPI) count(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.HasSuffix(c, " "+path) {
			n++
		}
	}
	return n
}

type fakeLinearApp struct{ ok bool }

func (f fakeLinearApp) App() (linear.AppConfig, bool) {
	return linear.AppConfig{ClientID: "lin-client", ClientSecret: fakeLinearSecret}, f.ok
}

func TestLinearTokensSealAndOpen(t *testing.T) {
	box, _ := secretbox.New(make([]byte, 32))
	id, _ := newUUID()
	exp := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	ct, err := sealLinearTokens(box, id, linear.NewTokens(fakeLinearAccess, fakeLinearRefresh, exp, exp.Add(time.Hour)))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(ct, []byte(fakeLinearAccess)) || bytes.Contains(ct, []byte(fakeLinearRefresh)) || bytes.Contains(ct, []byte("lin_oauth")) {
		t.Fatal("a token is in the ciphertext in the clear")
	}
	tok, ok, err := openLinearTokens(box, sqlc.OrganizationIntegration{ID: id, SecretsCiphertext: ct})
	if err != nil || !ok || tok.Access() != fakeLinearAccess || tok.Refresh() != fakeLinearRefresh || !tok.AccessExpiresAt.Equal(exp) {
		t.Fatalf("open = %v %v %v", tok, ok, err)
	}
	// A box copied to another row does not open.
	other, _ := newUUID()
	if _, _, err := openLinearTokens(box, sqlc.OrganizationIntegration{ID: other, SecretsCiphertext: ct}); err == nil {
		t.Fatal("the grant opened under another row's id")
	}
}

// A save of the linear row (stage overrides) keeps the grant the callback
// sealed, and a request cannot write the grant itself.
func TestLinearSaveKeepsTheGrantAndRefusesWritingIt(t *testing.T) {
	integ := linear.New()
	sc, err := integrations.CompileSchema(integ.Schema(integrations.LevelOrg))
	if err != nil {
		t.Fatal(err)
	}
	old := map[string]any{"workspace_id": fakeWorkspaceID, "workspace_url_key": "acme", "workspace_name": "Acme"}
	stored := map[string]string{linearAccessToken: "a", linearRefreshToken: "r", linearAccessExpiresAt: "2026-12-15T10:00:00Z", linearRefreshExpiresAt: "2027-01-14T10:00:00Z"}
	res, err := resolveLevel(context.Background(), integ, integrations.LevelOrg, sc,
		levelRequest{Config: map[string]any{"stage_overrides": map[string]any{"QA": "in_review"}}}, old, stored)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range stored {
		if res.Secrets[k] != v {
			t.Errorf("secret %s = %q after a save, want it kept", k, res.Secrets[k])
		}
	}
	if res.Public["workspace_id"] != fakeWorkspaceID {
		t.Errorf("workspace_id = %v after a save", res.Public["workspace_id"])
	}
	for _, req := range []levelRequest{
		{Secrets: map[string]string{linearAccessToken: "typed"}},
		{Secrets: map[string]string{linearRefreshToken: "typed"}},
		{Config: map[string]any{"workspace_id": "1b5c3c1e-1111-4222-8333-944455556666"}},
		{Config: map[string]any{"needs_reconnect": false}},
	} {
		if _, err := resolveLevel(context.Background(), integ, integrations.LevelOrg, sc, req, old, stored); err == nil {
			t.Errorf("request %+v was accepted", req)
		}
	}
}

func TestLinearInstallDefaultClientIsThePublicAddressOne(t *testing.T) {
	a := NewLinearInstallAPI(nil, nil, fakeLinearApp{ok: true}, nil, "https://huddle.example/", nil)
	if a.hc == nil || a.hc == http.DefaultClient || a.hc.Timeout == 0 {
		t.Fatalf("install client = %+v", a.hc)
	}
	tk := NewLinearTokens(nil, nil, fakeLinearApp{ok: true}, nil)
	if tk.hc == nil || tk.hc == http.DefaultClient || tk.hc.Timeout == 0 {
		t.Fatalf("token client = %+v", tk.hc)
	}
	if got := a.RedirectURI(); got != "https://huddle.example/api/v1/integrations/linear/callback" {
		t.Errorf("redirect uri = %q", got)
	}
}
