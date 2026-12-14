package server

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db"
	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/integrations"
	"github.com/andrewmyhre/huddle/secretbox"
)

// The Linear OAuth install (IMM-3368) over the real test Postgres and a fake
// Linear (httptest, reached through a transport that rewrites Linear's fixed
// hosts). Never the real Linear API.

type linInstallRig struct {
	t      *testing.T
	api    *LinearInstallAPI
	tokens *LinearTokens
	lin    *fakeLinearAPI
	admins *admins
	box    *secretbox.Box
	q      *sqlc.Queries
	now    time.Time
	orgs   map[string]pgtype.UUID
	exec   func(sql string, args ...any) error
	count  func(sql string, args ...any) int
}

func newLinInstallRig(t *testing.T) *linInstallRig {
	t.Helper()
	pool := testDBPool(t)
	ctx := context.Background()
	q := sqlc.New(pool)
	box, _ := secretbox.New(make([]byte, 32))
	r := &linInstallRig{t: t, lin: newFakeLinearAPI(t), admins: &admins{in: map[string]bool{adminA: true, adminB: true}}, box: box, q: q,
		now: time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC), orgs: map[string]pgtype.UUID{}}
	clock := func() time.Time { return r.now }
	r.api = NewLinearInstallAPI(pool, box, fakeLinearApp{ok: true}, r.admins, "https://huddle.example", nil).WithHTTP(r.lin.client()).WithClock(clock)
	r.tokens = NewLinearTokens(pool, box, fakeLinearApp{ok: true}, nil).WithHTTP(r.lin.client()).WithClock(clock)
	for _, slug := range []string{"lin-a", "lin-b"} {
		id, _ := newUUID()
		if _, err := q.CreateOrganization(ctx, sqlc.CreateOrganizationParams{ID: id, Slug: slug, Name: slug, CreatedBy: adminA}); err != nil {
			t.Fatal(err)
		}
		r.orgs[slug] = id
	}
	r.exec = func(sql string, args ...any) error { _, err := pool.Exec(ctx, sql, args...); return err }
	r.count = func(sql string, args ...any) int {
		var n int
		if err := pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	return r
}

func (r *linInstallRig) ctx(org, user string) context.Context {
	c := noteRequestSession(context.Background(), &Session{UserID: user, Email: user + "@example.com"})
	return noteAuthScope(c, db.Scope{Organization: db.OrganizationDomain(r.orgs[org])})
}

// start issues a state for user in org, checking the authorize URL.
func (r *linInstallRig) start(org, user string) string {
	r.t.Helper()
	out, err := r.api.Start(r.ctx(org, user), &LinearInstallInput{OrgID: uuidString(r.orgs[org])})
	if err != nil {
		r.t.Fatalf("start: %v", err)
	}
	u, err := url.Parse(out.Body.URL)
	if err != nil || u.Host != "linear.app" || u.Path != "/oauth/authorize" || u.Query().Get("state") == "" ||
		u.Query().Get("redirect_uri") != "https://huddle.example/api/v1/integrations/linear/callback" || u.Query().Get("scope") != "read" ||
		u.Query().Get("actor") != "app" || u.Query().Get("client_id") != "lin-client" {
		r.t.Fatalf("authorize url = %q (%v)", out.Body.URL, err)
	}
	if !out.Body.ExpiresAt.Equal(r.now.Add(LinearInstallStateTTL)) {
		r.t.Errorf("expires_at = %v", out.Body.ExpiresAt)
	}
	return u.Query().Get("state")
}

// callback calls the redirect URI as user in org and returns the ?linear=
// code of the redirect, or the error.
func (r *linInstallRig) callback(org, user, state, code string) (string, error) {
	r.t.Helper()
	out, err := r.api.Callback(r.ctx(org, user), &LinearCallbackInput{State: state, Code: code})
	if err != nil {
		return "", err
	}
	if out.Status != http.StatusSeeOther || out.CacheControl != "no-store" {
		r.t.Fatalf("status = %d cache %q", out.Status, out.CacheControl)
	}
	u, err := url.Parse(out.Location)
	if err != nil || u.Path != "/orgs/"+org+"/integrations" {
		r.t.Fatalf("location = %q (%v)", out.Location, err)
	}
	return u.Query().Get("linear"), nil
}

func (r *linInstallRig) row(org string) (sqlc.OrganizationIntegration, bool) {
	row, err := r.q.GetOrganizationIntegration(context.Background(), sqlc.GetOrganizationIntegrationParams{OrganizationID: r.orgs[org], Kind: integrations.KindLinear})
	return row, err == nil
}

func (r *linInstallRig) cfg(org string) map[string]any {
	row, ok := r.row(org)
	if !ok {
		return nil
	}
	cfg, _ := publicOf(row.Config)
	return cfg
}

func TestLinearInstallBindsSealsAndAudits(t *testing.T) {
	t.Parallel()
	r := newLinInstallRig(t)
	state := r.start("lin-a", adminA)
	code, err := r.callback("lin-a", adminA, state, fakeLinearCode)
	if err != nil || code != LinearInstalled {
		t.Fatalf("callback = %q, %v", code, err)
	}
	cfg := r.cfg("lin-a")
	if cfg["workspace_id"] != fakeWorkspaceID || cfg["workspace_url_key"] != "acme" || cfg["workspace_name"] != "Acme Inc" {
		t.Errorf("config = %v", cfg)
	}
	row, _ := r.row("lin-a")
	if !row.Enabled || row.UpdatedBy != adminA {
		t.Errorf("row = %+v", row)
	}
	// Sealed: the tokens are not in any column in the clear, and the box opens
	// to them under the row's id.
	if bytes.Contains(row.SecretsCiphertext, []byte("lin_oauth")) || bytes.Contains(row.Config, []byte("lin_oauth")) {
		t.Fatal("a token is stored in the clear")
	}
	tok, ok, err := openLinearTokens(r.box, row)
	if err != nil || !ok || tok.Access() != fakeLinearAccess+"-1" || tok.Refresh() != fakeLinearRefresh+"-1" ||
		!tok.AccessExpiresAt.Equal(r.now.Add(86399*time.Second)) || !tok.RefreshExpiresAt.Equal(r.now.Add(30*24*time.Hour)) {
		t.Fatalf("sealed grant = %v %v %v", tok, ok, err)
	}
	if n := r.count(`SELECT count(*) FROM organization_audit_events WHERE organization_id = $1 AND kind = 'integration' AND action = 'set' AND subject = 'linear' AND actor = $2`, r.orgs["lin-a"], adminA); n != 1 {
		t.Errorf("%d audit rows, want 1", n)
	}
	// The exchange used the redirect URI the authorize URL carried.
	if f := r.lin.forms[0]; f.Get("redirect_uri") != "https://huddle.example/api/v1/integrations/linear/callback" || f.Get("grant_type") != "authorization_code" {
		t.Errorf("token form = %v", f)
	}
	for _, h := range r.lin.hosts {
		if h != "https://api.linear.app" {
			t.Errorf("called %s", h)
		}
	}
	// The state hash is stored, never the state.
	if n := r.count(`SELECT count(*) FROM integration_install_states WHERE kind = 'linear' AND state_hash = $1`, []byte(state)); n != 0 {
		t.Error("the raw state is stored")
	}
}

func TestLinearInstallStateIsSingleUseAndExpires(t *testing.T) {
	t.Parallel()
	r := newLinInstallRig(t)
	state := r.start("lin-a", adminA)
	if code, err := r.callback("lin-a", adminA, state, fakeLinearCode); err != nil || code != LinearInstalled {
		t.Fatalf("first use = %q, %v", code, err)
	}
	_, err := r.callback("lin-a", adminA, state, fakeLinearCode)
	wantError(t, err, http.StatusBadRequest, "replay")

	state = r.start("lin-a", adminA)
	r.now = r.now.Add(LinearInstallStateTTL + time.Second)
	_, err = r.callback("lin-a", adminA, state, fakeLinearCode)
	wantError(t, err, http.StatusBadRequest, "expired")

	_, err = r.callback("lin-a", adminA, "forged-state", fakeLinearCode)
	wantError(t, err, http.StatusBadRequest, "forged")
	if n := r.lin.count("/oauth/token"); n != 1 {
		t.Errorf("%d code exchanges, want only the first", n)
	}
}

// A state issued to one admin does not work for another, and is not burnt by
// the attempt. A GitHub state does not work here either.
func TestLinearInstallWrongUserAndKind(t *testing.T) {
	t.Parallel()
	r := newLinInstallRig(t)
	state := r.start("lin-a", adminA)
	_, err := r.callback("lin-a", adminB, state, fakeLinearCode)
	wantError(t, err, http.StatusBadRequest, "another admin's state")
	if code, err := r.callback("lin-a", adminA, state, fakeLinearCode); err != nil || code != LinearInstalled {
		t.Fatalf("the issuer after another's attempt = %q, %v", code, err)
	}
	gh := "github-kind-state"
	if err := r.exec(`INSERT INTO integration_install_states (state_hash, organization_id, user_id, kind, expires_at) VALUES ($1, $2, $3, 'github', $4)`,
		hashState(gh), r.orgs["lin-a"], adminA, r.now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	_, err = r.callback("lin-a", adminA, gh, fakeLinearCode)
	wantError(t, err, http.StatusBadRequest, "a github state")
}

func TestLinearInstallNoLongerAdmin(t *testing.T) {
	t.Parallel()
	r := newLinInstallRig(t)
	state := r.start("lin-a", adminA)
	r.admins.mu.Lock()
	delete(r.admins.in, adminA)
	r.admins.mu.Unlock()
	_, err := r.callback("lin-a", adminA, state, fakeLinearCode)
	wantError(t, err, http.StatusForbidden, "former admin")
	if _, ok := r.row("lin-a"); ok {
		t.Error("a former admin bound a workspace")
	}
	if r.lin.count("/oauth/token") != 0 {
		t.Error("the code was exchanged for a former admin")
	}
}

func TestLinearInstallClaimedWorkspace(t *testing.T) {
	t.Parallel()
	r := newLinInstallRig(t)
	state := r.start("lin-b", adminB)
	if code, err := r.callback("lin-b", adminB, state, fakeLinearCode); err != nil || code != LinearInstalled {
		t.Fatalf("org b = %q, %v", code, err)
	}
	state = r.start("lin-a", adminA)
	code, err := r.callback("lin-a", adminA, state, fakeLinearCode)
	if err != nil || code != LinearWorkspaceClaimed {
		t.Fatalf("org a claiming the same workspace = %q, %v", code, err)
	}
	if _, ok := r.row("lin-a"); ok {
		t.Error("a workspace another organization holds was bound a second time")
	}
	if r.cfg("lin-b")["workspace_id"] != fakeWorkspaceID {
		t.Error("organization b lost its workspace")
	}
	if n := r.count(`SELECT count(*) FROM organization_audit_events WHERE organization_id = $1 AND action = 'set'`, r.orgs["lin-a"]); n != 0 {
		t.Errorf("%d audit rows for the refused claim, want 0", n)
	}
	// A different workspace is fine.
	r.lin.workspaceID, r.lin.urlKey = "1b5c3c1e-1111-4222-8333-944455556666", "other"
	state = r.start("lin-a", adminA)
	if code, err := r.callback("lin-a", adminA, state, fakeLinearCode); err != nil || code != LinearInstalled {
		t.Fatalf("org a with its own workspace = %q, %v", code, err)
	}
}

func TestLinearInstallOutcomes(t *testing.T) {
	t.Parallel()
	r := newLinInstallRig(t)
	// Declined at Linear: nothing is exchanged.
	state := r.start("lin-a", adminA)
	out, err := r.api.Callback(r.ctx("lin-a", adminA), &LinearCallbackInput{State: state, Error: "access_denied"})
	if err != nil || !strings.HasSuffix(out.Location, "?linear="+LinearDenied) {
		t.Fatalf("denied = %+v, %v", out, err)
	}
	// A code Linear refuses.
	state = r.start("lin-a", adminA)
	if code, err := r.callback("lin-a", adminA, state, "bad-code"); err != nil || code != LinearRefused {
		t.Fatalf("bad code = %q, %v", code, err)
	}
	// A workspace answer that is not usable.
	r.lin.urlKey = "../../evil"
	state = r.start("lin-a", adminA)
	if code, err := r.callback("lin-a", adminA, state, fakeLinearCode); err != nil || code != LinearWorkspaceInvalid {
		t.Fatalf("bad workspace = %q, %v", code, err)
	}
	if _, ok := r.row("lin-a"); ok {
		t.Error("a failed install stored a row")
	}
}

// A reinstall keeps the row's id, enabled flag and stage overrides, replaces
// the grant and clears needs_reconnect.
func TestLinearReinstallKeepsTheRow(t *testing.T) {
	t.Parallel()
	r := newLinInstallRig(t)
	rowID, _ := newUUID()
	if err := r.exec(`INSERT INTO organization_integrations (id, organization_id, kind, enabled, config, updated_by) VALUES ($1, $2, 'linear', false, '{"workspace_id":"`+fakeWorkspaceID+`","needs_reconnect":true,"stage_overrides":{"QA":"in_review"}}'::jsonb, 'u')`, rowID, r.orgs["lin-a"]); err != nil {
		t.Fatal(err)
	}
	state := r.start("lin-a", adminA)
	if code, err := r.callback("lin-a", adminA, state, fakeLinearCode); err != nil || code != LinearInstalled {
		t.Fatalf("reinstall = %q, %v", code, err)
	}
	row, _ := r.row("lin-a")
	cfg := r.cfg("lin-a")
	if row.ID != rowID || row.Enabled || cfg["needs_reconnect"] != nil || cfg["stage_overrides"] == nil {
		t.Errorf("row after reinstall = %+v cfg %v", row, cfg)
	}
	if _, ok, err := openLinearTokens(r.box, row); err != nil || !ok {
		t.Errorf("grant after reinstall: %v %v", ok, err)
	}
}

func TestLinearTokensRefresh(t *testing.T) {
	t.Parallel()
	r := newLinInstallRig(t)
	state := r.start("lin-a", adminA)
	if code, err := r.callback("lin-a", adminA, state, fakeLinearCode); err != nil || code != LinearInstalled {
		t.Fatalf("install = %q, %v", code, err)
	}
	ctx := context.Background()
	// Fresh: no Linear call.
	if tok, err := r.tokens.AccessToken(ctx, r.orgs["lin-a"]); err != nil || tok != fakeLinearAccess+"-1" {
		t.Fatalf("fresh token = %q, %v", tok, err)
	}
	if n := r.lin.count("/oauth/token"); n != 1 {
		t.Fatalf("%d token calls, want 1", n)
	}
	// Near expiry: refreshed, rotated and sealed.
	r.now = r.now.Add(24 * time.Hour)
	if tok, err := r.tokens.AccessToken(ctx, r.orgs["lin-a"]); err != nil || tok != fakeLinearAccess+"-2" {
		t.Fatalf("refreshed token = %q, %v", tok, err)
	}
	if f := r.lin.forms[1]; f.Get("grant_type") != "refresh_token" || f.Get("refresh_token") != fakeLinearRefresh+"-1" {
		t.Errorf("refresh form = %v", f)
	}
	row, _ := r.row("lin-a")
	if tok, _, _ := openLinearTokens(r.box, row); tok.Refresh() != fakeLinearRefresh+"-2" || !tok.AccessExpiresAt.Equal(r.now.Add(86399*time.Second)) {
		t.Errorf("stored after refresh = %v / %v", tok.Refresh(), tok.AccessExpiresAt)
	}
	// Linear refuses the refresh: the grant is dropped and needs_reconnect set.
	r.now = r.now.Add(24 * time.Hour)
	r.lin.refuse = true
	if _, err := r.tokens.AccessToken(ctx, r.orgs["lin-a"]); !errors.Is(err, ErrLinearReconnect) {
		t.Fatalf("refused refresh = %v, want ErrLinearReconnect", err)
	}
	row, _ = r.row("lin-a")
	if len(row.SecretsCiphertext) != 0 || r.cfg("lin-a")["needs_reconnect"] != true || r.cfg("lin-a")["workspace_id"] != fakeWorkspaceID {
		t.Errorf("row after a refused refresh = %+v cfg %v", row, r.cfg("lin-a"))
	}
	if _, err := r.tokens.AccessToken(ctx, r.orgs["lin-a"]); !errors.Is(err, ErrLinearReconnect) {
		t.Errorf("again = %v", err)
	}
	// An organization that never connected.
	if _, err := r.tokens.AccessToken(ctx, r.orgs["lin-b"]); !errors.Is(err, ErrLinearNotConnected) {
		t.Errorf("unconnected = %v", err)
	}
}

// A refresh token past Linear's 30 days is not sent: the integration needs
// reconnecting.
func TestLinearTokensExpiredRefreshToken(t *testing.T) {
	t.Parallel()
	r := newLinInstallRig(t)
	state := r.start("lin-a", adminA)
	if code, err := r.callback("lin-a", adminA, state, fakeLinearCode); err != nil || code != LinearInstalled {
		t.Fatalf("install = %q, %v", code, err)
	}
	r.now = r.now.Add(31 * 24 * time.Hour)
	if _, err := r.tokens.AccessToken(context.Background(), r.orgs["lin-a"]); !errors.Is(err, ErrLinearReconnect) {
		t.Fatalf("expired refresh token = %v", err)
	}
	if n := r.lin.count("/oauth/token"); n != 1 {
		t.Errorf("%d token calls, want only the install's", n)
	}
}

func TestLinearInstallStartNeedsTheAppAndAddress(t *testing.T) {
	t.Parallel()
	r := newLinInstallRig(t)
	r.api.app = fakeLinearApp{ok: false}
	_, err := r.api.Start(r.ctx("lin-a", adminA), &LinearInstallInput{OrgID: uuidString(r.orgs["lin-a"])})
	wantError(t, err, http.StatusConflict, "no app")
	r.api.app = fakeLinearApp{ok: true}
	r.api.publicURL = "http://huddle.example"
	_, err = r.api.Start(r.ctx("lin-a", adminA), &LinearInstallInput{OrgID: uuidString(r.orgs["lin-a"])})
	wantError(t, err, http.StatusConflict, "http public address")
}
