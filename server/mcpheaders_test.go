package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/mcpclient"
	"github.com/andrewmyhre/huddle/secretbox"
)

// Custom request headers of an MCP server (IMM-3623): the rules, the plan a
// write stores, that a read never carries a secret value, and that the
// proxy sends every header under its own.

func testHeaderBox(t *testing.T) *secretbox.Box {
	t.Helper()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 7)
	}
	box, err := secretbox.New(key)
	if err != nil {
		t.Fatal(err)
	}
	return box
}

func TestValidateMCPHeaders(t *testing.T) {
	ok := []MCPHeaderInput{
		{Name: "x-litellm-api-key", Value: "sk-1", Secret: true},
		{Name: "X-Tenant", Value: "acme"},
		{Name: "X-Kept", Secret: true}, // no value: a patch keeping the stored one
	}
	if err := validateMCPHeaders(ok, "oauth", false); err != nil {
		t.Fatalf("a good list was refused: %v", err)
	}
	if err := validateMCPHeaders([]MCPHeaderInput{{Name: "Authorization", Value: "Bearer x", Secret: true}}, "none", false); err != nil {
		t.Fatalf("Authorization with auth_kind none was refused: %v", err)
	}
	eleven := make([]MCPHeaderInput, 11)
	for i := range eleven {
		eleven[i] = MCPHeaderInput{Name: "X-H" + string(rune('a'+i)), Value: "v"}
	}
	for name, tc := range map[string]struct {
		in   []MCPHeaderInput
		auth string
	}{
		"too many":               {eleven, "none"},
		"bad name":               {[]MCPHeaderInput{{Name: "x api", Value: "v"}}, "none"},
		"empty name":             {[]MCPHeaderInput{{Name: "", Value: "v"}}, "none"},
		"long name":              {[]MCPHeaderInput{{Name: strings.Repeat("x", 65), Value: "v"}}, "none"},
		"host":                   {[]MCPHeaderInput{{Name: "Host", Value: "v"}}, "none"},
		"content-length":         {[]MCPHeaderInput{{Name: "content-length", Value: "1"}}, "none"},
		"connection":             {[]MCPHeaderInput{{Name: "Connection", Value: "close"}}, "none"},
		"transfer-encoding":      {[]MCPHeaderInput{{Name: "Transfer-Encoding", Value: "chunked"}}, "none"},
		"session id":             {[]MCPHeaderInput{{Name: "Mcp-Session-Id", Value: "s"}}, "none"},
		"protocol version":       {[]MCPHeaderInput{{Name: "MCP-Protocol-Version", Value: "1"}}, "none"},
		"content-type":           {[]MCPHeaderInput{{Name: "Content-Type", Value: "text/plain"}}, "none"},
		"proxy-":                 {[]MCPHeaderInput{{Name: "Proxy-Anything", Value: "v"}}, "none"},
		"authorization on oauth": {[]MCPHeaderInput{{Name: "authorization", Value: "Bearer x"}}, "oauth"},
		"twice ignoring case":    {[]MCPHeaderInput{{Name: "X-A", Value: "1"}, {Name: "x-a", Value: "2"}}, "none"},
		"empty plain value":      {[]MCPHeaderInput{{Name: "X-A"}}, "none"},
		"line break":             {[]MCPHeaderInput{{Name: "X-A", Value: "a\r\nX-Evil: 1", Secret: true}}, "none"},
	} {
		err := validateMCPHeaders(tc.in, tc.auth, false)
		var rule errMCPRule
		if !errors.As(err, &rule) {
			t.Errorf("%s: %v, want a rule refusal", name, err)
			continue
		}
		if strings.Contains(err.Error(), "Evil") {
			t.Errorf("%s: the refusal quotes the value: %v", name, err)
		}
	}
}

func TestMCPHeaderPlan(t *testing.T) {
	box := testHeaderBox(t)
	srv, _ := newUUID()
	seal := func(name, value string) ([]byte, error) { return sealMCPHeader(box, srv, name, value) }
	in := []MCPHeaderInput{{Name: "X-Key", Value: "sk-secret", Secret: true}, {Name: "X-Tenant", Value: "acme"}}
	plan, err := mcpHeaderPlan(srv, "u", in, nil, false, false, seal)
	if err != nil || len(plan) != 2 {
		t.Fatalf("plan = %+v, %v", plan, err)
	}
	if plan[0].PlainValue.Valid || plan[0].ValueCiphertext == nil || strings.Contains(string(plan[0].ValueCiphertext), "sk-secret") {
		t.Fatalf("the secret is not sealed: %+v", plan[0])
	}
	if plan[1].PlainValue.String != "acme" || plan[1].ValueCiphertext != nil || plan[1].Position != 1 {
		t.Fatalf("plain = %+v", plan[1])
	}
	// The stored rows, as a later patch finds them.
	cur := make([]sqlc.McpServerHeader, len(plan))
	for i, p := range plan {
		cur[i] = sqlc.McpServerHeader{ServerID: p.ServerID, Position: p.Position, Name: p.Name, PlainValue: p.PlainValue, ValueCiphertext: p.ValueCiphertext}
	}
	// A secret with no value keeps its sealed value, matched ignoring case.
	keep := []MCPHeaderInput{{Name: "x-key", Secret: true}}
	plan2, err := mcpHeaderPlan(srv, "u", keep, cur, false, false, seal)
	if err != nil || len(plan2) != 1 || string(plan2[0].ValueCiphertext) != string(cur[0].ValueCiphertext) {
		t.Fatalf("keep = %+v, %v", plan2, err)
	}
	// None to keep: refused.
	if _, err := mcpHeaderPlan(srv, "u", []MCPHeaderInput{{Name: "X-New", Secret: true}}, cur, false, false, seal); err == nil {
		t.Fatal("a new secret header with no value was accepted")
	}
	// A plain header turned secret has no sealed value to keep.
	if _, err := mcpHeaderPlan(srv, "u", []MCPHeaderInput{{Name: "X-Tenant", Secret: true}}, cur, false, false, seal); err == nil {
		t.Fatal("a plain header became secret with no value")
	}
	// A move refuses a kept secret the patch sent...
	if _, err := mcpHeaderPlan(srv, "u", keep, cur, true, false, seal); err == nil || !strings.Contains(err.Error(), "url changed") {
		t.Fatalf("a kept secret survived a move: %v", err)
	}
	// ...and drops the ones a patch without headers leaves, keeping the plain.
	plan3, err := mcpHeaderPlan(srv, "u", mcpHeaderInputsOf(cur), cur, true, true, seal)
	if err != nil || len(plan3) != 1 || plan3[0].Name != "X-Tenant" || plan3[0].Position != 0 {
		t.Fatalf("after a move = %+v, %v", plan3, err)
	}
	// A seal failure is the write's answer.
	boom := errors.New("no key")
	if _, err := mcpHeaderPlan(srv, "u", in, nil, false, false, func(string, string) ([]byte, error) { return nil, boom }); !errors.Is(err, boom) {
		t.Fatalf("seal failure = %v", err)
	}
}

func TestMCPHeadersOutHidesSecrets(t *testing.T) {
	box := testHeaderBox(t)
	srv, _ := newUUID()
	ct, _ := sealMCPHeader(box, srv, "X-Key", "sk-very-secret")
	rows := []sqlc.McpServerHeader{
		{ServerID: srv, Position: 0, Name: "X-Key", ValueCiphertext: ct},
		{ServerID: srv, Position: 1, Name: "X-Tenant", PlainValue: pgtype.Text{String: "acme", Valid: true}},
	}
	out := ProjectMCPServer{Headers: mcpHeadersOut(rows)}
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "sk-very-secret") || strings.Contains(string(raw), "ciphertext") {
		t.Fatalf("a read carries the secret: %s", raw)
	}
	if !strings.Contains(string(raw), `{"name":"X-Key","secret":true}`) || !strings.Contains(string(raw), `{"name":"X-Tenant","secret":false,"value":"acme"}`) {
		t.Fatalf("headers = %s", raw)
	}
}

// fakeHeaderQueries is mcp_server_headers by server.
type fakeHeaderQueries struct {
	rows map[pgtype.UUID][]sqlc.McpServerHeader
	err  error
}

func (f fakeHeaderQueries) ListMCPServerHeaders(_ context.Context, server pgtype.UUID) ([]sqlc.McpServerHeader, error) {
	return f.rows[server], f.err
}

func TestMCPStoreSendsCustomHeaders(t *testing.T) {
	box := testHeaderBox(t)
	s, q := newTestMCPStore(t)
	ctx := context.Background()
	// Its own id: the test store's rows share one.
	id, _ := newUUID()
	row := q.rows["oa"]
	row.ID = id
	q.rows["oa"] = row
	ct, _ := sealMCPHeader(box, id, "X-Litellm-Api-Key", "sk-gateway")
	rows := []sqlc.McpServerHeader{
		{ServerID: id, Position: 0, Name: "X-Litellm-Api-Key", ValueCiphertext: ct},
		{ServerID: id, Position: 1, Name: "X-Tenant", PlainValue: pgtype.Text{String: "acme", Valid: true}},
		// The sign-in's own header wins a name both send.
		{ServerID: id, Position: 2, Name: "Authorization", PlainValue: pgtype.Text{String: "Bearer mine", Valid: true}},
	}
	before, _, _ := s.MCPServer(ctx, testProject, "oa")
	s.WithServerHeaders(NewMCPServerHeaders(fakeHeaderQueries{rows: map[pgtype.UUID][]sqlc.McpServerHeader{id: rows}}, box))
	s.SetOAuth(fakeTokens{token: "oauth-tok"})
	cfg, ok, err := s.MCPServer(ctx, testProject, "oa")
	if err != nil || !ok {
		t.Fatalf("server = %v %v", ok, err)
	}
	if cfg.Fingerprint == before.Fingerprint || strings.Contains(cfg.Fingerprint, "sk-gateway") || strings.Contains(cfg.Fingerprint, "acme") {
		t.Fatalf("fingerprint = %q (before %q)", cfg.Fingerprint, before.Fingerprint)
	}
	h, err := cfg.Credentials.Headers(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if h.Get("X-Litellm-Api-Key") != "sk-gateway" || h.Get("X-Tenant") != "acme" || h.Get("Authorization") != "Bearer oauth-tok" {
		t.Fatalf("headers = %v", h)
	}

	// A plain server (auth none) with no headers still has no credentials.
	if plain, _, _ := s.MCPServer(ctx, testProject, "plain"); plain.Credentials != nil {
		t.Fatalf("a server with no headers got credentials: %+v", plain.Credentials)
	}

	// A ciphertext moved to another header does not open, and the error
	// names nothing.
	moved := append([]sqlc.McpServerHeader(nil), rows...)
	moved[0].Name = "X-Other"
	s.WithServerHeaders(NewMCPServerHeaders(fakeHeaderQueries{rows: map[pgtype.UUID][]sqlc.McpServerHeader{id: moved}}, box))
	cfg, _, _ = s.MCPServer(ctx, testProject, "oa")
	if _, err := cfg.Credentials.Headers(ctx, false); !errors.Is(err, mcpclient.ErrNeedsAuth) || strings.Contains(err.Error(), "sk-") {
		t.Fatalf("a moved ciphertext: %v", err)
	}
	// No key: credential missing.
	s.WithServerHeaders(NewMCPServerHeaders(fakeHeaderQueries{rows: map[pgtype.UUID][]sqlc.McpServerHeader{id: rows}}, nil))
	cfg, _, _ = s.MCPServer(ctx, testProject, "oa")
	if _, err := cfg.Credentials.Headers(ctx, false); !errors.Is(err, mcpclient.ErrCredentialMissing) {
		t.Fatalf("no key: %v", err)
	}
	// A read failure fails the lookup.
	s.WithServerHeaders(NewMCPServerHeaders(fakeHeaderQueries{err: errors.New("db down")}, box))
	if _, _, err := s.MCPServer(ctx, testProject, "oa"); err == nil {
		t.Fatal("a failed header read was ignored")
	}
}

type fakeTokens struct{ token string }

func (f fakeTokens) AccessToken(context.Context, string) (string, error)     { return f.token, nil }
func (f fakeTokens) Refresh(context.Context, string, string) (string, error) { return f.token, nil }

// TestMCPCustomHeadersOnTheWire: every custom header reaches the server on
// each request, and the proxy's own (Content-Type, Accept) are its own.
func TestMCPCustomHeadersOnTheWire(t *testing.T) {
	box := testHeaderBox(t)
	srv, _ := newUUID()
	ct, _ := sealMCPHeader(box, srv, "x-litellm-api-key", "sk-wire")
	creds := &mcpCustomHeaderCredentials{server: srv, box: box, rows: []sqlc.McpServerHeader{
		{Name: "x-litellm-api-key", ValueCiphertext: ct},
		{Name: "X-Tenant", PlainValue: pgtype.Text{String: "acme", Valid: true}},
	}}
	var mu sync.Mutex
	var seen []http.Header
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Header.Clone())
		mu.Unlock()
		body, _ := io.ReadAll(r.Body)
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		_ = json.Unmarshal(body, &req)
		if len(req.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result any = map[string]any{"tools": []any{}}
		if req.Method == "initialize" {
			w.Header().Set("Mcp-Session-Id", "s1")
			result = map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": "t"}}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	defer ts.Close()
	c := mcpclient.New(mcpclient.Options{CheckAddr: mcpclient.AllowAll})
	defer c.Close()
	if _, err := c.ListTools(context.Background(), mcpclient.Key{Project: "p", Server: "s"}, mcpclient.Target{URL: ts.URL, Credentials: creds}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) < 2 {
		t.Fatalf("requests = %d", len(seen))
	}
	for i, h := range seen {
		if h.Get("X-Litellm-Api-Key") != "sk-wire" || h.Get("X-Tenant") != "acme" || h.Get("Content-Type") != "application/json" {
			t.Fatalf("request %d headers = %v", i, h)
		}
	}
}

// A project server's secret header names a secret (IMM-3624): the proxy opens
// it through the session's project's secrets at each call. The same row on
// an organization server resolves nothing (credential missing), so a shared
// server never sends one project's secret, and a missing or unopenable
// secret is missing or needs auth, as the former header kind was.
func TestMCPStoreResolvesSecretReferencesForProjectServersOnly(t *testing.T) {
	s, q := tieredStore(t)
	ctx := context.Background()
	ref := func(id pgtype.UUID, secret string) []sqlc.McpServerHeader {
		return []sqlc.McpServerHeader{
			{ServerID: id, Position: 0, Name: "X-Api-Key", SecretName: pgtype.Text{String: secret, Valid: true}},
			{ServerID: id, Position: 1, Name: "X-Tenant", PlainValue: pgtype.Text{String: "acme", Valid: true}},
		}
	}
	a, b := q.rows["a"].ID, q.rows["b"].ID
	rows := map[pgtype.UUID][]sqlc.McpServerHeader{a: ref(a, "K"), b: ref(b, "K")}
	s.WithServerHeaders(NewMCPServerHeaders(fakeHeaderQueries{rows: rows}, nil))
	cfg, ok, err := s.MCPServer(ctx, testProject, "a")
	if err != nil || !ok {
		t.Fatalf("a: %v %v", ok, err)
	}
	h, err := cfg.Credentials.Headers(ctx, false)
	if err != nil || h.Get("X-Api-Key") != "v" || h.Get("X-Tenant") != "acme" {
		t.Errorf("project server sends %v, %v", h, err)
	}
	if strings.Contains(cfg.Fingerprint, "\"v\"") {
		t.Errorf("the fingerprint carries a value: %q", cfg.Fingerprint)
	}
	cfg, _, _ = s.MCPServer(ctx, testProject, "b")
	if _, err := cfg.Credentials.Headers(ctx, false); !errors.Is(err, mcpclient.ErrCredentialMissing) {
		t.Errorf("an organization server resolved a project secret: %v", err)
	}
	// A name the project does not have is missing; a store error is needs auth.
	rows[a] = ref(a, "NOPE")
	cfg, _, _ = s.MCPServer(ctx, testProject, "a")
	if _, err := cfg.Credentials.Headers(ctx, false); !errors.Is(err, mcpclient.ErrCredentialMissing) {
		t.Errorf("a missing secret: %v", err)
	}
	s.secrets = fakeSecretOpener{err: errors.New("unopenable")}
	rows[a] = ref(a, "K")
	cfg, _, _ = s.MCPServer(ctx, testProject, "a")
	if _, err := cfg.Credentials.Headers(ctx, false); !errors.Is(err, mcpclient.ErrNeedsAuth) || strings.Contains(err.Error(), "unopenable") {
		t.Errorf("an unopenable secret: %v", err)
	}
}

// A project header naming a secret reads back as its name, never a value;
// validation keeps references to project servers and values to the rest.
func TestMCPHeaderSecretReferenceRules(t *testing.T) {
	ok := []MCPHeaderInput{{Name: "X-Key", Secret: true, SecretName: "API_KEY"}, {Name: "X-T", Value: "t"}}
	if err := validateMCPHeaders(ok, "none", true); err != nil {
		t.Fatalf("a project reference: %v", err)
	}
	for name, c := range map[string]struct {
		in   []MCPHeaderInput
		refs bool
	}{
		"reference off a project":    {[]MCPHeaderInput{{Name: "X-Key", Secret: true, SecretName: "API_KEY"}}, false},
		"project secret by value":    {[]MCPHeaderInput{{Name: "X-Key", Secret: true, Value: "v"}}, true},
		"project secret with no ref": {[]MCPHeaderInput{{Name: "X-Key", Secret: true}}, true},
		"reference and value":        {[]MCPHeaderInput{{Name: "X-Key", Secret: true, SecretName: "API_KEY", Value: "v"}}, true},
		"plain reference":            {[]MCPHeaderInput{{Name: "X-Key", SecretName: "API_KEY", Value: "v"}}, true},
		"bad secret name":            {[]MCPHeaderInput{{Name: "X-Key", Secret: true, SecretName: "lower"}}, true},
	} {
		if err := validateMCPHeaders(c.in, "none", c.refs); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	srv, _ := newUUID()
	plan, err := mcpHeaderPlan(srv, "u", ok, nil, false, false, noMCPHeaderSeal)
	if err != nil || len(plan) != 2 || plan[0].SecretName.String != "API_KEY" || plan[0].ValueCiphertext != nil || plan[0].PlainValue.Valid {
		t.Fatalf("plan = %+v, %v", plan, err)
	}
	cur := []sqlc.McpServerHeader{{ServerID: srv, Name: "X-Key", SecretName: plan[0].SecretName}, {ServerID: srv, Name: "X-T", PlainValue: plan[1].PlainValue}}
	out := mcpHeadersOut(cur)
	if out[0] != (MCPHeader{Name: "X-Key", Secret: true, SecretName: "API_KEY"}) || out[1] != (MCPHeader{Name: "X-T", Value: "t"}) {
		t.Errorf("read = %+v", out)
	}
	// A move with no headers sent drops the reference and keeps the plain one;
	// a move that names it again keeps it.
	moved, err := mcpHeaderPlan(srv, "u", mcpHeaderInputsOf(cur), cur, true, true, noMCPHeaderSeal)
	if err != nil || len(moved) != 1 || moved[0].Name != "X-T" {
		t.Errorf("move = %+v, %v", moved, err)
	}
	kept, err := mcpHeaderPlan(srv, "u", ok, cur, true, false, noMCPHeaderSeal)
	if err != nil || len(kept) != 2 {
		t.Errorf("named again on a move = %+v, %v", kept, err)
	}
}
