package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// The install's shared OAuth clients (IMM-3671) over the OAuth rig: the
// global Admin registers one for the fake host's url, and a user's own server
// there signs in through it, storing only the user's tokens.

const oauthSharedSecret = "SHARED-CLIENT-SECRET-7c90a1"

// sharedClientFake is mcpSharedClientDB in memory, over the rig's OAuth rows
// (the cascade and the sign-out read and write them).
type sharedClientFake struct {
	mu   sync.Mutex
	db   *oauthDBFake
	rows map[pgtype.UUID]sqlc.McpSharedOauthClient
}

func newSharedClientFake(db *oauthDBFake) *sharedClientFake {
	return &sharedClientFake{db: db, rows: map[pgtype.UUID]sqlc.McpSharedOauthClient{}}
}

func (f *sharedClientFake) tx(ctx context.Context, fn func(mcpSharedClientDB) error) error {
	return fn(f)
}

func (f *sharedClientFake) validURL(_ context.Context, raw string) error {
	if !strings.HasPrefix(raw, "http") {
		return errMCPURL("the url must be http or https")
	}
	return nil
}

func (f *sharedClientFake) ListMCPSharedOAuthClients(context.Context) ([]sqlc.McpSharedOauthClient, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []sqlc.McpSharedOauthClient{}
	for _, r := range f.rows {
		out = append(out, r)
	}
	return out, nil
}

func (f *sharedClientFake) GetMCPSharedOAuthClient(_ context.Context, id pgtype.UUID) (sqlc.McpSharedOauthClient, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.rows[id]
	if !ok {
		return r, pgx.ErrNoRows
	}
	return r, nil
}

func (f *sharedClientFake) LockMCPSharedOAuthClient(ctx context.Context, id pgtype.UUID) (sqlc.McpSharedOauthClient, error) {
	return f.GetMCPSharedOAuthClient(ctx, id)
}

func (f *sharedClientFake) clash(id pgtype.UUID, name, url string) bool {
	for _, r := range f.rows {
		if r.ID != id && (r.Name == name || r.ServerUrl == url) {
			return true
		}
	}
	return false
}

func (f *sharedClientFake) InsertMCPSharedOAuthClient(_ context.Context, a sqlc.InsertMCPSharedOAuthClientParams) (sqlc.McpSharedOauthClient, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.clash(a.ID, a.Name, a.ServerUrl) {
		return sqlc.McpSharedOauthClient{}, &pgconn.PgError{Code: "23505"}
	}
	r := sqlc.McpSharedOauthClient{ID: a.ID, Name: a.Name, ServerUrl: a.ServerUrl, Issuer: a.Issuer, ClientID: a.ClientID,
		ClientSecretCiphertext: a.ClientSecretCiphertext, Scope: a.Scope, CreatedBy: a.CreatedBy, UpdatedBy: a.CreatedBy}
	f.rows[a.ID] = r
	return r, nil
}

func (f *sharedClientFake) UpdateMCPSharedOAuthClient(_ context.Context, a sqlc.UpdateMCPSharedOAuthClientParams) (sqlc.McpSharedOauthClient, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.rows[a.ID]
	if !ok {
		return r, pgx.ErrNoRows
	}
	if f.clash(a.ID, a.Name, a.ServerUrl) {
		return r, &pgconn.PgError{Code: "23505"}
	}
	r.Name, r.ServerUrl, r.Issuer, r.ClientID, r.ClientSecretCiphertext, r.Scope, r.UpdatedBy = a.Name, a.ServerUrl, a.Issuer, a.ClientID, a.ClientSecretCiphertext, a.Scope, a.UpdatedBy
	f.rows[a.ID] = r
	return r, nil
}

func (f *sharedClientFake) DeleteMCPSharedOAuthClient(ctx context.Context, id pgtype.UUID) (int64, error) {
	f.mu.Lock()
	_, ok := f.rows[id]
	delete(f.rows, id)
	f.mu.Unlock()
	if !ok {
		return 0, nil
	}
	f.DeleteMCPSharedOAuthClientConnections(ctx, id) // ON DELETE CASCADE
	return 1, nil
}

func (f *sharedClientFake) SignOutMCPSharedOAuthClientServers(_ context.Context, a sqlc.SignOutMCPSharedOAuthClientServersParams) (int64, error) {
	f.db.omu.Lock()
	ids := map[pgtype.UUID]bool{}
	for id, o := range f.db.rows {
		if o.SharedClientID == a.SharedClientID {
			ids[id] = true
		}
	}
	f.db.omu.Unlock()
	f.db.mu.Lock()
	defer f.db.mu.Unlock()
	var n int64
	for i := range f.db.memMCPStore.rows {
		if r := &f.db.memMCPStore.rows[i]; ids[r.ID] {
			r.Status, r.StatusDetail = MCPStatusNeedsAuth, a.StatusDetail
			n++
		}
	}
	return n, nil
}

func (f *sharedClientFake) DeleteMCPSharedOAuthClientConnections(_ context.Context, id pgtype.UUID) (int64, error) {
	f.db.omu.Lock()
	defer f.db.omu.Unlock()
	var n int64
	for sid, o := range f.db.rows {
		if o.SharedClientID == id {
			delete(f.db.rows, sid)
			n++
		}
	}
	return n, nil
}

// newPersonalSharedRig is the OAuth rig with its one server the caller's own
// (personal tier), a host with no dynamic registration, and the caller a
// global Admin of the shared clients.
func newPersonalSharedRig(t *testing.T) *oauthRig {
	t.Helper()
	r := newOAuthRig(t, "oauth")
	r.tier = MCPTierPersonal
	r.db.memMCPStore.mu.Lock()
	row := &r.db.memMCPStore.rows[0]
	row.ProjectID, row.Name, row.OwnerUserID = pgtype.UUID{}, "my_gmail", ownerText(testSub)
	r.db.memMCPStore.mu.Unlock()
	r.host.dynamic = false
	r.host.registry["shared-id"] = true
	r.authz.setScoped(scopedGrant("", instMCPRead, instMCPCreate, instMCPPatch, instMCPDelete))
	return r
}

type sharedOut struct {
	Client    MCPSharedClient `json:"client"`
	SignedOut int64           `json:"signed_out"`
}

func (r *oauthRig) sharedDo(method, path, body string, want int) sharedOut {
	r.t.Helper()
	rec := r.do(method, path, body, testSessionID)
	if rec.Code != want {
		r.t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body)
	}
	var out sharedOut
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return out
}

func (r *oauthRig) createShared(extra string) MCPSharedClient {
	r.t.Helper()
	body := `{"name":"Gmail","server_url":"` + r.host.URL + `/mcp","client_id":"shared-id","client_secret":"` + oauthSharedSecret + `","scope":"mcp:read mcp:write"` + extra + `}`
	return r.sharedDo(http.MethodPost, AdminMCPOAuthClientsPath, body, http.StatusCreated).Client
}

func TestMCPSharedClientPersonalSignIn(t *testing.T) {
	r := newPersonalSharedRig(t)
	// Without a shared client the host needs a manual one.
	if rec := r.connect(`{}`); rec.Code != http.StatusConflict {
		t.Fatalf("connect with no client %d %s", rec.Code, rec.Body)
	}
	c := r.createShared(`,"issuer":"` + r.host.URL + `"`)
	if !c.ClientSecretSet || c.ClientID != "shared-id" || c.Issuer != r.host.URL {
		t.Fatalf("created %+v", c)
	}
	// The user signs in with no client of their own, through the shared one,
	// asking for its scope.
	if loc := r.signIn(`{}`); loc.Query().Get("mcp_result") != "connected" || loc.Path != "/account" {
		t.Fatalf("redirect %s", loc)
	}
	asked := r.host.asked[len(r.host.asked)-1]
	if asked.Get("client_id") != "shared-id" || asked.Get("scope") != "mcp:read mcp:write" {
		t.Fatalf("authorize query %v", asked)
	}
	// The user's connection holds a reference and their own tokens, never
	// the client.
	o := r.db.rows[r.srv]
	if !o.SharedClientID.Valid || o.ClientID.Valid || o.ClientSecretCiphertext != nil || o.RegistrationKind.String != "shared" || o.RefreshCiphertext == nil {
		t.Fatalf("stored connection %+v", o)
	}
	if tok, err := r.api.AccessToken(t.Context(), uuidString(r.srv)); err != nil || tok == "" {
		t.Fatalf("access token %q %v", tok, err)
	}
	// The list never returns the secret (the rig's cleanup checks every body
	// and log line for it too).
	if rec := r.do(http.MethodGet, AdminMCPOAuthClientsPath, "", testSessionID); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"client_secret_set":true`) {
		t.Fatalf("list %d %s", rec.Code, rec.Body)
	}

	// Rotating the secret keeps the connection, and a refresh works with it.
	path := strings.Replace(AdminMCPOAuthClientPath, "{clientID}", c.ID, 1)
	if out := r.sharedDo(http.MethodPatch, path, `{"client_secret":"`+oauthSharedSecret+`-2"}`, 200); out.SignedOut != 0 {
		t.Fatalf("secret rotation signed out %d", out.SignedOut)
	}
	r.expire()
	if _, err := r.api.AccessToken(t.Context(), uuidString(r.srv)); err != nil || !r.connected() {
		t.Fatalf("refresh after a secret rotation: %v", err)
	}

	// A new client id signs the user out, with the notice.
	r.host.registry["shared-id-2"] = true
	if out := r.sharedDo(http.MethodPatch, path, `{"client_id":"shared-id-2"}`, 200); out.SignedOut != 1 {
		t.Fatalf("client id change signed out %d", out.SignedOut)
	}
	if st, detail := r.db.status(r.srv); st != MCPStatusNeedsAuth || detail != MCPDetailSharedClientChanged.Text() {
		t.Fatalf("status %q %q", st, detail)
	}
	if _, ok := r.db.rows[r.srv]; ok {
		t.Fatal("the connection to the old client is still stored")
	}
	r.signIn(`{}`)
	if got := r.host.asked[len(r.host.asked)-1].Get("client_id"); got != "shared-id-2" || !r.connected() {
		t.Fatalf("reconnect used %q", got)
	}

	// Deleting the client signs the user out and drops the connection.
	if out := r.sharedDo(http.MethodDelete, path, "", 200); out.SignedOut != 1 {
		t.Fatalf("delete signed out %d", out.SignedOut)
	}
	if _, ok := r.db.rows[r.srv]; ok || r.connected() {
		t.Fatal("the connection survived the client's deletion")
	}
	if rec := r.connect(`{}`); rec.Code != http.StatusConflict {
		t.Fatalf("connect after the client went %d %s", rec.Code, rec.Body)
	}
}

// A shared client pinned to another authorization server is never used.
func TestMCPSharedClientIssuerPin(t *testing.T) {
	r := newPersonalSharedRig(t)
	r.createShared(`,"issuer":"https://accounts.google.com"`)
	if rec := r.connect(`{}`); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("connect %d %s", rec.Code, rec.Body)
	}
	if _, ok := r.db.rows[r.srv]; ok {
		t.Fatal("a refused shared client stored a connection")
	}
}

// A user's own client set by hand wins over the shared one.
func TestMCPSharedClientUserClientWins(t *testing.T) {
	r := newPersonalSharedRig(t)
	r.createShared("")
	r.host.registry["manual-id"] = true
	if rec := r.do(http.MethodPatch, r.path(ProjectMCPServerOAuthClientPath), `{"client_id":"manual-id"}`, testSessionID); rec.Code != 200 {
		t.Fatalf("set client %d %s", rec.Code, rec.Body)
	}
	r.signIn(`{}`)
	if got := r.host.asked[len(r.host.asked)-1].Get("client_id"); got != "manual-id" {
		t.Fatalf("signed in with %q", got)
	}
	if o := r.db.rows[r.srv]; o.SharedClientID.Valid {
		t.Fatal("the manual connection refers to the shared client")
	}
}

// Only personal servers use a shared client: a project's server at the same
// url registers its own.
func TestMCPSharedClientNotForProjects(t *testing.T) {
	r := newOAuthRig(t, "oauth")
	id, _ := newUUID()
	r.shared.rows[id] = sqlc.McpSharedOauthClient{ID: id, Name: "G", ServerUrl: r.host.URL + "/mcp", ClientID: "shared-id"}
	r.host.registry["shared-id"] = true
	r.signIn(`{}`)
	if got := r.host.asked[len(r.host.asked)-1].Get("client_id"); got != "dyn-1" {
		t.Fatalf("a project's server signed in with %q", got)
	}
}

func TestMCPSharedClientValidation(t *testing.T) {
	r := newPersonalSharedRig(t)
	for _, body := range []string{
		`{"name":"","server_url":"https://x.example/mcp","client_id":"a"}`,
		`{"name":"G","server_url":"ftp://x","client_id":"a"}`,
		`{"name":"G","server_url":"https://x.example/mcp","client_id":""}`,
		`{"name":"G","server_url":"https://x.example/mcp","client_id":"a","issuer":"https://a.example/?q=1"}`,
	} {
		r.sharedDo(http.MethodPost, AdminMCPOAuthClientsPath, body, http.StatusUnprocessableEntity)
	}
	r.createShared("")
	r.sharedDo(http.MethodPost, AdminMCPOAuthClientsPath, `{"name":"Other","server_url":"`+r.host.URL+`/mcp","client_id":"b"}`, http.StatusConflict)
	missing := strings.Replace(AdminMCPOAuthClientPath, "{clientID}", "00000000-0000-0000-0000-000000000001", 1)
	r.sharedDo(http.MethodDelete, missing, "", http.StatusNotFound)
	// Without the permission the routes are refused.
	r.authz.setScoped(nil)
	if rec := r.do(http.MethodGet, AdminMCPOAuthClientsPath, "", testSessionID); rec.Code != http.StatusForbidden {
		t.Fatalf("list without the permission %d", rec.Code)
	}
}

// The stored shared secret opens only for its own client.
func TestMCPSharedSecretIsBoundToItsClient(t *testing.T) {
	r := newPersonalSharedRig(t)
	c := r.createShared("")
	id, _ := parseServerID(c.ID)
	row := r.shared.rows[id]
	if strings.Contains(string(row.ClientSecretCiphertext), oauthSharedSecret) {
		t.Fatal("the secret is stored in the clear")
	}
	other, _ := newUUID()
	row.ID = other
	if _, err := openShared(r.box, row); err == nil {
		t.Fatal("the secret opened for another client")
	}
	if _, err := url.Parse(c.ServerURL); err != nil || errors.Is(err, pgx.ErrNoRows) {
		t.Fatal(err)
	}
}

// The catalogue shows a user the shared apps' name and url and nothing else
// (IMM-3678).
func TestMCPCatalogueHidesTheApp(t *testing.T) {
	r := newPersonalSharedRig(t)
	if rec := r.do(http.MethodGet, MeMCPCataloguePath, "", testSessionID); rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"entries":[]}` {
		t.Fatalf("empty catalogue %d %s", rec.Code, rec.Body)
	}
	c := r.createShared(`,"issuer":"https://accounts.google.com"`)
	rec := r.do(http.MethodGet, MeMCPCataloguePath, "", testSessionID)
	var out struct {
		Entries []map[string]any `json:"entries"`
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &out) != nil || len(out.Entries) != 1 {
		t.Fatalf("catalogue %d %s", rec.Code, rec.Body)
	}
	e := out.Entries[0]
	if len(e) != 3 || e["id"] != c.ID || e["name"] != "Gmail" || e["url"] != r.host.URL+"/mcp" {
		t.Fatalf("entry %v", e)
	}
	for _, leak := range []string{"shared-id", oauthSharedSecret, "accounts.google.com", "mcp:read"} {
		if strings.Contains(rec.Body.String(), leak) {
			t.Fatalf("the catalogue leaks %q: %s", leak, rec.Body)
		}
	}
}
