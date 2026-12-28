package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/mcpclient"
)

// Custom headers at the organization and install tiers (IMM-3624): secret
// values sealed per header, write-only. The former auth_kind header
// (IMM-2744) is no longer written; its proxy path and the start-up move to
// a header are tested below.

const hdrSecretValue = "Bearer s3cr3t-value-0123456789"

func hdrBody(extra string) string {
	return `{"name":"wiki","url":"https://api.example.com/mcp","auth_kind":"none","headers":[` +
		`{"name":"X-Api-Key","value":"` + hdrSecretValue + `","secret":true},{"name":"X-Tenant","value":"acme"}]` + extra + `}`
}

type tierCase struct{ tier, base string }

func (rig *tieredRig) tiers() []tierCase {
	return []tierCase{{MCPTierOrganization, rig.orgPath(rig.orgA, "")}, {MCPTierInstall, AdminMCPServersPath}}
}

func (rig *tieredRig) onlyRow() sqlc.ProjectMcpServer {
	rig.t.Helper()
	if len(rig.store.rows) != 1 {
		rig.t.Fatalf("%d rows, want 1", len(rig.store.rows))
	}
	return rig.store.rows[0]
}

// hdr is the stored header of that name, and whether there is one.
func (rig *tieredRig) hdr(id pgtype.UUID, name string) (sqlc.McpServerHeader, bool) {
	for _, h := range rig.store.hdrs[id] {
		if h.Name == name {
			return h, true
		}
	}
	return sqlc.McpServerHeader{}, false
}

// open is the sealed value of the header name, as the proxy opens it.
func (rig *tieredRig) open(id pgtype.UUID, name string) string {
	rig.t.Helper()
	h, ok := rig.hdr(id, name)
	if !ok || h.ValueCiphertext == nil {
		rig.t.Fatalf("no sealed header %s on %s", name, uuidString(id))
	}
	plain, err := rig.box.Open(h.ValueCiphertext, mcpHeaderAAD(id, name))
	if err != nil {
		rig.t.Fatalf("open: %v", err)
	}
	return string(plain)
}

// Round trip: a create seals the secret value, never returns it, and the same
// value comes back out of the sealed row (what the proxy reads).
func TestTieredHeaderCreateSealsAndNeverReturns(t *testing.T) {
	for i, tier := range []string{MCPTierOrganization, MCPTierInstall} {
		t.Run(tier, func(t *testing.T) {
			rig := newTieredRig(t)
			base := rig.tiers()[i].base
			rec := rig.do(http.MethodPost, base, hdrBody(""))
			if rec.Code != http.StatusCreated {
				t.Fatalf("create %d %s", rec.Code, rec.Body)
			}
			row := rig.onlyRow()
			s := decodeServer(t, rec.Body.String())
			if s.AuthKind != "none" || s.HeaderName != "" || s.HeaderValueSet || s.Status != MCPStatusConnected {
				t.Errorf("server = %+v", s)
			}
			want := []MCPHeader{{Name: "X-Api-Key", Secret: true}, {Name: "X-Tenant", Value: "acme"}}
			if len(s.Headers) != 2 || s.Headers[0] != want[0] || s.Headers[1] != want[1] {
				t.Errorf("headers = %+v, want %+v", s.Headers, want)
			}
			if got := rig.open(row.ID, "X-Api-Key"); got != hdrSecretValue {
				t.Errorf("sealed value opens to %q", got)
			}
			h, _ := rig.hdr(row.ID, "X-Api-Key")
			if bytes.Contains(h.ValueCiphertext, []byte("s3cr3t")) || h.PlainValue.Valid || h.SecretName.Valid {
				t.Errorf("the stored secret header is not sealed alone: %+v", h)
			}
			// No route returns it: the create's answer, the get, the list.
			for _, r := range []*httptest.ResponseRecorder{rec, rig.do(http.MethodGet, base+"/"+uuidString(row.ID), ""), rig.do(http.MethodGet, base, "")} {
				if strings.Contains(r.Body.String(), "s3cr3t") {
					t.Errorf("a response carries the secret: %s", r.Body)
				}
				if !strings.Contains(r.Body.String(), `"X-Tenant","secret":false,"value":"acme"`) {
					t.Errorf("a response lacks the plain header: %s", r.Body)
				}
			}
			for _, e := range rig.store.orgAudit {
				if strings.Contains(e.Subject, "s3cr3t") {
					t.Error("audit subject carries the secret")
				}
			}
		})
	}
}

func TestTieredHeaderCreateRefusals(t *testing.T) {
	rig := newTieredRig(t)
	const head = `{"name":"wiki","url":"https://api.example.com/mcp",`
	hs := func(auth, list string) string { return head + `"auth_kind":"` + auth + `","headers":[` + list + `]}` }
	var eleven []string
	for i := 0; i < 11; i++ {
		eleven = append(eleven, fmt.Sprintf(`{"name":"X-H%d","value":"v"}`, i))
	}
	for _, base := range []string{rig.orgPath(rig.orgA, ""), AdminMCPServersPath} {
		for name, body := range map[string]string{
			"auth_kind header":        head + `"auth_kind":"header","header_name":"X-Key","header_value":"v"}`,
			"bad header name":         hs("none", `{"name":"X Key","value":"v"}`),
			"reserved header":         hs("none", `{"name":"Host","value":"v"}`),
			"authorization and oauth": hs("oauth", `{"name":"Authorization","value":"v","secret":true}`),
			"listed twice":            hs("none", `{"name":"X-Key","value":"v"},{"name":"x-key","value":"w"}`),
			"secret with no value":    hs("none", `{"name":"X-Key","secret":true}`),
			"plain with no value":     hs("none", `{"name":"X-Key"}`),
			"line break":              hs("none", `{"name":"X-Key","value":"a\nb","secret":true}`),
			"control character":       hs("none", `{"name":"X-Key","value":"a\u0001b"}`),
			"a project secret's name": hs("none", `{"name":"X-Key","secret":true,"secret_name":"API_KEY"}`),
			"too many":                hs("none", strings.Join(eleven, ",")),
			"too long":                hs("none", `{"name":"X-Key","value":"`+strings.Repeat("x", maxSecretValue+1)+`","secret":true}`),
		} {
			if rec := rig.do(http.MethodPost, base, body); rec.Code != http.StatusUnprocessableEntity {
				t.Errorf("%s at %s: %d %s, want 422", name, base, rec.Code, rec.Body)
			} else if strings.Contains(rec.Body.String(), "a\\nb") {
				t.Errorf("%s: the refusal quotes the value: %s", name, rec.Body)
			}
		}
	}
	if len(rig.store.rows) != 0 || len(rig.store.hdrs) != 0 {
		t.Errorf("a refused create left %d rows and %d header lists", len(rig.store.rows), len(rig.store.hdrs))
	}
}

// With no credentials key a secret header is refused, not stored in the clear.
func TestTieredHeaderNeedsTheCredentialsKey(t *testing.T) {
	rig := newTieredRig(t)
	rig.api.box = nil
	for _, base := range []string{rig.orgPath(rig.orgA, ""), AdminMCPServersPath} {
		if rec := rig.do(http.MethodPost, base, hdrBody("")); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("create at %s without a key: %d %s, want 503", base, rec.Code, rec.Body)
		}
	}
	if len(rig.store.rows) != 0 || len(rig.store.hdrs) != 0 {
		t.Error("a create without a key left a row")
	}
	// A plain header needs no key.
	if rec := rig.do(http.MethodPost, AdminMCPServersPath, `{"name":"wiki","url":"https://api.example.com/mcp","headers":[{"name":"X-Tenant","value":"acme"}]}`); rec.Code != http.StatusCreated {
		t.Errorf("a plain header without a key: %d %s", rec.Code, rec.Body)
	}
	id := rig.onlyRow().ID
	if rec := rig.do(http.MethodPatch, AdminMCPServersPath+"/"+uuidString(id), `{"headers":[{"name":"X-Key","value":"v","secret":true}]}`); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("patch to a secret header without a key: %d, want 503", rec.Code)
	}
	if h, _ := rig.hdr(id, "X-Tenant"); h.PlainValue.String != "acme" {
		t.Error("a refused patch changed the headers")
	}
}

func TestTieredHeaderPatch(t *testing.T) {
	for i, tc := range newTieredRig(t).tiers() {
		t.Run(tc.tier, func(t *testing.T) {
			rig := newTieredRig(t)
			base := rig.tiers()[i].base
			if rec := rig.do(http.MethodPost, base, hdrBody("")); rec.Code != http.StatusCreated {
				t.Fatalf("create %d %s", rec.Code, rec.Body)
			}
			id := rig.onlyRow().ID
			path := base + "/" + uuidString(id)
			patch := func(body string, want int) {
				t.Helper()
				if rec := rig.do(http.MethodPatch, path, body); rec.Code != want {
					t.Fatalf("patch %s: %d %s, want %d", body, rec.Code, rec.Body, want)
				}
			}
			sealed := func() string { h, _ := rig.hdr(id, "X-Api-Key"); return string(h.ValueCiphertext) }
			before := sealed()
			// A patch that does not name headers keeps them.
			patch(`{"enabled":false}`, 200)
			if sealed() != before || len(rig.store.hdrs[id]) != 2 {
				t.Error("an unrelated patch changed the headers")
			}
			// A secret header sent with no value keeps its value; with one, rotates it.
			patch(`{"headers":[{"name":"X-Api-Key","secret":true},{"name":"X-Tenant","value":"beta"}]}`, 200)
			if sealed() != before || rig.open(id, "X-Api-Key") != hdrSecretValue {
				t.Error("a kept secret changed")
			}
			if h, _ := rig.hdr(id, "X-Tenant"); h.PlainValue.String != "beta" {
				t.Error("the plain value did not change")
			}
			patch(`{"headers":[{"name":"X-Api-Key","value":"v2","secret":true}]}`, 200)
			if rig.open(id, "X-Api-Key") != "v2" || len(rig.store.hdrs[id]) != 1 {
				t.Errorf("rotate: %+v", rig.store.hdrs[id])
			}
			// A new url with the secret sent again but no value is refused (a
			// credential is never sent to an address it was not set for).
			patch(`{"url":"https://mcp.example.org/mcp","headers":[{"name":"X-Api-Key","secret":true}]}`, 422)
			if rig.onlyRow().Url != "https://api.example.com/mcp" || rig.open(id, "X-Api-Key") != "v2" {
				t.Error("a refused re-point changed the server")
			}
			patch(`{"url":"https://mcp.example.org/mcp","headers":[{"name":"X-Api-Key","value":"v3","secret":true},{"name":"X-Tenant","value":"t"}]}`, 200)
			if rig.open(id, "X-Api-Key") != "v3" || rig.onlyRow().Url != "https://mcp.example.org/mcp" {
				t.Error("the re-point did not carry the new value")
			}
			// A new url with no headers drops the secret ones and keeps the plain ones.
			patch(`{"url":"https://api.example.com/mcp"}`, 200)
			if _, ok := rig.hdr(id, "X-Api-Key"); ok {
				t.Error("a move kept a sealed value")
			}
			if h, ok := rig.hdr(id, "X-Tenant"); !ok || h.PlainValue.String != "t" {
				t.Error("a move dropped a plain header")
			}
			// Authorization does not mix with oauth, on the headers or the kind.
			patch(`{"auth_kind":"none","headers":[{"name":"Authorization","value":"Bearer x","secret":true}]}`, 200)
			patch(`{"auth_kind":"oauth"}`, 422)
			patch(`{"headers":[]}`, 200)
			if len(rig.store.hdrs[id]) != 0 {
				t.Error("an empty list left headers")
			}
		})
	}
}

// Deleting the server drops its headers.
func TestTieredHeaderDeleteDropsTheHeaders(t *testing.T) {
	for _, base := range []func(*tieredRig) string{func(r *tieredRig) string { return r.orgPath(r.orgA, "") }, func(*tieredRig) string { return AdminMCPServersPath }} {
		rig := newTieredRig(t)
		b := base(rig)
		if rec := rig.do(http.MethodPost, b, hdrBody("")); rec.Code != http.StatusCreated {
			t.Fatalf("create %d %s", rec.Code, rec.Body)
		}
		id := rig.onlyRow().ID
		if rec := rig.do(http.MethodDelete, b+"/"+uuidString(id), ""); rec.Code >= 300 {
			t.Fatalf("delete %d", rec.Code)
		}
		// The real table cascades; the fake has no foreign key, so the rows
		// are not checked here, only that the server is gone.
		if len(rig.store.rows) != 0 {
			t.Error("the server is still there")
		}
	}
}

// Writing a secret header needs the tier's own permission: Create to
// register a server with one, Patch to set or rotate it.
func TestTieredHeaderWritesNeedTheTiersPermission(t *testing.T) {
	rig := newTieredRig(t)
	type tier struct {
		base                    string
		read, create, patch, di Permission
	}
	const set = `{"auth_kind":"none","headers":[{"name":"X-Key","value":"v","secret":true}]}`
	for _, tr := range []tier{
		{rig.orgPath(rig.orgA, ""), orgMCPRead, orgMCPCreate, orgMCPPatch, orgMCPDelete},
		{AdminMCPServersPath, instMCPRead, instMCPCreate, instMCPPatch, instMCPDelete},
	} {
		rig.store.rows, rig.store.hdrs = nil, memHeaderRows{}
		if rec := rig.do(http.MethodPost, tr.base, tierBody); rec.Code != http.StatusCreated {
			t.Fatalf("seed %d", rec.Code)
		}
		id := uuidString(rig.onlyRow().ID)
		grant := func(ps ...Permission) { rig.authz.setScoped(rig.grants(uuidString(rig.orgA), ps...)) }

		grant(tr.read, tr.patch, tr.di) // no Create
		if rec := rig.do(http.MethodPost, tr.base, hdrBody("")); rec.Code != http.StatusForbidden {
			t.Errorf("create without Create: %d", rec.Code)
		}
		grant(tr.read, tr.create, tr.di) // no Patch
		if rec := rig.do(http.MethodPatch, tr.base+"/"+id, set); rec.Code != http.StatusForbidden {
			t.Errorf("patch without Patch: %d", rec.Code)
		}
		grant(tr.read) // Read only
		if rec := rig.do(http.MethodPatch, tr.base+"/"+id, set); rec.Code != http.StatusForbidden {
			t.Errorf("patch with Read only: %d", rec.Code)
		}
		if len(rig.store.hdrs) != 0 || rig.onlyRow().AuthKind != "oauth" {
			t.Error("a refused write stored a header")
		}
		grant(tr.patch) // Patch alone suffices to set one
		if rec := rig.do(http.MethodPatch, tr.base+"/"+id, set); rec.Code != http.StatusOK {
			t.Errorf("patch with Patch: %d %s", rec.Code, rec.Body)
		}
		rig.grantAll()
	}
	rig.authz.setScoped(rig.grants(uuidString(rig.orgB), orgMCPRead, orgMCPCreate, orgMCPPatch))
	if rec := rig.do(http.MethodPost, rig.orgPath(rig.orgA, ""), hdrBody("")); rec.Code != http.StatusForbidden {
		t.Errorf("another organization's grant: %d", rec.Code)
	}
}

// ---- the proxy ----

type fakeTierHeaderQueries struct {
	rows map[pgtype.UUID][]byte
	err  error
}

func (f fakeTierHeaderQueries) GetMCPServerHeaderSecret(_ context.Context, id pgtype.UUID) ([]byte, error) {
	if f.err != nil {
		return nil, f.err
	}
	ct, ok := f.rows[id]
	if !ok {
		return nil, pgx.ErrNoRows
	}
	return ct, nil
}

// The proxy opens an organization or install server's own sealed credential,
// per call, and never the session's project's secret of the same name.
func TestMCPStoreReadsTheTierHeaderCredential(t *testing.T) {
	rig := newTieredRig(t)
	s, q := tieredStore(t)
	rows := map[pgtype.UUID][]byte{}
	for _, name := range []string{"a", "b", "c"} {
		r := q.rows[name]
		r.AuthKind = "header"
		r.HeaderName = pgtype.Text{String: "X-Key", Valid: true}
		r.HeaderSecretName = pgtype.Text{String: "K", Valid: true}
		if name != "a" {
			r.HeaderSecretName = pgtype.Text{}
			ct, err := sealMCPTierHeader(rig.box, r.ID, "tier-"+name)
			if err != nil {
				t.Fatal(err)
			}
			rows[r.ID] = ct
		}
		q.rows[name] = r
	}
	s.WithTierHeaderSecrets(NewMCPTierHeaderSecrets(fakeTierHeaderQueries{rows: rows}, rig.box))
	ctx := context.Background()
	for _, name := range []string{"b", "c"} {
		cfg, _, _ := s.MCPServer(ctx, testProject, name)
		h, err := cfg.Credentials.Headers(ctx, false)
		if err != nil || h.Get("X-Key") != "tier-"+name {
			t.Errorf("%s: %v, %v", name, h, err)
		}
	}
	// The project tier is unchanged: its project secret, whatever the tier store holds.
	a, _, _ := s.MCPServer(ctx, testProject, "a")
	if h, err := a.Credentials.Headers(ctx, false); err != nil || h.Get("X-Key") != "v" {
		t.Errorf("project server: %v, %v", h, err)
	}
	// A ciphertext moved to another server does not open (ErrNeedsAuth, as an
	// unopenable project secret is), and a missing one is credential missing.
	b, c := q.rows["b"].ID, q.rows["c"].ID
	rows[b], rows[c] = rows[c], rows[b]
	cfg, _, _ := s.MCPServer(ctx, testProject, "b")
	if _, err := cfg.Credentials.Headers(ctx, false); !errors.Is(err, mcpclient.ErrNeedsAuth) {
		t.Errorf("a moved ciphertext: %v, want needs auth", err)
	}
	delete(rows, b)
	cfg, _, _ = s.MCPServer(ctx, testProject, "b")
	if _, err := cfg.Credentials.Headers(ctx, false); !errors.Is(err, mcpclient.ErrCredentialMissing) {
		t.Errorf("no row: %v, want credential missing", err)
	}
	// A broken store or a missing key is not the value being absent, and the
	// error says nothing of the value.
	fetch := func() MCPServerConfig {
		cfg, _, _ := s.MCPServer(ctx, testProject, "c")
		return cfg
	}
	s.WithTierHeaderSecrets(NewMCPTierHeaderSecrets(fakeTierHeaderQueries{err: errors.New("db down")}, rig.box))
	cfg = fetch()
	if _, err := cfg.Credentials.Headers(ctx, false); !errors.Is(err, mcpclient.ErrNeedsAuth) {
		t.Errorf("a store error: %v", err)
	}
	s.WithTierHeaderSecrets(NewMCPTierHeaderSecrets(fakeTierHeaderQueries{rows: map[pgtype.UUID][]byte{c: {1}}}, nil))
	cfg = fetch()
	if _, err := cfg.Credentials.Headers(ctx, false); !errors.Is(err, mcpclient.ErrNeedsAuth) {
		t.Errorf("no key: %v", err)
	}
	// A line break in a stored value is refused, as for a project secret.
	ct, _ := sealMCPTierHeader(rig.box, c, "a\r\nX-Evil: 1")
	s.WithTierHeaderSecrets(NewMCPTierHeaderSecrets(fakeTierHeaderQueries{rows: map[pgtype.UUID][]byte{c: ct}}, rig.box))
	cfg = fetch()
	if _, err := cfg.Credentials.Headers(ctx, false); !errors.Is(err, mcpclient.ErrCredentialInvalid) {
		t.Errorf("a line break: %v", err)
	}
	// Nothing wired: missing, never a read of the project's secret.
	var none *MCPTierHeaderSecrets
	if _, ok, err := none.Open(ctx, c); ok || err != nil {
		t.Errorf("a nil store: %v, %v", ok, err)
	}
}

// ---- the start-up move of auth_kind header (IMM-3624) ----

// memLegacyTx is the migration's transaction over a fake: servers still on
// auth_kind header with their sealed credential.
type memLegacyTx struct {
	legacy  []sqlc.ListLegacyTierHeaderServersRow
	hdrs    memHeaderRows
	cleared map[pgtype.UUID]bool
	dropped map[pgtype.UUID]bool
}

func (m *memLegacyTx) ListLegacyTierHeaderServers(context.Context) ([]sqlc.ListLegacyTierHeaderServersRow, error) {
	var out []sqlc.ListLegacyTierHeaderServersRow
	for _, r := range m.legacy {
		if !m.cleared[r.ID] {
			out = append(out, r)
		}
	}
	return out, nil
}

func (m *memLegacyTx) ListMCPServerHeaders(_ context.Context, id pgtype.UUID) ([]sqlc.McpServerHeader, error) {
	return m.hdrs.list(id), nil
}

func (m *memLegacyTx) InsertMCPServerHeader(_ context.Context, a sqlc.InsertMCPServerHeaderParams) error {
	m.hdrs.insert(a)
	return nil
}

func (m *memLegacyTx) ClearLegacyMCPHeaderAuth(_ context.Context, id pgtype.UUID) (int64, error) {
	m.cleared[id] = true
	return 1, nil
}

func (m *memLegacyTx) DeleteMCPServerHeaderSecret(_ context.Context, id pgtype.UUID) (int64, error) {
	m.dropped[id] = true
	return 1, nil
}

// An organization or install server on auth_kind header moves to one secret
// header of the same name, sealed under the header's binding, and the proxy
// then sends the same header with the same value. A credential that does not
// open, or a server with no room, is left as it is. A second run moves nothing.
func TestMigrateMCPTierHeadersMovesTheCredential(t *testing.T) {
	rig := newTieredRig(t)
	ids := []pgtype.UUID{{Bytes: [16]byte{1}, Valid: true}, {Bytes: [16]byte{2}, Valid: true}, {Bytes: [16]byte{3}, Valid: true}}
	m := &memLegacyTx{hdrs: memHeaderRows{}, cleared: map[pgtype.UUID]bool{}, dropped: map[pgtype.UUID]bool{}}
	for i, id := range ids {
		ct, err := sealMCPTierHeader(rig.box, id, "legacy-value")
		if err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			ct = []byte("not a sealed value")
		}
		m.legacy = append(m.legacy, sqlc.ListLegacyTierHeaderServersRow{ID: id, HeaderName: pgtype.Text{String: "X-Api-Key", Valid: true}, UpdatedBy: "u", ValueCiphertext: ct})
	}
	// The third server already has a header of that name: no room.
	m.hdrs[ids[2]] = []sqlc.McpServerHeader{{ServerID: ids[2], Name: "x-api-key", PlainValue: pgtype.Text{String: "p", Valid: true}}}
	var logs bytes.Buffer
	log := zap.New(zapcore.NewCore(zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()), zapcore.AddSync(&logs), zap.DebugLevel))
	n, err := migrateMCPTierHeaders(context.Background(), m, rig.box, log)
	if err != nil || n != 1 {
		t.Fatalf("moved %d, %v; want 1", n, err)
	}
	if !m.cleared[ids[0]] || !m.dropped[ids[0]] || m.cleared[ids[1]] || m.cleared[ids[2]] {
		t.Errorf("cleared %v dropped %v", m.cleared, m.dropped)
	}
	rows := m.hdrs[ids[0]]
	if len(rows) != 1 || rows[0].Name != "X-Api-Key" || rows[0].PlainValue.Valid || rows[0].SecretName.Valid {
		t.Fatalf("headers = %+v", rows)
	}
	if _, err := rig.box.Open(rows[0].ValueCiphertext, mcpTierHeaderAAD(ids[0])); err == nil {
		t.Error("the value is still sealed under the old binding")
	}
	// What the proxy sends for the migrated server.
	c := &mcpCustomHeaderCredentials{rows: rows, server: ids[0], box: rig.box}
	h, err := c.Headers(context.Background(), false)
	if err != nil || h.Get("X-Api-Key") != "legacy-value" {
		t.Errorf("proxy sends %v, %v", h, err)
	}
	if strings.Contains(logs.String(), "legacy-value") {
		t.Errorf("the log carries a value: %s", logs.String())
	}
	if n, err := migrateMCPTierHeaders(context.Background(), m, rig.box, log); err != nil || n != 0 {
		t.Errorf("second run moved %d, %v", n, err)
	}
	// No key, no work.
	if n, err := MigrateMCPTierHeaders(context.Background(), nil, nil, nil); n != 0 || err != nil {
		t.Errorf("no pool: %d, %v", n, err)
	}
}
