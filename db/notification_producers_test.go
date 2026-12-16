package db

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	sqlc "github.com/andrewmyhre/huddle/db/sqlc"
)

// The notification producers and resolvers in the participant queries
// (IMM-3437) against Postgres: each statement writes or resolves the row in
// the same statement as the participant change. Runs only where
// HUDDLE_TEST_DATABASE_URL is set (CI).

func (f *activityFixture) notesOf(t *testing.T, user string) []sqlc.ListNotificationsRow {
	t.Helper()
	rows, err := f.q.ListNotifications(context.Background(), sqlc.ListNotificationsParams{UserID: user, IncludeDismissed: true, RowLimit: 50})
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestParticipantWritesProduceAndResolveNotifications(t *testing.T) {
	t.Parallel()
	f := newActivityFixture(t)
	ctx := context.Background()
	id := f.addBy(t, 1, "alice", f.pa1, "idle", 1)

	// An invite writes one open invitation row, in the project's organization.
	if _, err := f.invite(t, id, f.pa1, "bob", "alice"); err != nil {
		t.Fatal(err)
	}
	rows := f.notesOf(t, "bob")
	if len(rows) != 1 || rows[0].Kind != "session_invitation" || rows[0].ActorID != "alice" || rows[0].OrganizationID != f.orgA ||
		rows[0].SessionID != id || rows[0].ResolvedAt.Valid || !strings.HasPrefix(rows[0].DedupeKey, "invite:"+uuidText(id)+":") {
		t.Fatalf("after invite: %+v", rows)
	}
	// A refused repeat (live row) writes nothing.
	if _, err := f.invite(t, id, f.pa1, "bob", "carol"); err != pgx.ErrNoRows {
		t.Fatalf("repeat invite = %v", err)
	}
	if got := f.notesOf(t, "bob"); len(got) != 1 {
		t.Errorf("a repeat invite wrote %d rows, want 1", len(got))
	}
	if got := f.unreadNotifications(t, "bob"); got != 1 {
		t.Errorf("unread = %d, want 1", got)
	}

	// Join resolves it as acted, and the unread count drops.
	if _, err := f.q.JoinSession(ctx, sqlc.JoinSessionParams{SessionID: id, UserID: "bob", AuditID: newTestID(t), ProjectID: f.pa1}); err != nil {
		t.Fatal(err)
	}
	if rows = f.notesOf(t, "bob"); len(rows) != 1 || rows[0].Resolution.String != "acted" || !rows[0].ResolvedAt.Valid {
		t.Fatalf("after join: %+v", rows)
	}
	if got := f.unreadNotifications(t, "bob"); got != 0 {
		t.Errorf("unread after join = %d, want 0", got)
	}

	// Dismiss resolves as acted; a re-invite is a new row; cancel withdraws it.
	if _, err := f.invite(t, id, f.pa1, "carol", "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.q.DismissSessionInvitation(ctx, sqlc.DismissSessionInvitationParams{SessionID: id, UserID: "carol", AuditID: newTestID(t), ProjectID: f.pa1}); err != nil {
		t.Fatal(err)
	}
	if rows = f.notesOf(t, "carol"); len(rows) != 1 || rows[0].Resolution.String != "acted" {
		t.Fatalf("after dismiss: %+v", rows)
	}
	if _, err := f.invite(t, id, f.pa1, "carol", "alice"); err != nil {
		t.Fatal(err)
	}
	if rows = f.notesOf(t, "carol"); len(rows) != 2 {
		t.Fatalf("after a re-invite: %d rows, want 2", len(rows))
	}
	if _, err := f.q.RemoveSessionParticipant(ctx, sqlc.RemoveSessionParticipantParams{SessionID: id, UserID: "carol", Actor: "alice", AuditID: newTestID(t), ProjectID: f.pa1}); err != nil {
		t.Fatal(err)
	}
	open := 0
	for _, r := range f.notesOf(t, "carol") {
		if !r.ResolvedAt.Valid {
			open++
		}
		if r.Resolution.String != "acted" && r.Resolution.String != "withdrawn" {
			t.Errorf("resolution = %q", r.Resolution.String)
		}
	}
	if open != 0 {
		t.Errorf("%d rows still open after the cancel", open)
	}

	// Removing a joined person expires their open mention.
	mention := func(who string, n int32, text string) {
		t.Helper()
		if err := f.q.UpsertMentionNotification(ctx, sqlc.UpsertMentionNotificationParams{
			UserID: who, SessionID: id, ProjectID: f.pa1, ActorID: "alice", MessageN: n, Excerpt: text,
		}); err != nil {
			t.Fatal(err)
		}
	}
	mention("bob", 2, "first")
	mention("bob", 3, "second")
	var mentions []sqlc.ListNotificationsRow
	for _, r := range f.notesOf(t, "bob") {
		if r.Kind == "session_mention" {
			mentions = append(mentions, r)
		}
	}
	if len(mentions) != 1 || !strings.Contains(string(mentions[0].Data), "second") || !strings.Contains(string(mentions[0].Data), `"message_n": 3`) {
		t.Fatalf("two mentions while unread: %+v, want one row carrying the second", mentions)
	}
	// Once read, the next mention is a new row.
	if _, err := f.q.MarkNotificationRead(ctx, sqlc.MarkNotificationReadParams{ID: mentions[0].ID, UserID: "bob"}); err != nil {
		t.Fatal(err)
	}
	mention("bob", 4, "third")
	count := 0
	for _, r := range f.notesOf(t, "bob") {
		if r.Kind == "session_mention" {
			count++
		}
	}
	if count != 2 {
		t.Errorf("mention rows after a read = %d, want 2", count)
	}
	if _, err := f.q.RemoveSessionParticipant(ctx, sqlc.RemoveSessionParticipantParams{SessionID: id, UserID: "bob", Actor: "alice", AuditID: newTestID(t), ProjectID: f.pa1}); err != nil {
		t.Fatal(err)
	}
	for _, r := range f.notesOf(t, "bob") {
		if !r.ResolvedAt.Valid || (r.Kind == "session_mention" && r.Resolution.String != "expired") {
			t.Errorf("after the removal: %+v, want every row resolved, mentions expired", r)
		}
	}
}
