package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/mcpclient"
)

// The stored-server tools listing behind a row's status (IMM-3684).

const listServerID = "00000000-0000-0000-0000-000000000001"

func listRow(enabled bool) fakeTestStore {
	id := pgtype.UUID{Bytes: [16]byte{15: 1}, Valid: true}
	return fakeTestStore{row: &sqlc.GetMCPServerInRealmRow{ProjectMcpServer: sqlc.ProjectMcpServer{
		ID: id, Url: publicIPURL, Transport: "http", AuthKind: "none", Enabled: enabled,
		UpdatedAt: pgtype.Timestamptz{Time: time.Unix(1000, 0), Valid: true}}}}
}

func TestMCPListToolsCountsTheStoredServersTools(t *testing.T) {
	p := &fakeProber{tools: toolsJSON(3)}
	a, _ := newTestAPI(t, listRow(true), p)
	out, err := a.ListInstallServerTools(testCtx("u1"), &ListInstallMCPToolsInput{ServerID: listServerID})
	if err != nil {
		t.Fatal(err)
	}
	if !out.Body.OK || out.Body.ToolCount != 3 || p.got.URL != publicIPURL {
		t.Fatalf("result = %+v, target %+v", out.Body, p.got)
	}
}

func TestMCPListToolsIsCachedPerServerAndRenewedOnAnEdit(t *testing.T) {
	p := &fakeProber{tools: toolsJSON(1)}
	st := listRow(true)
	a, _ := newTestAPI(t, st, p)
	for i := 0; i < 3; i++ {
		if _, err := a.ListPersonalServerTools(testCtx("u1"), &ListPersonalMCPToolsInput{ServerID: listServerID}); err != nil {
			t.Fatal(err)
		}
	}
	if p.calls != 1 {
		t.Fatalf("probed %d times for 3 listings, want 1", p.calls)
	}
	// An edit changes updated_at: the next listing probes again.
	st.row.ProjectMcpServer.UpdatedAt = pgtype.Timestamptz{Time: time.Unix(2000, 0), Valid: true}
	if _, err := a.ListPersonalServerTools(testCtx("u1"), &ListPersonalMCPToolsInput{ServerID: listServerID}); err != nil {
		t.Fatal(err)
	}
	if p.calls != 2 {
		t.Fatalf("probed %d times after an edit, want 2", p.calls)
	}
}

func TestMCPListToolsCacheExpires(t *testing.T) {
	p := &fakeProber{tools: toolsJSON(1)}
	a, _ := newTestAPI(t, listRow(true), p)
	now := time.Unix(5000, 0)
	a.listed.now = func() time.Time { return now }
	list := func() {
		if _, err := a.ListInstallServerTools(testCtx("u1"), &ListInstallMCPToolsInput{ServerID: listServerID}); err != nil {
			t.Fatal(err)
		}
	}
	list()
	now = now.Add(mcpListTTL - time.Second)
	list()
	now = now.Add(2 * time.Second)
	list()
	if p.calls != 2 {
		t.Fatalf("probed %d times, want 2", p.calls)
	}
}

func TestMCPListToolsAFailureIsWordsNeverASecret(t *testing.T) {
	const secret = "stored-secret-value"
	p := &fakeProber{err: fmt.Errorf("%w: dial %s", mcpclient.ErrUnreachable, secret)}
	a, logs := newTestAPI(t, listRow(true), p)
	out, err := a.ListInstallServerTools(testCtx("u1"), &ListInstallMCPToolsInput{ServerID: listServerID})
	if err != nil {
		t.Fatal(err)
	}
	if out.Body.OK || out.Body.Reason != mcpTestUnreachable {
		t.Fatalf("result = %+v", out.Body)
	}
	raw, _ := json.Marshal(out.Body)
	if strings.Contains(string(raw), secret) || strings.Contains(string(raw), publicIPURL) {
		t.Fatalf("the answer carries a secret or the address: %s", raw)
	}
	for _, e := range logs.All() {
		if strings.Contains(fmt.Sprint(e.Message, e.ContextMap()), secret) {
			t.Fatalf("a log line carries the secret: %v", e)
		}
	}
}

func TestMCPListToolsASwitchedOffServerIsNotDialled(t *testing.T) {
	p := &fakeProber{tools: toolsJSON(1)}
	a, _ := newTestAPI(t, listRow(false), p)
	out, err := a.ListInstallServerTools(testCtx("u1"), &ListInstallMCPToolsInput{ServerID: listServerID})
	if err != nil {
		t.Fatal(err)
	}
	if out.Body.Reason != mcpTestDisabled || p.calls != 0 {
		t.Fatalf("result = %+v, probes %d", out.Body, p.calls)
	}
}

func TestMCPListToolsUnknownServerIs404(t *testing.T) {
	a, _ := newTestAPI(t, fakeTestStore{}, &fakeProber{})
	if _, err := a.ListInstallServerTools(testCtx("u1"), &ListInstallMCPToolsInput{ServerID: listServerID}); err == nil {
		t.Fatal("want a 404")
	}
}

func TestMCPListToolsHasItsOwnLimitFarAboveTheTestButtons(t *testing.T) {
	p := &fakeProber{tools: toolsJSON(1)}
	a, _ := newTestAPI(t, listRow(true), p)
	// Different servers would miss the cache; use the limiter directly.
	for i := 0; i < mcpTestPerMinute+1; i++ {
		if !a.listLimit.allow("u1") {
			t.Fatalf("listing refused after %d", i)
		}
	}
	if a.listLimit == a.limit {
		t.Fatal("the listing shares the Test limiter")
	}
}
