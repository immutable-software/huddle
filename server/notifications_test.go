package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/db"
	"github.com/andrewmyhre/huddle/db/sqlc"
)

// The notifications routes (IMM-3438) over an in-memory store that applies
// the same rules as db/query/notifications_routes.sql: a row is its owner's,
// and is shown only in the readable set. The SQL itself runs against Postgres
// in db/notifications_routes_test.go, which CI runs.

const (
	noteAlice = "400000000000000000001"
	noteBob   = "400000000000000000002"
	noteAdmin = "400000000000000000003"
)

var (
	noteOrgA  = mustUUIDString("a1000000-0000-4000-8000-000000000001")
	noteOrgB  = mustUUIDString("a2000000-0000-4000-8000-000000000002")
	noteProjA = mustUUIDString("b1000000-0000-4000-8000-000000000001")
	noteProjB = mustUUIDString("b2000000-0000-4000-8000-000000000002")
	noteProjC = mustUUIDString("b3000000-0000-4000-8000-000000000003")
)

func mustUUIDString(s string) pgtype.UUID {
	u, err := parseUUID(s)
	if err != nil {
		panic(err)
	}
	return u
}

// memNotes is notificationQueries over a slice.
type memNotes struct {
	mu   sync.Mutex
	rows []sqlc.Notification
	now  time.Time
}

func (m *memNotes) visible(id pgtype.UUID, org pgtype.UUID, project pgtype.UUID, all bool, orgs, projects []pgtype.UUID) bool {
	return all || slices.Contains(orgs, org) || (project.Valid && slices.Contains(projects, project))
}

func (m *memNotes) row(n sqlc.Notification) sqlc.GetReadableNotificationRow {
	r := sqlc.GetReadableNotificationRow{
		ID: n.ID, UserID: n.UserID, Kind: n.Kind, OrganizationID: n.OrganizationID, ProjectID: n.ProjectID, SessionID: n.SessionID,
		ActorID: n.ActorID, DedupeKey: n.DedupeKey, Data: n.Data, CreatedAt: n.CreatedAt, ReadAt: n.ReadAt, DismissedAt: n.DismissedAt,
		ResolvedAt: n.ResolvedAt, Resolution: n.Resolution,
		OrganizationSlug: "org", OrganizationName: "Org",
	}
	if n.ProjectID.Valid {
		r.ProjectSlug = pgtype.Text{String: "web", Valid: true}
		r.ProjectName = pgtype.Text{String: "Web", Valid: true}
	}
	if n.SessionID.Valid {
		r.SessionTitle = pgtype.Text{String: "Fix it", Valid: true}
	}
	return r
}

func (m *memNotes) ListReadableNotifications(_ context.Context, a sqlc.ListReadableNotificationsParams) ([]sqlc.ListReadableNotificationsRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []sqlc.ListReadableNotificationsRow
	for _, n := range m.rows {
		if n.UserID != a.UserID || !m.visible(n.ID, n.OrganizationID, n.ProjectID, a.AllProjects, a.ReadableOrganizationIds, a.ReadableProjectIds) {
			continue
		}
		if !a.IncludeDismissed && n.DismissedAt.Valid {
			continue
		}
		if a.BeforeCreatedAt.Valid && !n.CreatedAt.Time.Before(a.BeforeCreatedAt.Time) {
			continue
		}
		out = append(out, sqlc.ListReadableNotificationsRow(m.row(n)))
	}
	slices.SortFunc(out, func(x, y sqlc.ListReadableNotificationsRow) int { return y.CreatedAt.Time.Compare(x.CreatedAt.Time) })
	if len(out) > int(a.RowLimit) {
		out = out[:a.RowLimit]
	}
	return out, nil
}

func (m *memNotes) GetReadableNotification(_ context.Context, a sqlc.GetReadableNotificationParams) (sqlc.GetReadableNotificationRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, n := range m.rows {
		if n.ID == a.ID && n.UserID == a.UserID && m.visible(n.ID, n.OrganizationID, n.ProjectID, a.AllProjects, a.ReadableOrganizationIds, a.ReadableProjectIds) {
			return m.row(n), nil
		}
	}
	return sqlc.GetReadableNotificationRow{}, pgx.ErrNoRows
}

func (m *memNotes) CountReadableUnreadNotifications(_ context.Context, a sqlc.CountReadableUnreadNotificationsParams) ([]sqlc.CountReadableUnreadNotificationsRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	counts := map[pgtype.UUID]int64{}
	for _, n := range m.rows {
		if n.UserID == a.UserID && !n.ReadAt.Valid && !n.DismissedAt.Valid && !n.ResolvedAt.Valid &&
			m.visible(n.ID, n.OrganizationID, n.ProjectID, a.AllProjects, a.ReadableOrganizationIds, a.ReadableProjectIds) {
			counts[n.OrganizationID]++
		}
	}
	var out []sqlc.CountReadableUnreadNotificationsRow
	for o, c := range counts {
		out = append(out, sqlc.CountReadableUnreadNotificationsRow{OrganizationID: o, Unread: c})
	}
	return out, nil
}

func (m *memNotes) find(id pgtype.UUID, user string) *sqlc.Notification {
	for i := range m.rows {
		if m.rows[i].ID == id && m.rows[i].UserID == user {
			return &m.rows[i]
		}
	}
	return nil
}

func (m *memNotes) stamp() pgtype.Timestamptz { return pgtype.Timestamptz{Time: m.now, Valid: true} }

func (m *memNotes) MarkNotificationRead(_ context.Context, a sqlc.MarkNotificationReadParams) (sqlc.Notification, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := m.find(a.ID, a.UserID)
	if n == nil {
		return sqlc.Notification{}, pgx.ErrNoRows
	}
	if !n.ReadAt.Valid {
		n.ReadAt = m.stamp()
	}
	return *n, nil
}

func (m *memNotes) DismissNotification(_ context.Context, a sqlc.DismissNotificationParams) (sqlc.Notification, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := m.find(a.ID, a.UserID)
	if n == nil {
		return sqlc.Notification{}, pgx.ErrNoRows
	}
	if !n.DismissedAt.Valid {
		n.DismissedAt = m.stamp()
	}
	if !n.ReadAt.Valid {
		n.ReadAt = m.stamp()
	}
	return *n, nil
}

func (m *memNotes) MarkReadableNotificationsRead(_ context.Context, a sqlc.MarkReadableNotificationsReadParams) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var c int64
	for i := range m.rows {
		n := &m.rows[i]
		if n.UserID == a.UserID && !n.ReadAt.Valid && !n.DismissedAt.Valid &&
			m.visible(n.ID, n.OrganizationID, n.ProjectID, a.AllProjects, a.ReadableOrganizationIds, a.ReadableProjectIds) {
			n.ReadAt = m.stamp()
			c++
		}
	}
	return c, nil
}

type notesRig struct {
	h      http.Handler
	notes  *memNotes
	tokens *memTokens
	// readable is the readable set of every caller; a test changes it.
	readable struct {
		all      bool
		orgs     []pgtype.UUID
		projects []pgtype.UUID
	}
	ids map[string]pgtype.UUID
}

var noteT0 = time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)

func newNotesRig(t *testing.T) *notesRig {
	t.Helper()
	rig := &notesRig{notes: &memNotes{now: noteT0.Add(time.Hour)}, tokens: newMemTokens(), ids: map[string]pgtype.UUID{}}
	rig.readable.orgs = []pgtype.UUID{noteOrgA, noteOrgB}
	store := newMemStore()
	for _, sub := range []string{noteAlice, noteBob, noteAdmin} {
		store.data[sessionFor(sub)] = map[string]string{sessionSub: sub, sessionName: "n", sessionEmail: "secret-" + sub + "@example.com", sessionAvatar: ""}
	}
	api := &NotificationsAPI{q: rig.notes, log: zap.NewNop(), readable: func(context.Context, string) (bool, []pgtype.UUID, []pgtype.UUID, error) {
		return rig.readable.all, rig.readable.orgs, rig.readable.projects, nil
	}}
	r := NewRouter("t", "0").WithAuth(store, &domainGrants{}).WithTokens(rig.tokens, roleTable{})
	for _, err := range []error{
		Register(r, op(http.MethodGet, MeNotificationsPath, Authenticated), api.List),
		Register(r, op(http.MethodGet, MeNotificationsCountPath, Authenticated), api.Count),
		Register(r, op(http.MethodPost, MeNotificationsReadAllPath, Authenticated), api.ReadAll),
		Register(r, op(http.MethodPost, MeNotificationReadPath, Authenticated), api.Read),
		Register(r, op(http.MethodPost, MeNotificationDismissPath, Authenticated), api.Dismiss),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	rig.h = mustBuild(t, r, zap.NewNop())
	return rig
}

var (
	noteSeqMu sync.Mutex
	noteSeq   int
)

// add stores a notification of user in org and project, created min minutes after noteT0.
func (rig *notesRig) add(user string, org, project pgtype.UUID, min int, data string) pgtype.UUID {
	noteSeqMu.Lock()
	noteSeq++
	seq := noteSeq
	noteSeqMu.Unlock()
	id := mustUUIDString(fmt.Sprintf("c0000000-0000-4000-8000-%012d", seq))
	n := sqlc.Notification{
		ID: id, UserID: user, Kind: "session_invitation", OrganizationID: org, ProjectID: project,
		SessionID: mustUUIDString("d0000000-0000-4000-8000-000000000001"), ActorID: noteBob, DedupeKey: id.String(),
		Data: []byte(data), CreatedAt: pgtype.Timestamptz{Time: noteT0.Add(time.Duration(min) * time.Minute), Valid: true},
	}
	rig.notes.rows = append(rig.notes.rows, n)
	return id
}

func (rig *notesRig) do(t *testing.T, as, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, nil)
	switch {
	case strings.HasPrefix(as, "Bearer "):
		req.Header.Set("Authorization", as)
	case as != "":
		req.AddCookie(&http.Cookie{Name: SessionCookie, Value: sessionFor(as)})
	}
	rig.h.ServeHTTP(rec, req)
	return rec
}

func (rig *notesRig) list(t *testing.T, as, query string) ListNotificationsOutput {
	t.Helper()
	rec := rig.do(t, as, http.MethodGet, MeNotificationsPath+query)
	if rec.Code != http.StatusOK {
		t.Fatalf("list %s = %d: %s", query, rec.Code, rec.Body)
	}
	var out ListNotificationsOutput
	if err := json.Unmarshal(rec.Body.Bytes(), &out.Body); err != nil {
		t.Fatal(err)
	}
	return out
}

func (rig *notesRig) count(t *testing.T, as string) NotificationCountOutput {
	t.Helper()
	rec := rig.do(t, as, http.MethodGet, MeNotificationsCountPath)
	if rec.Code != http.StatusOK {
		t.Fatalf("count = %d: %s", rec.Code, rec.Body)
	}
	var out NotificationCountOutput
	if err := json.Unmarshal(rec.Body.Bytes(), &out.Body); err != nil {
		t.Fatal(err)
	}
	return out
}

func notePath(tmpl string, id pgtype.UUID) string {
	return strings.Replace(tmpl, "{id}", id.String(), 1)
}

// TestNotificationsListShapeAndOrder: newest first, each row as the UI reads
// it, the contract's field names, and nulls for what is not set.
func TestNotificationsListShapeAndOrder(t *testing.T) {
	t.Parallel()
	rig := newNotesRig(t)
	first := rig.add(noteAlice, noteOrgA, noteProjA, 1, `{}`)
	second := rig.add(noteAlice, noteOrgB, noteProjB, 2, `{"excerpt":"hello @alice"}`)
	rig.add(noteBob, noteOrgA, noteProjA, 3, `{}`)
	out := rig.list(t, noteAlice, "")
	if len(out.Body.Notifications) != 2 || out.Body.Notifications[0].ID != second.String() || out.Body.Notifications[1].ID != first.String() {
		t.Fatalf("list = %+v, want newest first: %s then %s", out.Body.Notifications, second, first)
	}
	if out.Body.Unread != 2 {
		t.Errorf("unread = %d, want 2", out.Body.Unread)
	}
	n := out.Body.Notifications[0]
	if n.Excerpt != "hello @alice" || n.Kind != "session_invitation" || n.Actor.UserID != noteBob ||
		n.Org.ID != noteOrgB.String() || n.Org.Slug != "org" || n.Project.ID != noteProjB.String() || n.Session.Title != "Fix it" {
		t.Errorf("row = %+v", n)
	}
	// The wire has the contract's keys, with null for an unset time and resolution.
	rec := rig.do(t, noteAlice, http.MethodGet, MeNotificationsPath)
	var raw struct {
		Notifications []map[string]json.RawMessage `json:"notifications"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"id", "kind", "created_at", "read_at", "dismissed_at", "resolved_at", "resolution", "organization", "project", "session", "actor", "excerpt"} {
		if _, ok := raw.Notifications[0][k]; !ok {
			t.Errorf("row has no %q key: %s", k, rec.Body)
		}
	}
	if string(raw.Notifications[0]["read_at"]) != "null" || string(raw.Notifications[0]["resolution"]) != "null" {
		t.Errorf("read_at = %s resolution = %s, want null", raw.Notifications[0]["read_at"], raw.Notifications[0]["resolution"])
	}
}

// TestNotificationsListStateLimitBefore: state, limit and the before cursor.
func TestNotificationsListStateLimitBefore(t *testing.T) {
	t.Parallel()
	rig := newNotesRig(t)
	ids := []pgtype.UUID{}
	for i := 1; i <= 5; i++ {
		ids = append(ids, rig.add(noteAlice, noteOrgA, noteProjA, i, `{}`))
	}
	if rec := rig.do(t, noteAlice, http.MethodPost, notePath(MeNotificationDismissPath, ids[4])); rec.Code != http.StatusOK {
		t.Fatalf("dismiss = %d: %s", rec.Code, rec.Body)
	}
	if got := rig.list(t, noteAlice, "").Body.Notifications; len(got) != 4 {
		t.Errorf("open list = %d rows, want 4 (the dismissed one is left out)", len(got))
	}
	if got := rig.list(t, noteAlice, "?state=all").Body.Notifications; len(got) != 5 || got[0].DismissedAt == nil {
		t.Errorf("all list = %d rows, want 5 with the dismissed one first", len(got))
	}
	page := rig.list(t, noteAlice, "?limit=2").Body.Notifications
	if len(page) != 2 || page[0].ID != ids[3].String() {
		t.Fatalf("page 1 = %+v", page)
	}
	next := rig.list(t, noteAlice, "?limit=2&before="+page[1].CreatedAt.Format(time.RFC3339Nano)).Body.Notifications
	if len(next) != 2 || next[0].ID != ids[1].String() || next[1].ID != ids[0].String() {
		t.Errorf("page 2 = %+v, want %s then %s", next, ids[1], ids[0])
	}
	for _, q := range []string{"?limit=0", "?limit=101", "?state=none", "?before=yesterday"} {
		if rec := rig.do(t, noteAlice, http.MethodGet, MeNotificationsPath+q); rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("list %s = %d, want 422: %s", q, rec.Code, rec.Body)
		}
	}
}

// TestNotificationsCountAcrossOrganizations: the count is the total of every
// organization, with each one's share, and read and resolved rows do not count.
func TestNotificationsCountAcrossOrganizations(t *testing.T) {
	t.Parallel()
	rig := newNotesRig(t)
	rig.add(noteAlice, noteOrgA, noteProjA, 1, `{}`)
	rig.add(noteAlice, noteOrgA, noteProjA, 2, `{}`)
	rig.add(noteAlice, noteOrgB, noteProjB, 3, `{}`)
	read := rig.add(noteAlice, noteOrgB, noteProjB, 4, `{}`)
	resolved := rig.add(noteAlice, noteOrgB, noteProjB, 5, `{}`)
	rig.notes.rows[len(rig.notes.rows)-1].ResolvedAt = pgtype.Timestamptz{Time: noteT0, Valid: true}
	_ = resolved
	rig.do(t, noteAlice, http.MethodPost, notePath(MeNotificationReadPath, read))
	rig.add(noteBob, noteOrgA, noteProjA, 6, `{}`)
	c := rig.count(t, noteAlice)
	if c.Body.Unread != 3 {
		t.Errorf("unread = %d, want 3 across both organizations", c.Body.Unread)
	}
	got := map[string]int{}
	for _, o := range c.Body.ByOrganization {
		got[o.OrganizationID] = o.Unread
	}
	if len(got) != 2 || got[noteOrgA.String()] != 2 || got[noteOrgB.String()] != 1 {
		t.Errorf("by_organization = %v, want A:2 B:1", got)
	}
	if rig.list(t, noteAlice, "").Body.Unread != 3 {
		t.Errorf("list unread is not the same total")
	}
	if c := rig.count(t, noteAdmin); c.Body.Unread != 0 || c.Body.ByOrganization == nil || len(c.Body.ByOrganization) != 0 {
		t.Errorf("a person with none: %+v, want 0 and an empty list", c.Body)
	}
}

// TestNotificationsReadDismissReadAll: read and dismiss answer the row and
// are idempotent; read-all counts what it changed.
func TestNotificationsReadDismissReadAll(t *testing.T) {
	t.Parallel()
	rig := newNotesRig(t)
	a := rig.add(noteAlice, noteOrgA, noteProjA, 1, `{}`)
	b := rig.add(noteAlice, noteOrgB, noteProjB, 2, `{}`)
	c := rig.add(noteAlice, noteOrgA, noteProjA, 3, `{}`)
	decode := func(rec *httptest.ResponseRecorder) Notification {
		t.Helper()
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rec.Code, rec.Body)
		}
		var n Notification
		if err := json.Unmarshal(rec.Body.Bytes(), &n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	n := decode(rig.do(t, noteAlice, http.MethodPost, notePath(MeNotificationReadPath, a)))
	if n.ID != a.String() || n.ReadAt == nil || n.DismissedAt != nil {
		t.Errorf("read row = %+v", n)
	}
	rig.notes.now = rig.notes.now.Add(time.Hour)
	again := decode(rig.do(t, noteAlice, http.MethodPost, notePath(MeNotificationReadPath, a)))
	if !again.ReadAt.Equal(*n.ReadAt) {
		t.Errorf("a second read moved read_at from %v to %v", n.ReadAt, again.ReadAt)
	}
	d := decode(rig.do(t, noteAlice, http.MethodPost, notePath(MeNotificationDismissPath, b)))
	if d.DismissedAt == nil || d.ReadAt == nil {
		t.Errorf("dismissed row = %+v, want dismissed and read", d)
	}
	if rec := rig.do(t, noteAlice, http.MethodPost, notePath(MeNotificationDismissPath, b)); rec.Code != http.StatusOK {
		t.Errorf("a second dismiss = %d, want 200", rec.Code)
	}
	rec := rig.do(t, noteAlice, http.MethodPost, MeNotificationsReadAllPath)
	var all ReadAllOutput
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &all.Body) != nil || all.Body.Updated != 1 {
		t.Errorf("read-all = %d %s, want updated 1 (only %s was still unread)", rec.Code, rec.Body, c)
	}
	if got := rig.count(t, noteAlice).Body.Unread; got != 0 {
		t.Errorf("unread after read-all = %d, want 0", got)
	}
}

// TestNotificationsAnotherPersonsIDIs404: an id that is not the caller's, a
// malformed id and a missing one are all 404 problem JSON, and change nothing.
func TestNotificationsAnotherPersonsIDIs404(t *testing.T) {
	t.Parallel()
	rig := newNotesRig(t)
	bobs := rig.add(noteBob, noteOrgA, noteProjA, 1, `{}`)
	for _, tmpl := range []string{MeNotificationReadPath, MeNotificationDismissPath} {
		for _, id := range []string{bobs.String(), "c0000000-0000-4000-8000-0000000fffff", "not-an-id"} {
			rec := rig.do(t, noteAlice, http.MethodPost, strings.Replace(tmpl, "{id}", id, 1))
			if rec.Code != http.StatusNotFound {
				t.Errorf("POST %s as alice = %d, want 404: %s", id, rec.Code, rec.Body)
			}
			if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "problem+json") {
				t.Errorf("404 content type = %q, want problem JSON", ct)
			}
		}
	}
	if rig.notes.rows[0].ReadAt.Valid || rig.notes.rows[0].DismissedAt.Valid {
		t.Error("alice changed bob's row")
	}
	// Alice's read-all does not touch bob's rows either.
	if rec := rig.do(t, noteAlice, http.MethodPost, MeNotificationsReadAllPath); !strings.Contains(rec.Body.String(), `"updated":0`) {
		t.Errorf("alice's read-all = %s, want updated 0", rec.Body)
	}
	if rig.notes.rows[0].ReadAt.Valid {
		t.Error("alice's read-all marked bob's row")
	}
}

// TestNotificationsReadableSet: a row in a project the caller can no longer
// read is hidden from the list, the count, read, dismiss and read-all, and
// returns when access returns.
func TestNotificationsReadableSet(t *testing.T) {
	t.Parallel()
	rig := newNotesRig(t)
	rig.readable.orgs = []pgtype.UUID{noteOrgA}
	rig.readable.projects = []pgtype.UUID{noteProjC}
	inOrg := rig.add(noteAlice, noteOrgA, noteProjA, 1, `{}`)
	byProject := rig.add(noteAlice, noteOrgB, noteProjC, 2, `{}`)
	hidden := rig.add(noteAlice, noteOrgB, noteProjB, 3, `{}`)
	if got := rig.list(t, noteAlice, "").Body.Notifications; len(got) != 2 || got[0].ID != byProject.String() || got[1].ID != inOrg.String() {
		t.Fatalf("list = %+v, want only the organization A row and the project C row", got)
	}
	if c := rig.count(t, noteAlice); c.Body.Unread != 2 {
		t.Errorf("count = %d, want 2 (the hidden row is not counted)", c.Body.Unread)
	}
	for _, tmpl := range []string{MeNotificationReadPath, MeNotificationDismissPath} {
		if rec := rig.do(t, noteAlice, http.MethodPost, notePath(tmpl, hidden)); rec.Code != http.StatusNotFound {
			t.Errorf("POST on a hidden row = %d, want 404", rec.Code)
		}
	}
	if rec := rig.do(t, noteAlice, http.MethodPost, MeNotificationsReadAllPath); !strings.Contains(rec.Body.String(), `"updated":2`) {
		t.Errorf("read-all = %s, want updated 2", rec.Body)
	}
	if rig.notes.rows[2].ReadAt.Valid || rig.notes.rows[2].DismissedAt.Valid {
		t.Error("a hidden row was changed")
	}
	// Access returns: the row is back, untouched.
	rig.readable.all = true
	if got := rig.list(t, noteAlice, "").Body.Notifications; len(got) != 3 {
		t.Errorf("with access back the list has %d rows, want 3", len(got))
	}
	if c := rig.count(t, noteAlice); c.Body.Unread != 1 {
		t.Errorf("count = %d, want 1 (the returned row is unread)", c.Body.Unread)
	}
}

// TestNotificationsTokensAreRefused: a project, organization or install token is
// never a person, so it gets 403 on every route; no credentials is 401.
func TestNotificationsTokensAreRefused(t *testing.T) {
	t.Parallel()
	rig := newNotesRig(t)
	id := rig.add(noteAlice, noteOrgA, noteProjA, 1, `{}`)
	ctx := context.Background()
	now := time.Now()
	project, _, err := db.MintProjectToken(ctx, rig.tokens, noteProjA, "bot", "", noteAlice, time.Time{}, now)
	if err != nil {
		t.Fatal(err)
	}
	tokens := map[string]string{"project": project}
	for _, scope := range []db.TokenScope{db.TokenScopeOrganization, db.TokenScopeInstall} {
		perms := db.GrantableTokenPermissionsFor(scope)[:1]
		var expires time.Time
		if scope == db.TokenScopeInstall {
			expires = now.Add(time.Hour)
		}
		target := db.TokenTarget{Scope: scope}
		if scope == db.TokenScopeOrganization {
			target.OrganizationID = noteOrgA
		}
		secret, _, err := db.MintTokenWith(ctx, rig.tokens, target, "bot", "", perms, noteAlice, expires, now)
		if err != nil {
			t.Fatalf("mint %s token: %v", scope, err)
		}
		tokens[string(scope)] = secret
	}
	routes := []struct{ method, path string }{
		{http.MethodGet, MeNotificationsPath},
		{http.MethodGet, MeNotificationsCountPath},
		{http.MethodPost, MeNotificationsReadAllPath},
		{http.MethodPost, notePath(MeNotificationReadPath, id)},
		{http.MethodPost, notePath(MeNotificationDismissPath, id)},
	}
	for scope, secret := range tokens {
		for _, r := range routes {
			if rec := rig.do(t, "Bearer "+secret, r.method, r.path); rec.Code != http.StatusForbidden {
				t.Errorf("%s token %s %s = %d, want 403: %s", scope, r.method, r.path, rec.Code, rec.Body)
			}
		}
	}
	for _, r := range routes {
		if rec := rig.do(t, "", r.method, r.path); rec.Code != http.StatusUnauthorized {
			t.Errorf("no credentials %s %s = %d, want 401", r.method, r.path, rec.Code)
		}
	}
	if rig.notes.rows[0].ReadAt.Valid || rig.notes.rows[0].DismissedAt.Valid {
		t.Error("a refused call changed the row")
	}
}

// TestNotificationsHaveNoEmail: no answer carries an email address, the
// session's own included; the actor is an id.
func TestNotificationsHaveNoEmail(t *testing.T) {
	t.Parallel()
	rig := newNotesRig(t)
	id := rig.add(noteAlice, noteOrgA, noteProjA, 1, `{"excerpt":"hi","email":"leak@example.com"}`)
	var bodies []string
	for _, r := range []struct{ method, path string }{
		{http.MethodGet, MeNotificationsPath + "?state=all"},
		{http.MethodGet, MeNotificationsCountPath},
		{http.MethodPost, notePath(MeNotificationReadPath, id)},
		{http.MethodPost, notePath(MeNotificationDismissPath, id)},
		{http.MethodPost, MeNotificationsReadAllPath},
	} {
		rec := rig.do(t, noteAlice, r.method, r.path)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s = %d", r.method, r.path, rec.Code)
		}
		bodies = append(bodies, rec.Body.String())
	}
	for _, b := range bodies {
		if strings.Contains(b, "@example.com") || strings.Contains(b, "email") {
			t.Errorf("an answer carries an email: %s", b)
		}
	}
}

// TestNotificationExcerptIsCut: the excerpt is at most 500 characters, taken
// from "excerpt" or "message", and nothing else in data is shown.
func TestNotificationExcerptIsCut(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("é", 600)
	if got := notificationExcerpt([]byte(`{"message":"` + long + `"}`)); len([]rune(got)) != maxNotificationExcerpt {
		t.Errorf("excerpt = %d characters, want %d", len([]rune(got)), maxNotificationExcerpt)
	}
	if got := notificationExcerpt([]byte(`{"excerpt":"a","message":"b"}`)); got != "a" {
		t.Errorf("excerpt = %q, want a", got)
	}
	for _, d := range []string{``, `{}`, `[1]`, `not json`, `{"n":3}`} {
		if got := notificationExcerpt([]byte(d)); got != "" {
			t.Errorf("excerpt of %q = %q, want empty", d, got)
		}
	}
}
