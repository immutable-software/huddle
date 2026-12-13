package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// Labels (IMM-3301) against the in-memory store: the permissions, attach and
// detach, the bulk attach, the name rule, the colour palette and the delete
// dropping the label from its sessions. The Postgres rules (the unique index,
// the cascades, the same-project key) are in labels_db_test.go.

// The label fake. memConvDB.mu guards it.

func (m *memConvDB) ListProjectLabels(_ context.Context, project pgtype.UUID) ([]sqlc.Label, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []sqlc.Label
	for _, l := range m.labels {
		if l.ProjectID == project {
			out = append(out, l)
		}
	}
	slices.SortFunc(out, func(a, b sqlc.Label) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out, nil
}

func (m *memConvDB) GetProjectLabel(_ context.Context, arg sqlc.GetProjectLabelParams) (sqlc.Label, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if l, ok := m.labels[arg.ID]; ok && l.ProjectID == arg.ProjectID {
		return l, nil
	}
	return sqlc.Label{}, pgx.ErrNoRows
}

// nameTaken is the unique index on (project_id, lower(name)).
func (m *memConvDB) nameTaken(project, except pgtype.UUID, name string) bool {
	for _, l := range m.labels {
		if l.ProjectID == project && l.ID != except && strings.EqualFold(l.Name, name) {
			return true
		}
	}
	return false
}

func (m *memConvDB) CreateLabel(_ context.Context, arg sqlc.CreateLabelParams) (sqlc.Label, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.nameTaken(arg.ProjectID, pgtype.UUID{}, arg.Name) {
		return sqlc.Label{}, &pgconn.PgError{Code: "23505"}
	}
	if m.labels == nil {
		m.labels = map[pgtype.UUID]sqlc.Label{}
	}
	l := sqlc.Label{ID: arg.ID, ProjectID: arg.ProjectID, Name: arg.Name, Color: arg.Color}
	m.labels[arg.ID] = l
	return l, nil
}

func (m *memConvDB) UpdateLabel(_ context.Context, arg sqlc.UpdateLabelParams) (sqlc.Label, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok := m.labels[arg.ID]
	if !ok || l.ProjectID != arg.ProjectID {
		return sqlc.Label{}, pgx.ErrNoRows
	}
	if m.nameTaken(arg.ProjectID, arg.ID, arg.Name) {
		return sqlc.Label{}, &pgconn.PgError{Code: "23505"}
	}
	l.Name, l.Color = arg.Name, arg.Color
	m.labels[arg.ID] = l
	return l, nil
}

func (m *memConvDB) DeleteLabel(_ context.Context, arg sqlc.DeleteLabelParams) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok := m.labels[arg.ID]
	if !ok || l.ProjectID != arg.ProjectID {
		return 0, nil
	}
	delete(m.labels, arg.ID)
	for k := range m.sessionLabels {
		if k[1] == arg.ID {
			delete(m.sessionLabels, k)
		}
	}
	return 1, nil
}

func (m *memConvDB) AttachLabelToSessions(_ context.Context, arg sqlc.AttachLabelToSessionsParams) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sessionLabels == nil {
		m.sessionLabels = map[[2]pgtype.UUID]bool{}
	}
	var n int64
	for _, id := range arg.SessionIds {
		k := [2]pgtype.UUID{id, arg.LabelID}
		if !m.sessionLabels[k] {
			m.sessionLabels[k] = true
			n++
		}
	}
	return n, nil
}

func (m *memConvDB) DetachLabelFromSession(_ context.Context, arg sqlc.DetachLabelFromSessionParams) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := [2]pgtype.UUID{arg.SessionID, arg.LabelID}
	if !m.sessionLabels[k] {
		return 0, nil
	}
	delete(m.sessionLabels, k)
	return 1, nil
}

func (m *memConvDB) ListLabelsOfSessions(_ context.Context, ids []pgtype.UUID) ([]sqlc.ListLabelsOfSessionsRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []sqlc.ListLabelsOfSessionsRow
	for _, id := range ids {
		for k := range m.sessionLabels {
			if k[0] != id {
				continue
			}
			l := m.labels[k[1]]
			out = append(out, sqlc.ListLabelsOfSessionsRow{SessionID: id, ID: l.ID, Name: l.Name, Color: l.Color})
		}
	}
	slices.SortFunc(out, func(a, b sqlc.ListLabelsOfSessionsRow) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out, nil
}

// labelRig is the participants rig with a label manager (lena: reads and
// patches sessions, a Contributor's grants) beside the plain member bob, who
// holds the read but not the patch, and dave, who holds nothing.
type labelRig struct{ *partRig }

const lena = "user-lena"

func newLabelRig(t *testing.T) *labelRig {
	t.Helper()
	rig := newPartRig(t)
	rig.authz.setFor(lena, grantsIn(rig.project, convCreate, convRead, convPatch, msgCreate, msgRead))
	rig.authz.setFor(bob, grantsIn(rig.project, convRead, msgRead))
	id, err := rig.sessions.Create(context.Background(), SessionTTL, sessionData(&Session{UserID: lena}))
	if err != nil {
		t.Fatal(err)
	}
	rig.cookies[lena] = id
	return &labelRig{rig}
}

func (rig *labelRig) path(tmpl, label, session string) string {
	p := strings.Replace(convPath(tmpl, rig.project, ""), "{labelID}", label, 1)
	return strings.Replace(p, "{sessionID}", session, 1)
}

// create makes a label as lena and answers it.
func (rig *labelRig) create(t *testing.T, name, color string) Label {
	t.Helper()
	b, _ := json.Marshal(map[string]string{"name": name, "color": color})
	rec := rig.as(t, lena, http.MethodPost, rig.path(ProjectLabelsPath, "", ""), string(b))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create label %q = %d: %s", name, rec.Code, rec.Body)
	}
	var out LabelOutput
	if err := json.Unmarshal(rec.Body.Bytes(), &out.Body); err != nil {
		t.Fatal(err)
	}
	return out.Body.Label
}

func (rig *labelRig) list(t *testing.T, user string) []Label {
	t.Helper()
	rec := rig.as(t, user, http.MethodGet, rig.path(ProjectLabelsPath, "", ""), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list labels = %d: %s", rec.Code, rec.Body)
	}
	var out ListLabelsOutput
	if err := json.Unmarshal(rec.Body.Bytes(), &out.Body); err != nil {
		t.Fatal(err)
	}
	return out.Body.Labels
}

// listed is the labels the session list shows on the session, by name.
func (rig *labelRig) listed(t *testing.T, user, session string) []string {
	t.Helper()
	rec := rig.as(t, user, http.MethodGet, convPath(ConversationsPath, rig.project, ""), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list sessions = %d: %s", rec.Code, rec.Body)
	}
	var out ListConversationsOutput
	if err := json.Unmarshal(rec.Body.Bytes(), &out.Body); err != nil {
		t.Fatal(err)
	}
	for _, c := range out.Body.Sessions {
		if c.ID == session {
			names := []string{}
			for _, l := range c.Labels {
				names = append(names, l.Name+":"+l.Color)
			}
			return names
		}
	}
	t.Fatalf("session %s not in the list", session)
	return nil
}

func (rig *labelRig) status(t *testing.T, user, method, tmpl, label, session, body string) int {
	t.Helper()
	return rig.as(t, user, method, rig.path(tmpl, label, session), body).Code
}

func TestLabelWritesNeedTheMemberPatchRight(t *testing.T) {
	rig := newLabelRig(t)
	l := rig.create(t, "bug", "red")
	body := `{"name":"other","color":"blue"}`
	for _, user := range []string{bob, dave} {
		if c := rig.status(t, user, http.MethodPost, ProjectLabelsPath, "", "", body); c != http.StatusForbidden {
			t.Errorf("create as %s = %d, want 403", user, c)
		}
		if c := rig.status(t, user, http.MethodPatch, ProjectLabelPath, l.ID, "", body); c != http.StatusForbidden {
			t.Errorf("patch as %s = %d, want 403", user, c)
		}
		if c := rig.status(t, user, http.MethodDelete, ProjectLabelPath, l.ID, "", ""); c != http.StatusForbidden {
			t.Errorf("delete as %s = %d, want 403", user, c)
		}
	}
	// Whoever reads the sessions reads the labels; one who holds nothing does not.
	if got := rig.list(t, bob); len(got) != 1 || got[0].Name != "bug" {
		t.Errorf("labels as bob = %v", got)
	}
	if rec := rig.as(t, dave, http.MethodGet, rig.path(ProjectLabelsPath, "", ""), ""); rec.Code != http.StatusForbidden {
		t.Errorf("list as dave = %d, want 403", rec.Code)
	}
	if got := rig.list(t, lena); len(got) != 1 {
		t.Errorf("a refused write changed the labels: %v", got)
	}
}

func TestLabellingASessionNeedsThePatchRight(t *testing.T) {
	rig := newLabelRig(t)
	l := rig.create(t, "bug", "red")
	id := rig.started(t) // alice's
	// bob holds the read only: he sees alice's session but cannot label it or take a label off.
	if c := rig.status(t, bob, http.MethodPut, SessionLabelPath, l.ID, id, ""); c != http.StatusForbidden {
		t.Fatalf("attach as bob = %d, want 403", c)
	}
	if c := rig.status(t, bob, http.MethodDelete, SessionLabelPath, l.ID, id, ""); c != http.StatusForbidden {
		t.Errorf("detach as bob = %d, want 403", c)
	}
	if got := rig.listed(t, alice, id); len(got) != 0 {
		t.Fatalf("a refused attach labelled the session: %v", got)
	}
	// lena may edit sessions, so she labels it; idempotent.
	if c := rig.status(t, lena, http.MethodPut, SessionLabelPath, l.ID, id, ""); c != http.StatusNoContent {
		t.Fatalf("attach as lena = %d, want 204", c)
	}
	if got := rig.listed(t, alice, id); !slices.Equal(got, []string{"bug:red"}) {
		t.Fatalf("labels = %v", got)
	}
	if c := rig.status(t, lena, http.MethodPut, SessionLabelPath, l.ID, id, ""); c != http.StatusNoContent {
		t.Errorf("second attach = %d, want 204", c)
	}
	// dave cannot see the session, so cannot label it or take a label off.
	if c := rig.status(t, dave, http.MethodPut, SessionLabelPath, l.ID, id, ""); c != http.StatusForbidden {
		t.Errorf("attach as dave = %d, want 403", c)
	}
	if c := rig.status(t, dave, http.MethodDelete, SessionLabelPath, l.ID, id, ""); c != http.StatusForbidden {
		t.Errorf("detach as dave = %d, want 403", c)
	}
	if c := rig.status(t, lena, http.MethodDelete, SessionLabelPath, l.ID, id, ""); c != http.StatusNoContent {
		t.Fatalf("detach as lena = %d, want 204", c)
	}
	if c := rig.status(t, lena, http.MethodDelete, SessionLabelPath, l.ID, id, ""); c != http.StatusNoContent {
		t.Errorf("second detach = %d, want 204", c)
	}
	if got := rig.listed(t, alice, id); len(got) != 0 {
		t.Errorf("labels after detach = %v", got)
	}
}

// TestOwnOnlyLabellingAnswers404 calls the handlers as a caller marked
// own-only (the guard's mark for a caller who passed only a ReadOwn variant).
// Patch has no own variant, so no HTTP caller reaches these with the mark;
// the handlers' own check is still what keeps another's session unlabelled.
func TestOwnOnlyLabellingAnswers404(t *testing.T) {
	rig := newLabelRig(t)
	l := rig.create(t, "bug", "red")
	id := rig.started(t) // alice's
	in := &SessionLabelInput{ProjectID: rig.project, SessionID: id, LabelID: l.ID}
	bobOwn := noteRequestSession(noteOwnOnly(context.Background()), &Session{UserID: bob})
	if _, err := rig.api.AttachLabel(bobOwn, in); errStatus(err) != http.StatusNotFound {
		t.Fatalf("own-only attach to another's session = %v, want 404", err)
	}
	bulk := &AttachLabelBulkInput{ProjectID: rig.project, LabelID: l.ID}
	bulk.Body.SessionIDs = []string{id}
	if _, err := rig.api.AttachLabelBulk(bobOwn, bulk); errStatus(err) != http.StatusNotFound {
		t.Fatalf("own-only bulk attach to another's session = %v, want 404", err)
	}
	if _, err := rig.api.DetachLabel(bobOwn, in); errStatus(err) != http.StatusNotFound {
		t.Errorf("own-only detach from another's session = %v, want 404", err)
	}
	rig.db.mu.Lock()
	written := len(rig.db.sessionLabels)
	rig.db.mu.Unlock()
	if written != 0 {
		t.Fatalf("refused label calls wrote %d session labels", written)
	}
	// Its own session is labelled as usual.
	aliceOwn := noteRequestSession(noteOwnOnly(context.Background()), &Session{UserID: alice})
	if _, err := rig.api.AttachLabel(aliceOwn, in); err != nil {
		t.Fatalf("own-only attach to its own session = %v", err)
	}
	if got := rig.listed(t, alice, id); !slices.Equal(got, []string{"bug:red"}) {
		t.Errorf("labels = %v", got)
	}
}

func TestAttachNamesRealSessionsAndLabels(t *testing.T) {
	rig := newLabelRig(t)
	l := rig.create(t, "bug", "red")
	id := rig.started(t)
	none := "00000000-0000-4000-8000-000000000001"
	if c := rig.status(t, lena, http.MethodPut, SessionLabelPath, none, id, ""); c != http.StatusNotFound {
		t.Errorf("attach an unknown label = %d, want 404", c)
	}
	if c := rig.status(t, lena, http.MethodPut, SessionLabelPath, l.ID, none, ""); c != http.StatusNotFound {
		t.Errorf("attach to an unknown session = %d, want 404", c)
	}
	// A label of another project is no label here.
	other, _ := newUUID()
	rig.db.mu.Lock()
	rig.db.labels = map[pgtype.UUID]sqlc.Label{other: {ID: other, ProjectID: mustUUID(t, none), Name: "x", Color: "red"}}
	rig.db.mu.Unlock()
	if c := rig.status(t, lena, http.MethodPut, SessionLabelPath, uuidString(other), id, ""); c != http.StatusNotFound {
		t.Errorf("attach another project's label = %d, want 404", c)
	}
}

func TestBulkAttachIsAllOrNone(t *testing.T) {
	rig := newLabelRig(t)
	l := rig.create(t, "bug", "red")
	a, b := rig.started(t), rig.started(t)
	body := func(ids ...string) string {
		j, _ := json.Marshal(map[string][]string{"session_ids": ids})
		return string(j)
	}
	rec := rig.as(t, lena, http.MethodPost, rig.path(ProjectLabelSessionsPath, l.ID, ""), body(a, b, a))
	if rec.Code != http.StatusOK {
		t.Fatalf("bulk attach = %d: %s", rec.Code, rec.Body)
	}
	var out AttachLabelBulkOutput
	if err := json.Unmarshal(rec.Body.Bytes(), &out.Body); err != nil || out.Body.Attached != 2 {
		t.Fatalf("attached = %d (%v), want 2", out.Body.Attached, err)
	}
	for _, id := range []string{a, b} {
		if got := rig.listed(t, alice, id); !slices.Equal(got, []string{"bug:red"}) {
			t.Errorf("labels of %s = %v", id, got)
		}
	}
	// Again: nothing is new.
	rec = rig.as(t, lena, http.MethodPost, rig.path(ProjectLabelSessionsPath, l.ID, ""), body(a, b))
	if err := json.Unmarshal(rec.Body.Bytes(), &out.Body); err != nil || out.Body.Attached != 0 {
		t.Errorf("repeat attached = %d (%v), want 0", out.Body.Attached, err)
	}
	// One unknown session fails the whole call, labelling none.
	l2 := rig.create(t, "later", "blue")
	none := "00000000-0000-4000-8000-000000000001"
	if c := rig.as(t, lena, http.MethodPost, rig.path(ProjectLabelSessionsPath, l2.ID, ""), body(a, none)).Code; c != http.StatusNotFound {
		t.Errorf("bulk with an unknown session = %d, want 404", c)
	}
	if got := rig.listed(t, alice, a); !slices.Equal(got, []string{"bug:red"}) {
		t.Errorf("a failed bulk attach labelled: %v", got)
	}
	// The permission is Patch: bob (read only) and dave are refused; an empty list is 422.
	for _, user := range []string{bob, dave} {
		if c := rig.as(t, user, http.MethodPost, rig.path(ProjectLabelSessionsPath, l.ID, ""), body(a)).Code; c != http.StatusForbidden {
			t.Errorf("bulk as %s = %d, want 403", user, c)
		}
	}
	if c := rig.as(t, lena, http.MethodPost, rig.path(ProjectLabelSessionsPath, l.ID, ""), body()).Code; c != http.StatusUnprocessableEntity {
		t.Errorf("bulk with no sessions = %d, want 422", c)
	}
}

func TestLabelNamesAndColours(t *testing.T) {
	rig := newLabelRig(t)
	l := rig.create(t, "  Bug  ", "red")
	if l.Name != "Bug" {
		t.Errorf("name = %q, want it trimmed", l.Name)
	}
	post := func(name, color string) int {
		b, _ := json.Marshal(map[string]string{"name": name, "color": color})
		return rig.status(t, lena, http.MethodPost, ProjectLabelsPath, "", "", string(b))
	}
	for name, want := range map[string]int{"bug": http.StatusConflict, "BUG": http.StatusConflict, "": http.StatusUnprocessableEntity, "   ": http.StatusUnprocessableEntity, strings.Repeat("x", 41): http.StatusUnprocessableEntity, "a\nb": http.StatusUnprocessableEntity} {
		if c := post(name, "blue"); c != want {
			t.Errorf("create %q = %d, want %d", name, c, want)
		}
	}
	for _, color := range []string{"#ff0000", "RED", "", "magenta"} {
		if c := post("fresh", color); c != http.StatusUnprocessableEntity {
			t.Errorf("create with colour %q = %d, want 422", color, c)
		}
	}
	for _, color := range labelColors {
		if c := post("c-"+color, color); c != http.StatusCreated {
			t.Errorf("create with colour %q = %d, want 201", color, c)
		}
	}
	// Rename and recolour; the other field is kept; a taken name is 409; the same label's own name is fine.
	other := rig.create(t, "docs", "teal")
	patch := func(id, body string) *Label {
		rec := rig.as(t, lena, http.MethodPatch, rig.path(ProjectLabelPath, id, ""), body)
		if rec.Code != http.StatusOK {
			return nil
		}
		var out LabelOutput
		_ = json.Unmarshal(rec.Body.Bytes(), &out.Body)
		return &out.Body.Label
	}
	if got := patch(other.ID, `{"color":"pink"}`); got == nil || got.Name != "docs" || got.Color != "pink" {
		t.Errorf("recolour = %+v", got)
	}
	if got := patch(other.ID, `{"name":"Docs"}`); got == nil || got.Name != "Docs" || got.Color != "pink" {
		t.Errorf("rename = %+v", got)
	}
	if got := patch(other.ID, `{"name":"bug"}`); got != nil {
		t.Errorf("rename onto a taken name succeeded: %+v", got)
	}
	if c := rig.status(t, lena, http.MethodPatch, ProjectLabelPath, other.ID, "", `{"color":"nope"}`); c != http.StatusUnprocessableEntity {
		t.Errorf("patch with a bad colour = %d, want 422", c)
	}
	if c := rig.status(t, lena, http.MethodPatch, ProjectLabelPath, "00000000-0000-4000-8000-000000000001", "", `{"color":"red"}`); c != http.StatusNotFound {
		t.Errorf("patch an unknown label = %d, want 404", c)
	}
}

func TestDeletingALabelTakesItOffItsSessions(t *testing.T) {
	rig := newLabelRig(t)
	keep, drop := rig.create(t, "keep", "green"), rig.create(t, "drop", "red")
	id := rig.started(t)
	for _, l := range []Label{keep, drop} {
		if c := rig.status(t, lena, http.MethodPut, SessionLabelPath, l.ID, id, ""); c != http.StatusNoContent {
			t.Fatalf("attach = %d", c)
		}
	}
	if got := rig.listed(t, alice, id); !slices.Equal(got, []string{"drop:red", "keep:green"}) {
		t.Fatalf("labels = %v", got)
	}
	if c := rig.status(t, lena, http.MethodDelete, ProjectLabelPath, drop.ID, "", ""); c != http.StatusNoContent {
		t.Fatalf("delete = %d", c)
	}
	if got := rig.listed(t, alice, id); !slices.Equal(got, []string{"keep:green"}) {
		t.Errorf("labels after delete = %v", got)
	}
	if got := rig.list(t, bob); len(got) != 1 || got[0].ID != keep.ID {
		t.Errorf("project labels after delete = %v", got)
	}
	if c := rig.status(t, lena, http.MethodDelete, ProjectLabelPath, drop.ID, "", ""); c != http.StatusNotFound {
		t.Errorf("second delete = %d, want 404", c)
	}
}

func TestLabelsPerProjectAreCapped(t *testing.T) {
	rig := newLabelRig(t)
	for i := 0; i < maxLabelsPerProject; i++ {
		rig.create(t, fmt.Sprintf("label %03d", i), "blue")
	}
	body := `{"name":"one too many","color":"red"}`
	rec := rig.as(t, lena, http.MethodPost, rig.path(ProjectLabelsPath, "", ""), body)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "at most 200 labels") {
		t.Fatalf("label 201 = %d: %s, want 422 naming the cap", rec.Code, rec.Body)
	}
	if got := rig.list(t, lena); len(got) != maxLabelsPerProject {
		t.Errorf("labels after the refused create = %d, want %d", len(got), maxLabelsPerProject)
	}
	// Deleting one makes room again.
	if c := rig.status(t, lena, http.MethodDelete, ProjectLabelPath, rig.list(t, lena)[0].ID, "", ""); c != http.StatusNoContent {
		t.Fatalf("delete = %d", c)
	}
	if c := rig.as(t, lena, http.MethodPost, rig.path(ProjectLabelsPath, "", ""), body).Code; c != http.StatusCreated {
		t.Errorf("create after a delete = %d, want 201", c)
	}
}

// TestActivityRowsCarryTheirLabels (IMM-3302): the Activity listing gives each
// session's labels, from one read for the page, and omits them when empty.
func TestActivityRowsCarryTheirLabels(t *testing.T) {
	t.Parallel()
	rig := newActivityRig(t, &sessionPlan{})
	tagged := rig.stored(t, rig.project, SessionIdle, "claude-test", activityT0)
	bare := rig.stored(t, rig.project, SessionIdle, "claude-test", activityT0.Add(time.Second))
	p := mustUUID(t, rig.project)
	zeta := mustUUID(t, "00000000-0000-4000-8000-0000000000a1")
	alpha := mustUUID(t, "00000000-0000-4000-8000-0000000000a2")
	rig.db.mu.Lock()
	rig.db.labels = map[pgtype.UUID]sqlc.Label{
		zeta:  {ID: zeta, ProjectID: p, Name: "zeta", Color: "red"},
		alpha: {ID: alpha, ProjectID: p, Name: "Alpha", Color: "blue"},
	}
	rig.db.sessionLabels = map[[2]pgtype.UUID]bool{
		{mustUUID(t, tagged), zeta}:  true,
		{mustUUID(t, tagged), alpha}: true,
	}
	rig.db.mu.Unlock()

	var got, none *ActivitySession
	ss := rig.list(t, "?status=idle")
	for i := range ss {
		switch ss[i].ID {
		case tagged:
			got = &ss[i]
		case bare:
			none = &ss[i]
		}
	}
	if got == nil || none == nil {
		t.Fatalf("sessions missing: %+v", ss)
	}
	if len(got.Labels) != 2 || got.Labels[0].Name != "Alpha" || got.Labels[0].Color != "blue" || got.Labels[1].Name != "zeta" {
		t.Errorf("labels = %+v, want Alpha then zeta", got.Labels)
	}
	if len(none.Labels) != 0 {
		t.Errorf("a session with no label has %+v", none.Labels)
	}
	rec := rig.do(t, http.MethodGet, ActivityPath+"?status=idle", "")
	var raw struct {
		Sessions []map[string]any `json:"sessions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	for _, s := range raw.Sessions {
		if _, has := s["labels"]; has != (s["id"] == tagged) {
			t.Errorf("labels key on %v: present = %v", s["id"], has)
		}
	}
}
