package db

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	sqlc "github.com/andrewmyhre/huddle/db/sqlc"
)

// The notifications routes' queries (IMM-3438, db/query/notifications_routes.sql)
// against Postgres: the readable-set filter, the per-organization count, the
// owner scope and the cursor. Runs only where HUDDLE_TEST_DATABASE_URL is set (CI).

func TestNotificationsRoutesReadableSet(t *testing.T) {
	t.Parallel()
	f := newActivityFixture(t)
	ctx := context.Background()
	sa := f.add(t, 1, f.pa1, "idle", "m", 0)
	sb := f.add(t, 2, f.pb1, "idle", "m", 0)
	na, _ := f.notify(t, "u2", "a", f.orgA, f.pa1, sa)
	nb, _ := f.notify(t, "u2", "b", f.orgB, f.pb1, sb)
	f.notify(t, "u3", "c", f.orgA, f.pa1, sa)
	none := []pgtype.UUID{}
	list := func(p sqlc.ListReadableNotificationsParams) []sqlc.ListReadableNotificationsRow {
		t.Helper()
		p.UserID, p.RowLimit = "u2", 50
		if p.ReadableOrganizationIds == nil {
			p.ReadableOrganizationIds = none
		}
		if p.ReadableProjectIds == nil {
			p.ReadableProjectIds = none
		}
		rows, err := f.q.ListReadableNotifications(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	if got := list(sqlc.ListReadableNotificationsParams{AllProjects: true}); len(got) != 2 {
		t.Errorf("all projects: %d rows, want 2", len(got))
	}
	if got := list(sqlc.ListReadableNotificationsParams{ReadableOrganizationIds: []pgtype.UUID{f.orgB}}); len(got) != 1 || got[0].ID != nb.ID {
		t.Errorf("organization B: %v, want only b", got)
	}
	if got := list(sqlc.ListReadableNotificationsParams{ReadableProjectIds: []pgtype.UUID{f.pa1}}); len(got) != 1 || got[0].ID != na.ID {
		t.Errorf("project A1: %v, want only a", got)
	}
	if got := list(sqlc.ListReadableNotificationsParams{}); len(got) != 0 {
		t.Errorf("nothing readable: %d rows, want 0", len(got))
	}

	// The count is per organization, over the readable set, and read rows do not count.
	count := func(p sqlc.CountReadableUnreadNotificationsParams) map[pgtype.UUID]int64 {
		t.Helper()
		p.UserID = "u2"
		if p.ReadableOrganizationIds == nil {
			p.ReadableOrganizationIds = none
		}
		if p.ReadableProjectIds == nil {
			p.ReadableProjectIds = none
		}
		rows, err := f.q.CountReadableUnreadNotifications(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		m := map[pgtype.UUID]int64{}
		for _, r := range rows {
			m[r.OrganizationID] = r.Unread
		}
		return m
	}
	if got := count(sqlc.CountReadableUnreadNotificationsParams{AllProjects: true}); len(got) != 2 || got[f.orgA] != 1 || got[f.orgB] != 1 {
		t.Errorf("count across organizations = %v, want one each", got)
	}
	if got := count(sqlc.CountReadableUnreadNotificationsParams{ReadableOrganizationIds: []pgtype.UUID{f.orgA}}); len(got) != 1 || got[f.orgA] != 1 {
		t.Errorf("count with only organization A readable = %v", got)
	}

	// One row: the owner's and readable, or no rows.
	get := func(id pgtype.UUID, user string, all bool) error {
		_, err := f.q.GetReadableNotification(ctx, sqlc.GetReadableNotificationParams{ID: id, UserID: user, AllProjects: all, ReadableOrganizationIds: none, ReadableProjectIds: none})
		return err
	}
	if err := get(na.ID, "u2", true); err != nil {
		t.Errorf("own readable row: %v", err)
	}
	if err := get(na.ID, "u3", true); err != pgx.ErrNoRows {
		t.Errorf("another person's row: %v, want ErrNoRows", err)
	}
	if err := get(na.ID, "u2", false); err != pgx.ErrNoRows {
		t.Errorf("an unreadable row: %v, want ErrNoRows", err)
	}

	// Mark all read touches only readable rows.
	n, err := f.q.MarkReadableNotificationsRead(ctx, sqlc.MarkReadableNotificationsReadParams{UserID: "u2", ReadableOrganizationIds: []pgtype.UUID{f.orgA}, ReadableProjectIds: none})
	if err != nil || n != 1 {
		t.Fatalf("mark readable read = %d, %v, want 1", n, err)
	}
	if got := f.unreadNotifications(t, "u2"); got != 1 {
		t.Errorf("unread after = %d, want 1 (the unreadable row is untouched)", got)
	}
}

func TestNotificationsRoutesCursor(t *testing.T) {
	t.Parallel()
	f := newActivityFixture(t)
	ctx := context.Background()
	sa := f.add(t, 1, f.pa1, "idle", "m", 0)
	var ids []pgtype.UUID
	for i, k := range []string{"a", "b", "c"} {
		n, _ := f.notify(t, "u2", k, f.orgA, f.pa1, sa)
		if _, err := f.pool.Exec(ctx, `UPDATE notifications SET created_at = $2 WHERE id = $1`, n.ID, f.t0.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, n.ID)
	}
	rows, err := f.q.ListReadableNotifications(ctx, sqlc.ListReadableNotificationsParams{
		UserID: "u2", AllProjects: true, ReadableOrganizationIds: []pgtype.UUID{}, ReadableProjectIds: []pgtype.UUID{},
		BeforeCreatedAt: pgtype.Timestamptz{Time: f.t0.Add(2 * time.Minute), Valid: true}, RowLimit: 1,
	})
	if err != nil || len(rows) != 1 || rows[0].ID != ids[1] {
		t.Errorf("page before the newest = %v, %v, want the middle row", rows, err)
	}
}
