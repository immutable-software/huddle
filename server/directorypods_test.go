package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgtype"
	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/db"
	"github.com/andrewmyhre/huddle/db/sqlc"
	harnessv1 "github.com/andrewmyhre/huddle/harness/gen/harnessv1"
	"github.com/andrewmyhre/huddle/harness/runtime"
)

// The Admin's agent pods list (IMM-3676). The driver's pod listing is a fake
// here (podsLauncher), the store an in-memory one; the route, the refusals,
// the states, the fields and the audit are the real handler's.

// podsLauncher is the fake launcher plus the driver's live pod listing.
type podsLauncher struct {
	*fakeLabLauncher
	mu      sync.Mutex
	pods    []runtime.LivePod
	podsErr error
}

// LiveHarnessPods lists the pods the test set, as the driver would.
func (p *podsLauncher) LiveHarnessPods(ctx context.Context) ([]runtime.LivePod, bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, true, err
	}
	if p.podsErr != nil {
		return nil, true, p.podsErr
	}
	return append([]runtime.LivePod(nil), p.pods...), true, nil
}

// memPodsStore answers the session rows the pods name.
type memPodsStore struct {
	mu       sync.Mutex
	rows     []sqlc.ListPodSessionsRow
	audit    []sqlc.InsertInstanceAuditEventParams
	auditErr error
	calls    int
}

func (m *memPodsStore) ListPodSessions(_ context.Context, ids []pgtype.UUID) ([]sqlc.ListPodSessionsRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	var out []sqlc.ListPodSessionsRow
	for _, r := range m.rows {
		for _, id := range ids {
			if id == r.ID {
				out = append(out, r)
			}
		}
	}
	return out, nil
}

func (m *memPodsStore) InsertInstanceAuditEvent(_ context.Context, a sqlc.InsertInstanceAuditEventParams) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.auditErr != nil {
		return m.auditErr
	}
	m.audit = append(m.audit, a)
	return nil
}

func (m *memPodsStore) auditLines() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for _, a := range m.audit {
		out = append(out, strings.Join([]string{a.Actor, a.Kind, a.Action, a.Subject, a.Detail}, "|"))
	}
	return out
}

var podsT0 = time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)

// podsRig is the route on a router, with the Admin's grant and a session
// runner whose launcher lists the given pods.
type podsRig struct {
	store *memPodsStore
	api   *DirectoryPodsAPI
	L     *podsLauncher
	authz *domainGrants
	h     http.Handler
}

func newPodsRig(t *testing.T, pods []runtime.LivePod, rows []sqlc.ListPodSessionsRow) *podsRig {
	t.Helper()
	st := &memPodsStore{rows: rows}
	L := &podsLauncher{fakeLabLauncher: &fakeLabLauncher{}, pods: pods}
	sessions := &SessionAPI{runner: newSessionRunner(nil, zap.NewNop())}
	sessions.runner.launcher = L
	rig := &podsRig{store: st, api: NewDirectoryPodsAPI(st, sessions, zap.NewNop()), L: L, authz: &domainGrants{}}
	rig.authz.set(grantsIn(db.Global, dirPerm()))
	r := NewRouter("t", "0").WithAuth(newMemStore(), rig.authz).WithLog(zap.NewNop())
	if err := Register(r, op(http.MethodGet, AdminDirectoryPodsPath, dirPerm()), rig.api.ListPods); err != nil {
		t.Fatal(err)
	}
	rig.h = mustBuild(t, r, zap.NewNop())
	return rig
}

func (rig *podsRig) get() *httptest.ResponseRecorder {
	return rig.getQuery("")
}

// getQuery reads the list with a query string (IMM-3738: "live=true").
func (rig *podsRig) getQuery(query string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, AdminDirectoryPodsPath+query, nil)
	req.AddCookie(&http.Cookie{Name: SessionCookie, Value: testSessionID})
	rig.h.ServeHTTP(rec, req)
	return rec
}

// podFixture is one pod's session: its row and its pod.
func podFixture(n int, status string, mem int64) (runtime.LivePod, sqlc.ListPodSessionsRow) {
	sid := dirID(7, n)
	id := uuidString(sid)
	return runtime.LivePod{
			Name: fmt.Sprintf("harness-%d", n), SessionID: id, Node: fmt.Sprintf("node-%d", n%2),
			MemoryRequest: mem, Phase: "Running", CreatedAt: podsT0,
		}, sqlc.ListPodSessionsRow{
			ID: sid, Title: fmt.Sprintf("session %d", n), Status: status, CreatedBy: "alice", CreatedByName: "Alice",
			UpdatedAt: pgtype.Timestamptz{Time: podsT0.Add(time.Duration(n) * time.Minute), Valid: true},
			ProjectID: dirID(2, 1), ProjectName: "Notes",
			OrganizationID: dirID(1, 1), OrganizationName: "Personal", OrganizationSlug: "org-1",
		}
}

// The states: running (a turn, or queued), idle since its last change,
// ending (failed, interrupted or stopped with the pod still up), and unknown
// (no session row). Rows by name, totals over every pod.
func TestDirectoryPodsStatesAndFields(t *testing.T) {
	t.Parallel()
	var pods []runtime.LivePod
	var rows []sqlc.ListPodSessionsRow
	for n, st := range map[int]string{1: "running", 2: "idle", 3: "failed", 4: "queued"} {
		p, r := podFixture(n, st, int64(n)<<30)
		pods, rows = append(pods, p), append(rows, r)
	}
	orphan := runtime.LivePod{Name: "harness-9", SessionID: uuidString(dirID(7, 9)), MemoryRequest: 1 << 20, Phase: "Pending"}
	pods = append(pods, orphan)
	rig := newPodsRig(t, pods, rows)
	rec := rig.get()
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d: %s", rec.Code, rec.Body)
	}
	var out ListAdminPodsOutput
	decodeInto(t, rec, &out.Body)
	if !out.Body.Listed || len(out.Body.Pods) != 5 {
		t.Fatalf("listed %v, %d pods: %+v", out.Body.Listed, len(out.Body.Pods), out.Body.Pods)
	}
	wantState := map[string]string{"harness-1": "running", "harness-2": "idle", "harness-3": "ending", "harness-4": "running", "harness-9": "unknown"}
	var names []string
	var total int64
	for _, p := range out.Body.Pods {
		names = append(names, p.Name)
		total += p.MemoryRequest
		if p.State != wantState[p.Name] {
			t.Errorf("%s state %q, want %q", p.Name, p.State, wantState[p.Name])
		}
	}
	if !reflect.DeepEqual(names, []string{"harness-1", "harness-2", "harness-3", "harness-4", "harness-9"}) {
		t.Errorf("order %v, want by name", names)
	}
	if out.Body.Totals.Pods != 5 || out.Body.Totals.MemoryRequest != total || total != (1+2+3+4)<<30+1<<20 {
		t.Errorf("totals %+v, want 5 pods and %d bytes", out.Body.Totals, total)
	}
	idle := out.Body.Pods[1]
	if idle.SessionID != uuidString(dirID(7, 2)) || idle.SessionName != "session 2" || idle.OrganizationName != "Personal" ||
		idle.OrganizationSlug != "org-1" || idle.ProjectName != "Notes" || idle.Owner != "alice" || idle.OwnerName != "Alice" ||
		idle.Node != "node-0" || idle.MemoryRequest != 2<<30 || !idle.PodCreatedAt.Equal(podsT0) || !idle.LastActivityAt.Equal(podsT0.Add(2*time.Minute)) {
		t.Errorf("idle row = %+v", idle)
	}
	if o := out.Body.Pods[4]; o.SessionName != "" || o.Owner != "" || o.OrganizationID != "" || o.Node != "" {
		t.Errorf("a pod with no session row carries session data: %+v", o)
	}
}

// IMM-3735: a dispatched session's row names its parent (id, title, project), whether or not the parent holds a
// pod; a session of a person has none.
func TestDirectoryPodsNameTheParent(t *testing.T) {
	t.Parallel()
	p1, r1 := podFixture(1, "running", 1<<30)
	p2, r2 := podFixture(2, "running", 1<<30)
	r2.ParentSessionID = dirID(7, 50)
	r2.ParentTitle = pgtype.Text{String: "the parent", Valid: true}
	r2.ParentProjectID = dirID(2, 3)
	rig := newPodsRig(t, []runtime.LivePod{p1, p2}, []sqlc.ListPodSessionsRow{r1, r2})
	var out ListAdminPodsOutput
	decodeInto(t, rig.get(), &out.Body)
	if len(out.Body.Pods) != 2 {
		t.Fatalf("pods %+v", out.Body.Pods)
	}
	if a := out.Body.Pods[0]; a.ParentSessionID != "" || a.ParentSessionName != "" || a.ParentProjectID != "" {
		t.Errorf("a session of a person names a parent: %+v", a)
	}
	if b := out.Body.Pods[1]; b.ParentSessionID != uuidString(dirID(7, 50)) || b.ParentSessionName != "the parent" || b.ParentProjectID != uuidString(dirID(2, 3)) {
		t.Errorf("sub-agent row = %+v", b)
	}
}

// Metadata only: a row has exactly these keys, and the body names no
// content field. The store is asked only for the pods' session ids.
func TestDirectoryPodsRowsCarryNoContent(t *testing.T) {
	t.Parallel()
	p, r := podFixture(1, "running", 4<<30)
	rig := newPodsRig(t, []runtime.LivePod{p}, []sqlc.ListPodSessionsRow{r})
	rec := rig.get()
	var body struct {
		Listed bool                         `json:"listed"`
		Pods   []map[string]json.RawMessage `json:"pods"`
		Totals map[string]json.RawMessage   `json:"totals"`
		AsOf   json.RawMessage              `json:"asOf"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || len(body.Pods) != 1 {
		t.Fatalf("body %s: %v", rec.Body, err)
	}
	want := []string{"lastActivityAt", "memoryRequestBytes", "name", "node", "organizationId", "organizationName", "organizationSlug", "owner", "ownerName", "parentProjectId", "parentSessionId", "parentSessionName", "podCreatedAt", "projectId", "projectName", "sessionId", "sessionName", "state"}
	if got := dirKeysOf(body.Pods[0]); !reflect.DeepEqual(got, want) {
		t.Errorf("row keys %v, want exactly %v", got, want)
	}
	if got := dirKeysOf(body.Totals); !reflect.DeepEqual(got, []string{"memoryRequestBytes", "pods"}) {
		t.Errorf("totals keys %v", got)
	}
	if got := dirKeysOf(map[string]json.RawMessage{"listed": nil, "pods": nil, "totals": nil, "asOf": nil}); len(got) != 4 {
		t.Errorf("top-level keys %v", got)
	}
	for _, banned := range []string{"message", "prompt", "transcript", "event", "env", "args", "logs", "content", "summary"} {
		if strings.Contains(rec.Body.String(), `"`+banned+`"`) {
			t.Errorf("the body names %q", banned)
		}
	}
}

// A session in flight on this server with a request open for a person reads
// as waiting, however its stored status reads. The live view is the one the
// Activity listing derives its waiting from (liveCountsRig).
func TestDirectoryPodsWaitingForAPerson(t *testing.T) {
	t.Parallel()
	rig, s, _ := liveCountsRig(t)
	l := newLiveTree()
	l.start(t, "main", "", "root", 0)
	l.set(t, "main", harnessv1.AgentState_AWAITING_PERMISSION, 7*time.Second)
	l.permission(t, "main", "r1", "Bash", `{"command":"pnpm test"}`, 8*time.Second)
	s.mu.Lock()
	s.view = l.view(activityT0.Add(9*time.Second), activityT0.Add(9*time.Second))
	s.mu.Unlock()
	sid := s.spec.SessionID
	var id pgtype.UUID
	if err := id.Scan(sid); err != nil {
		t.Fatal(err)
	}
	st := &memPodsStore{rows: []sqlc.ListPodSessionsRow{{ID: id, Title: "live", Status: SessionRunning, CreatedBy: testSub, UpdatedAt: pgtype.Timestamptz{Time: activityT0, Valid: true}}}}
	L := &podsLauncher{fakeLabLauncher: rig.launcher, pods: []runtime.LivePod{{Name: "harness-live", SessionID: sid, MemoryRequest: 1 << 30}}}
	rig.api.runner.launcher = L
	api := NewDirectoryPodsAPI(st, rig.api, zap.NewNop())
	out, err := api.ListPods(noteRequestSession(context.Background(), &Session{UserID: testSub}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Body.Pods) != 1 || out.Body.Pods[0].State != AdminPodWaiting {
		t.Fatalf("pods = %+v, want one waiting", out.Body.Pods)
	}
}

// A driver with no cluster lists nothing and says so; a failed read is a 503
// with no rows and no audit line for a list that was not answered.
func TestDirectoryPodsUnlistedAndFailed(t *testing.T) {
	t.Parallel()
	t.Run("no cluster", func(t *testing.T) {
		rig := newPodsRig(t, nil, nil)
		rig.api.sessions.runner.launcher = &fakeLabLauncher{}
		rec := rig.get()
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"listed":false`) || !strings.Contains(rec.Body.String(), `"pods":[]`) {
			t.Fatalf("GET = %d: %s", rec.Code, rec.Body)
		}
	})
	t.Run("the cluster cannot be read", func(t *testing.T) {
		rig := newPodsRig(t, nil, nil)
		rig.L.podsErr = errors.New("apiserver unreachable")
		rec := rig.get()
		if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "apiserver") {
			t.Fatalf("GET = %d, want a 503 that does not carry the cause: %s", rec.Code, rec.Body)
		}
		if len(rig.store.auditLines()) != 0 {
			t.Errorf("a failed read wrote the audit: %v", rig.store.auditLines())
		}
	})
}

// Only the global Admin: an organization admin, a user with nothing and a
// project contributor all get 403, and the store is never read.
func TestDirectoryPodsRouteIsAdminOnly(t *testing.T) {
	t.Parallel()
	p, r := podFixture(1, "running", 1<<30)
	rig := newPodsRig(t, []runtime.LivePod{p}, []sqlc.ListPodSessionsRow{r})
	if rec := rig.get(); rec.Code != http.StatusOK {
		t.Fatalf("the Admin = %d: %s (the control is broken)", rec.Code, rec.Body)
	}
	for _, who := range []struct {
		name   string
		grants map[string]bool
	}{
		{"an organization admin", grantsIn(db.OrganizationDomain(dirID(1, 1)), dirPerm(), Permission{Resource: Organizations, Verb: Read})},
		{"a project contributor", grantsIn(uuidString(dirID(2, 1)), Permission{Resource: AgentConversations, Verb: Read})},
		{"a user with nothing", map[string]bool{}},
	} {
		rig.authz.set(who.grants)
		before, audits := rig.store.calls, len(rig.store.auditLines())
		rec := rig.get()
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s = %d, want 403: %s", who.name, rec.Code, rec.Body)
		}
		if strings.Contains(rec.Body.String(), "harness-1") || strings.Contains(rec.Body.String(), "alice") {
			t.Errorf("%s: the refusal carries pod data: %s", who.name, rec.Body)
		}
		if rig.store.calls != before || len(rig.store.auditLines()) != audits {
			t.Errorf("%s: a refused read reached the store or the audit", who.name)
		}
	}
}

// A token is refused by the handler itself, even if the guard let it through.
func TestDirectoryPodsHandlerRefusesTokens(t *testing.T) {
	t.Parallel()
	rig := newPodsRig(t, nil, nil)
	ctx := noteRequestToken(noteRequestSession(context.Background(), &Session{UserID: testSub}), &Token{ID: "t", Scope: db.TokenScopeInstall, Name: "t", Role: db.CustomTokenRole})
	_, err := rig.api.ListPods(ctx, nil)
	var se huma.StatusError
	if !errors.As(err, &se) || se.GetStatus() != http.StatusForbidden {
		t.Fatalf("a token = %v, want a 403", err)
	}
	if rig.store.calls != 0 || len(rig.store.auditLines()) != 0 {
		t.Errorf("a refused token read the store (%d) or wrote the audit", rig.store.calls)
	}
}

// Every read writes one audit line (kind directory, action list, subject
// agent pods), with the number of pods and no content; a list whose audit
// cannot be written is not answered.
func TestDirectoryPodsListIsAudited(t *testing.T) {
	t.Parallel()
	var pods []runtime.LivePod
	var rows []sqlc.ListPodSessionsRow
	for n := 1; n <= 2; n++ {
		p, r := podFixture(n, "idle", 1<<30)
		pods, rows = append(pods, p), append(rows, r)
	}
	rig := newPodsRig(t, pods, rows)
	if rec := rig.get(); rec.Code != http.StatusOK {
		t.Fatalf("GET = %d: %s", rec.Code, rec.Body)
	}
	want := []string{testSub + "|directory|list|agent pods|returned 2"}
	if got := rig.store.auditLines(); !reflect.DeepEqual(got, want) {
		t.Errorf("audit = %v, want %v", got, want)
	}
	rig.store.auditErr = errors.New("db down")
	rec := rig.get()
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "harness-1") {
		t.Errorf("with the audit down = %d: %s", rec.Code, rec.Body)
	}
}

// IMM-3738: a live re-read (?live=true, the page's stream signal or slow poll)
// returns the list but writes no audit row, however many re-reads there are; a
// plain read (a fresh open) still writes one. A live read is not audited, so an
// audit that is down does not stop it.
func TestDirectoryPodsLiveRereadsAreNotAudited(t *testing.T) {
	t.Parallel()
	p, r := podFixture(1, "idle", 1<<30)
	rig := newPodsRig(t, []runtime.LivePod{p}, []sqlc.ListPodSessionsRow{r})
	if rec := rig.get(); rec.Code != http.StatusOK {
		t.Fatalf("plain GET = %d: %s", rec.Code, rec.Body)
	}
	for i := 0; i < 5; i++ {
		rec := rig.getQuery("?live=true")
		if rec.Code != http.StatusOK {
			t.Fatalf("live GET %d = %d: %s", i, rec.Code, rec.Body)
		}
		var out ListAdminPodsOutput
		decodeInto(t, rec, &out.Body)
		if len(out.Body.Pods) != 1 || out.Body.Totals.Pods != 1 {
			t.Fatalf("live GET %d listed %+v, want the pod", i, out.Body)
		}
	}
	want := []string{testSub + "|directory|list|agent pods|returned 1"}
	if got := rig.store.auditLines(); !reflect.DeepEqual(got, want) {
		t.Errorf("audit after 1 plain and 5 live reads = %v, want only the plain read %v", got, want)
	}
	rig.store.auditErr = errors.New("db down")
	if rec := rig.getQuery("?live=true"); rec.Code != http.StatusOK {
		t.Errorf("live read with the audit down = %d: %s", rec.Code, rec.Body)
	}
	if rec := rig.get(); rec.Code != http.StatusInternalServerError {
		t.Errorf("plain read with the audit down = %d, want 500 (a plain read is audited)", rec.Code)
	}
}
