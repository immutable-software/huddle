package server

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// ListSessionRowData over Postgres (IMM-3303): the last message a person sent
// (a sub-agent's card skipped, an empty prompt skipped, cut to 1000 characters
// in SQL), the joined participants (owner first, then by join time, at most 5)
// and one row per id from one query. Runs where HUDDLE_TEST_DATABASE_URL is set.

func TestListSessionRowDataOverPostgres(t *testing.T) {
	pool := testDBPool(t)
	ctx := context.Background()
	d2 := &labelDB{t: t, ctx: ctx, q: sqlc.New(pool)}
	org, _ := newUUID()
	if _, err := d2.q.CreateOrganization(ctx, sqlc.CreateOrganizationParams{ID: org, Slug: "rowdata", Name: "R", CreatedBy: testSub}); err != nil {
		t.Fatal(err)
	}
	proj, _ := newUUID()
	if _, err := d2.q.CreateProject(ctx, sqlc.CreateProjectParams{ID: proj, Slug: "rowdata", Name: "R", CreatedBy: testSub, OrganizationID: org}); err != nil {
		t.Fatal(err)
	}
	mk := func(createdBy string) pgtype.UUID {
		id, _ := newUUID()
		if _, err := d2.q.CreateSession(ctx, sqlc.CreateSessionParams{ID: id, ProjectID: proj, CreatedBy: createdBy, HarnessKind: LabHarnessClaude, ProviderName: "p", Model: "m", Status: "idle"}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	msg := func(s pgtype.UUID, n int, by, prompt string) {
		t.Helper()
		if _, err := pool.Exec(ctx, `INSERT INTO session_messages (session_id, n, prompt_id, prompt, sent_at, created_by) VALUES ($1, $2, $3, $4, now(), $5)`, s, n, fmt.Sprintf("p%d", n), prompt, by); err != nil {
			t.Fatal(err)
		}
	}
	join := func(s pgtype.UUID, user string, secs int) {
		t.Helper()
		if _, err := pool.Exec(ctx, `INSERT INTO session_participants (session_id, user_id, role, state, joined_at) VALUES ($1, $2, 'participant', 'joined', now() + make_interval(secs => $3))`, s, user, secs); err != nil {
			t.Fatal(err)
		}
	}

	busy := mk("owner-u") // the starter gets the owner row from the sessions trigger
	msg(busy, 1, "owner-u", "first")
	msg(busy, 2, "alice", "the last "+strings.Repeat("é", 1200))
	msg(busy, 3, "subagent:"+uuidString(busy), "result card")
	msg(busy, 4, "alice", "")
	for i := 1; i <= 6; i++ {
		join(busy, fmt.Sprintf("a%d", 7-i), i) // a6 joins first, a1 last
	}
	if _, err := pool.Exec(ctx, `INSERT INTO session_participants (session_id, user_id, role, state) VALUES ($1, 'invitee', 'participant', 'invited')`, busy); err != nil {
		t.Fatal(err)
	}
	quiet := mk("token:ci") // a token starts it: no owner row, no messages
	onlyCard := mk("solo")
	msg(onlyCard, 1, "subagent:x", "card")

	rows, err := d2.q.ListSessionRowData(ctx, []pgtype.UUID{busy, quiet, onlyCard})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want one per id", len(rows))
	}
	by := map[pgtype.UUID]sqlc.ListSessionRowDataRow{}
	for _, r := range rows {
		by[r.SessionID] = r
	}
	b := by[busy]
	if want := "the last " + strings.Repeat("é", 1000-len("the last ")); b.LastMessage != want {
		t.Errorf("busy last_message has %d characters, want the 1000-character cut of message 2", len([]rune(b.LastMessage)))
	}
	if want := []string{"owner-u", "a6", "a5", "a4", "a3"}; !slices.Equal(b.ParticipantIds, want) {
		t.Errorf("busy participants = %v, want %v", b.ParticipantIds, want)
	}
	if q := by[quiet]; q.LastMessage != "" || len(q.ParticipantIds) != 0 {
		t.Errorf("quiet = %+v", q)
	}
	if o := by[onlyCard]; o.LastMessage != "" || !slices.Equal(o.ParticipantIds, []string{"solo"}) {
		t.Errorf("onlyCard = %+v", o)
	}
}
