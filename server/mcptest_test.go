package server

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/mcpclient"
)

// The Test routes (IMM-3636): the form's values, listed through the client,
// nothing stored, no secret in an answer or a log line.

type fakeTestStore struct {
	row     *sqlc.GetMCPServerInRealmRow
	headers []sqlc.McpServerHeader
}

func (fakeTestStore) GetProject(context.Context, pgtype.UUID) (sqlc.Project, error) {
	return sqlc.Project{}, nil
}
func (fakeTestStore) GetOrganization(context.Context, pgtype.UUID) (sqlc.Organization, error) {
	return sqlc.Organization{}, nil
}
func (f fakeTestStore) GetMCPServerInRealm(context.Context, sqlc.GetMCPServerInRealmParams) (sqlc.GetMCPServerInRealmRow, error) {
	if f.row == nil {
		return sqlc.GetMCPServerInRealmRow{}, pgx.ErrNoRows
	}
	return *f.row, nil
}
func (f fakeTestStore) ListMCPServerHeaders(context.Context, pgtype.UUID) ([]sqlc.McpServerHeader, error) {
	return f.headers, nil
}

type fakeProber struct {
	tools json.RawMessage
	err   error
	got   mcpclient.Target
	sent  http.Header
	calls int
}

func (p *fakeProber) Probe(ctx context.Context, t mcpclient.Target) (json.RawMessage, error) {
	p.calls++
	p.got = t
	if t.Credentials != nil {
		h, err := t.Credentials.Headers(ctx, false)
		if err != nil {
			return nil, err
		}
		p.sent = h
	}
	return p.tools, p.err
}

const publicIPURL = "https://93.184.216.34/mcp"

func testCtx(user string) context.Context {
	return noteRequestSession(context.Background(), &Session{UserID: user})
}

func newTestAPI(t *testing.T, st fakeTestStore, p *fakeProber) (*MCPTestAPI, *observer.ObservedLogs) {
	t.Helper()
	core, logs := observer.New(zap.DebugLevel)
	a := NewMCPTestAPI(nil, zap.New(core))
	a.store = st
	a.WithClient(p, nil, nil, testHeaderBox(t))
	return a, logs
}

func toolsJSON(n int) json.RawMessage {
	var ts []map[string]any
	for i := 0; i < n; i++ {
		ts = append(ts, map[string]any{"name": fmt.Sprintf("tool_%d", i), "description": "d"})
	}
	b, _ := json.Marshal(ts)
	return b
}

func TestMCPTestListsToolsWithTheFormValues(t *testing.T) {
	p := &fakeProber{tools: toolsJSON(12)}
	a, _ := newTestAPI(t, fakeTestStore{}, p)
	hs := []MCPHeaderInput{{Name: "X-Api-Key", Value: "typed-secret-value", Secret: true}, {Name: "X-Tenant", Value: "acme"}}
	out, err := a.TestInstall(testCtx("u1"), &TestInstallMCPInput{Body: MCPTestRequest{URL: publicIPURL, AuthKind: "none", Headers: &hs}})
	if err != nil {
		t.Fatal(err)
	}
	b := out.Body
	if !b.OK || b.Reason != "ok" || b.ToolCount != 12 || len(b.Tools) != mcpTestToolNames || b.Tools[0] != "tool_0" {
		t.Fatalf("result = %+v", b)
	}
	if p.got.URL != publicIPURL || p.got.Transport != mcpclient.TransportHTTP {
		t.Fatalf("target = %+v", p.got)
	}
	if p.sent.Get("X-Api-Key") != "typed-secret-value" || p.sent.Get("X-Tenant") != "acme" {
		t.Fatalf("typed headers were not sent: %v", p.sent)
	}
}

func TestMCPTestNeverEchoesOrLogsASecret(t *testing.T) {
	const secret = "typed-secret-value"
	p := &fakeProber{err: fmt.Errorf("%w: dial %s", mcpclient.ErrUnreachable, secret)}
	a, logs := newTestAPI(t, fakeTestStore{}, p)
	hs := []MCPHeaderInput{{Name: "X-Api-Key", Value: secret, Secret: true}}
	out, err := a.TestPersonal(testCtx("u1"), &TestPersonalMCPInput{Body: MCPTestRequest{URL: publicIPURL, AuthKind: "none", Headers: &hs}})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(out.Body)
	if strings.Contains(string(raw), secret) {
		t.Fatalf("the answer carries the secret: %s", raw)
	}
	for _, e := range logs.All() {
		if strings.Contains(fmt.Sprint(e.Message, e.ContextMap()), secret) {
			t.Fatalf("a log line carries the secret: %v", e)
		}
	}
	if len(logs.All()) == 0 {
		t.Fatal("nothing was logged")
	}
}

func TestMCPTestBlankSecretUsesTheStoredValueOnlyAtTheSameAddress(t *testing.T) {
	box := testHeaderBox(t)
	id := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}
	ct, err := box.Seal([]byte("stored-secret"), mcpHeaderAAD(id, "X-Api-Key"))
	if err != nil {
		t.Fatal(err)
	}
	row := &sqlc.GetMCPServerInRealmRow{ProjectMcpServer: sqlc.ProjectMcpServer{ID: id, Url: publicIPURL, Transport: "http", AuthKind: "none"}}
	st := fakeTestStore{row: row, headers: []sqlc.McpServerHeader{{ServerID: id, Name: "X-Api-Key", ValueCiphertext: ct}}}
	p := &fakeProber{tools: toolsJSON(2)}
	a, _ := newTestAPI(t, st, p)
	sid := uuidString(id)
	// The same address: the stored secret is used.
	blank := []MCPHeaderInput{{Name: "X-Api-Key", Secret: true}}
	out, err := a.TestInstallServer(testCtx("u1"), &TestInstallMCPServerInput{ServerID: sid, Body: MCPTestRequest{Headers: &blank}})
	if err != nil || !out.Body.OK || p.sent.Get("X-Api-Key") != "stored-secret" {
		t.Fatalf("same address: %v %+v %v", err, out, p.sent)
	}
	// Nothing sent: the stored headers.
	p.sent = nil
	if _, err := a.TestInstallServer(testCtx("u1"), &TestInstallMCPServerInput{ServerID: sid}); err != nil || p.sent.Get("X-Api-Key") != "stored-secret" {
		t.Fatalf("stored headers: %v %v", err, p.sent)
	}
	// Another address: refused (422), and nothing was probed with it.
	calls := p.calls
	_, err = a.TestInstallServer(testCtx("u1"), &TestInstallMCPServerInput{ServerID: sid, Body: MCPTestRequest{URL: "https://93.184.216.35/mcp", Headers: &blank}})
	if err == nil || !strings.Contains(err.Error(), "again") || p.calls != calls {
		t.Fatalf("a moved address must ask for the secret again: %v (calls %d)", err, p.calls)
	}
}

func TestMCPTestUnknownServerIs404(t *testing.T) {
	a, _ := newTestAPI(t, fakeTestStore{}, &fakeProber{})
	_, err := a.TestInstallServer(testCtx("u1"), &TestInstallMCPServerInput{ServerID: "11111111-1111-1111-1111-111111111111"})
	if err == nil || !strings.Contains(err.Error(), "not found") && !strings.Contains(strings.ToLower(err.Error()), "no such") {
		t.Fatalf("err = %v", err)
	}
}

func TestMCPTestRefusesABadAddressAndShapeBeforeProbing(t *testing.T) {
	p := &fakeProber{}
	a, _ := newTestAPI(t, fakeTestStore{}, p)
	for _, in := range []MCPTestRequest{{URL: ""}, {URL: "ftp://x.example/mcp"}, {URL: publicIPURL + "?k=v"}} {
		if _, err := a.TestInstall(testCtx("u1"), &TestInstallMCPInput{Body: in}); err == nil {
			t.Errorf("%+v was accepted", in)
		}
	}
	if p.calls != 0 {
		t.Fatalf("probed %d times", p.calls)
	}
}

func TestMCPTestNeedsASignedInUser(t *testing.T) {
	a, _ := newTestAPI(t, fakeTestStore{}, &fakeProber{})
	if _, err := a.TestInstall(context.Background(), &TestInstallMCPInput{Body: MCPTestRequest{URL: publicIPURL}}); err == nil {
		t.Fatal("an anonymous test was allowed")
	}
}

func TestMCPTestIsRateLimitedPerUser(t *testing.T) {
	a, _ := newTestAPI(t, fakeTestStore{}, &fakeProber{tools: toolsJSON(1)})
	now := time.Unix(1000, 0)
	a.limit.now = func() time.Time { return now }
	in := &TestInstallMCPInput{Body: MCPTestRequest{URL: publicIPURL, AuthKind: "none"}}
	for i := 0; i < mcpTestPerMinute; i++ {
		if _, err := a.TestInstall(testCtx("u1"), in); err != nil {
			t.Fatalf("test %d: %v", i, err)
		}
	}
	if _, err := a.TestInstall(testCtx("u1"), in); err == nil || !strings.Contains(err.Error(), "too many") {
		t.Fatalf("over the limit: %v", err)
	}
	if _, err := a.TestInstall(testCtx("u2"), in); err != nil {
		t.Fatalf("another user is limited too: %v", err)
	}
	now = now.Add(61 * time.Second)
	if _, err := a.TestInstall(testCtx("u1"), in); err != nil {
		t.Fatalf("the window did not reopen: %v", err)
	}
}

func TestClassifyMCPTest(t *testing.T) {
	type tc struct {
		name     string
		raw      json.RawMessage
		err      error
		kind     string
		stored   bool
		want     string
		wantTool int
	}
	wrap := func(e error) error { return fmt.Errorf("%w: %w", mcpclient.ErrUnreachable, e) }
	for _, c := range []tc{
		{name: "ok", raw: toolsJSON(3), want: "ok", wantTool: 3},
		{name: "no tools", raw: json.RawMessage(`[]`), want: "no_tools"},
		{name: "unreadable list", raw: json.RawMessage(`{`), want: "not_mcp"},
		{name: "oauth, not connected", err: mcpclient.ErrNeedsAuth, kind: "oauth", want: "needs_connect"},
		{name: "oauth, stored refused", err: mcpclient.ErrNeedsAuth, kind: "oauth", stored: true, want: "unauthorized"},
		{name: "401 without oauth", err: mcpclient.ErrNeedsAuth, kind: "none", want: "unauthorized"},
		{name: "403", err: wrap(&mcpclient.StatusError{Code: 403}), want: "forbidden"},
		{name: "404", err: wrap(&mcpclient.StatusError{Code: 404}), want: "not_mcp"},
		{name: "500", err: wrap(&mcpclient.StatusError{Code: 500}), want: "unreachable"},
		{name: "not mcp", err: fmt.Errorf("%w: %w", mcpclient.ErrUnreachable, mcpclient.ErrNotMCP), want: "not_mcp"},
		{name: "tls", err: wrap(x509.UnknownAuthorityError{}), want: "tls"},
		{name: "tls host", err: wrap(x509.HostnameError{Host: "h"}), want: "tls"},
		{name: "timeout", err: mcpclient.ErrTimeout, want: "timeout"},
		{name: "address", err: fmt.Errorf("%w: private", mcpclient.ErrForbiddenAddr), want: "address"},
		{name: "too large", err: mcpclient.ErrTooLarge, want: "too_large"},
		{name: "credential", err: mcpclient.ErrCredentialMissing, want: "credential"},
		{name: "dns", err: wrap(&net.DNSError{Name: "h"}), want: "unreachable"},
		{name: "rpc", err: &mcpclient.RPCError{Code: -32601, Message: "remote words"}, want: "not_mcp"},
		{name: "other", err: errors.New("boom"), want: "unreachable"},
	} {
		got := classifyMCPTest(c.raw, c.err, c.kind, c.stored)
		if got.Reason != c.want || got.ToolCount != c.wantTool || got.OK != (c.want == "ok") || got.Message == "" {
			t.Errorf("%s: %+v, want reason %s", c.name, got, c.want)
		}
		if strings.Contains(got.Message, "remote words") {
			t.Errorf("%s: the remote's text leaked: %q", c.name, got.Message)
		}
	}
}
