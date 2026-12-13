package server

import (
	"context"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// Labels over Postgres (IMM-3301): the unique name per project (ignoring
// case), the CHECKs, the same-project rule of an attach, the bulk attach and
// the cascades of a label delete and a session delete. Runs where
// HUDDLE_TEST_DATABASE_URL is set.

type labelDB struct {
	t            *testing.T
	ctx          context.Context
	q            *sqlc.Queries
	projA, projB pgtype.UUID
}

func newLabelDB(t *testing.T) *labelDB {
	t.Helper()
	pool := testDBPool(t)
	d := &labelDB{t: t, ctx: context.Background(), q: sqlc.New(pool)}
	org, _ := newUUID()
	if _, err := d.q.CreateOrganization(d.ctx, sqlc.CreateOrganizationParams{ID: org, Slug: "labels", Name: "A", CreatedBy: testSub}); err != nil {
		t.Fatal(err)
	}
	mk := func(slug string) pgtype.UUID {
		id, _ := newUUID()
		if _, err := d.q.CreateProject(d.ctx, sqlc.CreateProjectParams{ID: id, Slug: slug, Name: slug, CreatedBy: testSub, OrganizationID: org}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	d.projA, d.projB = mk("labels-a"), mk("labels-b")
	return d
}

func (d *labelDB) session(project pgtype.UUID) pgtype.UUID {
	d.t.Helper()
	id, _ := newUUID()
	if _, err := d.q.CreateSession(d.ctx, sqlc.CreateSessionParams{ID: id, ProjectID: project, CreatedBy: "u", HarnessKind: LabHarnessClaude, ProviderName: "p", Model: "m", Status: "idle"}); err != nil {
		d.t.Fatal(err)
	}
	return id
}

func (d *labelDB) label(project pgtype.UUID, name, color string) (sqlc.Label, error) {
	id, _ := newUUID()
	return d.q.CreateLabel(d.ctx, sqlc.CreateLabelParams{ID: id, ProjectID: project, Name: name, Color: color})
}

func (d *labelDB) must(project pgtype.UUID, name, color string) sqlc.Label {
	d.t.Helper()
	l, err := d.label(project, name, color)
	if err != nil {
		d.t.Fatal(err)
	}
	return l
}

func (d *labelDB) on(session pgtype.UUID) []string {
	d.t.Helper()
	rows, err := d.q.ListLabelsOfSessions(d.ctx, []pgtype.UUID{session})
	if err != nil {
		d.t.Fatal(err)
	}
	var out []string
	for _, r := range rows {
		out = append(out, r.Name)
	}
	return out
}

func TestLabelNameIsUniquePerProject(t *testing.T) {
	d := newLabelDB(t)
	d.must(d.projA, "Bug", "red")
	for _, name := range []string{"Bug", "bug", "BUG"} {
		if _, err := d.label(d.projA, name, "blue"); !isUniqueViolation(err) {
			t.Errorf("a second %q in the project = %v, want a unique violation", name, err)
		}
	}
	// The same name in another project is a different label.
	d.must(d.projB, "Bug", "red")
	// Renaming onto a taken name is refused; a label may keep its own name.
	other := d.must(d.projA, "docs", "teal")
	if _, err := d.q.UpdateLabel(d.ctx, sqlc.UpdateLabelParams{ProjectID: d.projA, ID: other.ID, Name: "bug", Color: "teal"}); !isUniqueViolation(err) {
		t.Errorf("rename onto a taken name = %v, want a unique violation", err)
	}
	if _, err := d.q.UpdateLabel(d.ctx, sqlc.UpdateLabelParams{ProjectID: d.projA, ID: other.ID, Name: "docs", Color: "pink"}); err != nil {
		t.Errorf("recolour = %v", err)
	}
	// The CHECKs hold what the routes check.
	for name, args := range map[string][2]string{"blank": {"", "red"}, "padded": {" x", "red"}, "long": {"0123456789012345678901234567890123456789x", "red"}, "hex": {"hex", "#ff0000"}, "unknown colour": {"unk", "magenta"}} {
		if _, err := d.label(d.projA, args[0], args[1]); err == nil {
			t.Errorf("%s: the table took %q, %q", name, args[0], args[1])
		}
	}
}

func TestLabelAttachBulkAndSameProject(t *testing.T) {
	d := newLabelDB(t)
	bug := d.must(d.projA, "bug", "red")
	s1, s2, foreign := d.session(d.projA), d.session(d.projA), d.session(d.projB)
	n, err := d.q.AttachLabelToSessions(d.ctx, sqlc.AttachLabelToSessionsParams{LabelID: bug.ID, ProjectID: d.projA, SessionIds: []pgtype.UUID{s1, s2, foreign}})
	if err != nil {
		t.Fatal(err)
	}
	// The session of the other project is skipped, not labelled.
	if n != 2 || len(d.on(foreign)) != 0 {
		t.Errorf("bulk attached %d, foreign session has %v; want 2 and none", n, d.on(foreign))
	}
	if n, _ = d.q.AttachLabelToSessions(d.ctx, sqlc.AttachLabelToSessionsParams{LabelID: bug.ID, ProjectID: d.projA, SessionIds: []pgtype.UUID{s1, s2}}); n != 0 {
		t.Errorf("a repeat attached %d, want 0", n)
	}
	// Another project's label cannot be put on this project's session.
	theirs := d.must(d.projB, "theirs", "blue")
	if n, _ = d.q.AttachLabelToSessions(d.ctx, sqlc.AttachLabelToSessionsParams{LabelID: theirs.ID, ProjectID: d.projA, SessionIds: []pgtype.UUID{s1}}); n != 0 {
		t.Errorf("attached another project's label: %d", n)
	}
	if _, err := d.q.GetProjectLabel(d.ctx, sqlc.GetProjectLabelParams{ProjectID: d.projA, ID: theirs.ID}); err == nil {
		t.Error("read another project's label")
	}
	if n, err = d.q.DetachLabelFromSession(d.ctx, sqlc.DetachLabelFromSessionParams{SessionID: s1, LabelID: bug.ID, ProjectID: d.projA}); err != nil || n != 1 {
		t.Errorf("detach = %d, %v", n, err)
	}
	if got := d.on(s1); len(got) != 0 {
		t.Errorf("labels after detach = %v", got)
	}
}

func TestLabelDeleteAndSessionDeleteCascade(t *testing.T) {
	d := newLabelDB(t)
	bug, docs := d.must(d.projA, "bug", "red"), d.must(d.projA, "docs", "teal")
	s1, s2 := d.session(d.projA), d.session(d.projA)
	for _, l := range []sqlc.Label{bug, docs} {
		if _, err := d.q.AttachLabelToSessions(d.ctx, sqlc.AttachLabelToSessionsParams{LabelID: l.ID, ProjectID: d.projA, SessionIds: []pgtype.UUID{s1, s2}}); err != nil {
			t.Fatal(err)
		}
	}
	if got := d.on(s1); !slices.Equal(got, []string{"bug", "docs"}) {
		t.Fatalf("labels = %v", got)
	}
	// Another project's delete of the id is no row, and drops nothing.
	if n, _ := d.q.DeleteLabel(d.ctx, sqlc.DeleteLabelParams{ProjectID: d.projB, ID: bug.ID}); n != 0 {
		t.Errorf("deleted a label through another project: %d", n)
	}
	if n, err := d.q.DeleteLabel(d.ctx, sqlc.DeleteLabelParams{ProjectID: d.projA, ID: bug.ID}); err != nil || n != 1 {
		t.Fatalf("delete = %d, %v", n, err)
	}
	for _, s := range []pgtype.UUID{s1, s2} {
		if got := d.on(s); !slices.Equal(got, []string{"docs"}) {
			t.Errorf("labels after the label's delete = %v, want [docs]", got)
		}
	}
	// A session's delete takes its label rows; the label stays.
	if n, err := d.q.DeleteSession(d.ctx, sqlc.DeleteSessionParams{ID: s1, ProjectID: d.projA}); err != nil || n != 1 {
		t.Fatalf("delete session = %d, %v", n, err)
	}
	if got := d.on(s1); len(got) != 0 {
		t.Errorf("labels of a deleted session = %v", got)
	}
	if got := d.on(s2); !slices.Equal(got, []string{"docs"}) {
		t.Errorf("the other session's labels = %v", got)
	}
	rows, err := d.q.ListProjectLabels(d.ctx, d.projA)
	if err != nil || len(rows) != 1 || rows[0].Name != "docs" {
		t.Errorf("project labels = %v, %v", rows, err)
	}
}
