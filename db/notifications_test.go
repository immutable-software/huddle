package db

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	sqlc "github.com/andrewmyhre/huddle/db/sqlc"
)

// The notifications table and its queries (IMM-3436, migration 000144)
// against Postgres. Runs only where HUDDLE_TEST_DATABASE_URL is set (CI).

func (f *activityFixture) notify(t *testing.T, user, key string, org, project, session pgtype.UUID) (sqlc.Notification, bool) {
	t.Helper()
	n, err := f.q.InsertNotification(context.Background(), sqlc.InsertNotificationParams{
		UserID: user, Kind: "session_invitation", OrganizationID: org, ProjectID: project, SessionID: session,
		ActorID: "u1", DedupeKey: key, Data: []byte(`{}`),
	})
	if err == pgx.ErrNoRows {
		return n, false
	}
	if err != nil {
		t.Fatalf("InsertNotification: %v", err)
	}
	return n, true
}

func (f *activityFixture) unreadNotifications(t *testing.T, user string) int64 {
	t.Helper()
	c, err := f.q.CountUnreadNotifications(context.Background(), user)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestNotificationsInsertDedupeAndCount(t *testing.T) {
	t.Parallel()
	f := newActivityFixture(t)
	sa := f.add(t, 1, f.pa1, "idle", "m", 0)
	sb := f.add(t, 2, f.pb1, "idle", "m", 0)
	if _, ok := f.notify(t, "u2", "k1", f.orgA, f.pa1, sa); !ok {
		t.Fatal("first insert returned no row")
	}
	if _, ok := f.notify(t, "u2", "k1", f.orgA, f.pa1, sa); ok {
		t.Error("the same dedupe key inserted a second row")
	}
	if _, ok := f.notify(t, "u3", "k1", f.orgA, f.pa1, sa); !ok {
		t.Error("another person's same key was refused")
	}
	f.notify(t, "u2", "k2", f.orgB, f.pb1, sb)
	// The count is the total across organizations (IMM-3435 decision 5).
	if got := f.unreadNotifications(t, "u2"); got != 2 {
		t.Errorf("unread = %d, want 2 across both organizations", got)
	}
	if got := f.unreadNotifications(t, "nobody"); got != 0 {
		t.Errorf("unread for a stranger = %d, want 0", got)
	}
	if _, err := f.pool.Exec(context.Background(),
		`INSERT INTO notifications (user_id, kind, organization_id, dedupe_key) VALUES ('', 'k', $1, 'x')`, f.orgA); err == nil {
		t.Error("an empty user_id was accepted")
	}
}

func TestNotificationsListOrderLabelsAndCursor(t *testing.T) {
	t.Parallel()
	f := newActivityFixture(t)
	ctx := context.Background()
	sa := f.add(t, 1, f.pa1, "idle", "m", 0)
	sb := f.add(t, 2, f.pb1, "idle", "m", 0)
	var ids []pgtype.UUID
	for i, k := range []string{"a", "b", "c"} {
		org, pr, se := f.orgA, f.pa1, sa
		if k == "b" {
			org, pr, se = f.orgB, f.pb1, sb
		}
		n, _ := f.notify(t, "u2", k, org, pr, se)
		if _, err := f.pool.Exec(ctx, `UPDATE notifications SET created_at = $2 WHERE id = $1`, n.ID, f.t0.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, n.ID)
	}
	f.notify(t, "u3", "z", f.orgA, f.pa1, sa)
	list := func(p sqlc.ListNotificationsParams) []sqlc.ListNotificationsRow {
		t.Helper()
		p.UserID = "u2"
		if p.RowLimit == 0 {
			p.RowLimit = 50
		}
		rows, err := f.q.ListNotifications(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	rows := list(sqlc.ListNotificationsParams{})
	if len(rows) != 3 || rows[0].ID != ids[2] || rows[1].ID != ids[1] || rows[2].ID != ids[0] {
		t.Fatalf("order wrong: %v", rows)
	}
	if rows[1].OrganizationSlug != "org-b" || rows[1].ProjectName.String != "Web B" {
		t.Errorf("labels = %q %q, want org-b Web B", rows[1].OrganizationSlug, rows[1].ProjectName.String)
	}
	// Cursor: the page after the first row.
	page := list(sqlc.ListNotificationsParams{
		BeforeCreatedAt: pgtype.Timestamptz{Time: rows[0].CreatedAt.Time, Valid: true},
		BeforeID:        rows[0].ID, RowLimit: 1,
	})
	if len(page) != 1 || page[0].ID != ids[1] {
		t.Errorf("cursor page = %v, want the middle row", page)
	}
	// Dismissed rows leave the open list but stay in the full one.
	if _, err := f.q.DismissNotification(ctx, sqlc.DismissNotificationParams{ID: ids[1], UserID: "u2"}); err != nil {
		t.Fatal(err)
	}
	if got := len(list(sqlc.ListNotificationsParams{})); got != 2 {
		t.Errorf("open list = %d rows, want 2", got)
	}
	if got := len(list(sqlc.ListNotificationsParams{IncludeDismissed: true})); got != 3 {
		t.Errorf("all list = %d rows, want 3", got)
	}
}

func TestNotificationsReadDismissResolveExpire(t *testing.T) {
	t.Parallel()
	f := newActivityFixture(t)
	ctx := context.Background()
	sa := f.add(t, 1, f.pa1, "idle", "m", 0)
	sa2 := f.add(t, 2, f.pa1, "idle", "m", 0)
	n1, _ := f.notify(t, "u2", "k1", f.orgA, f.pa1, sa)
	n2, _ := f.notify(t, "u2", "k2", f.orgA, f.pa1, sa2)
	n3, _ := f.notify(t, "u2", "k3", f.orgA, f.pa1, sa2)

	// Another person's id finds nothing.
	if _, err := f.q.MarkNotificationRead(ctx, sqlc.MarkNotificationReadParams{ID: n1.ID, UserID: "u3"}); err != pgx.ErrNoRows {
		t.Errorf("read by a stranger: %v, want ErrNoRows", err)
	}
	if _, err := f.q.DismissNotification(ctx, sqlc.DismissNotificationParams{ID: n1.ID, UserID: "u3"}); err != pgx.ErrNoRows {
		t.Errorf("dismiss by a stranger: %v, want ErrNoRows", err)
	}
	r1, err := f.q.MarkNotificationRead(ctx, sqlc.MarkNotificationReadParams{ID: n1.ID, UserID: "u2"})
	if err != nil || !r1.ReadAt.Valid {
		t.Fatalf("mark read: %v %v", r1.ReadAt, err)
	}
	r1b, _ := f.q.MarkNotificationRead(ctx, sqlc.MarkNotificationReadParams{ID: n1.ID, UserID: "u2"})
	if !r1b.ReadAt.Time.Equal(r1.ReadAt.Time) {
		t.Error("a second mark read moved read_at")
	}
	if got := f.unreadNotifications(t, "u2"); got != 2 {
		t.Errorf("unread = %d, want 2", got)
	}

	// Resolve: leaves the count at once, keeps the row, resolves once.
	n, err := f.q.ResolveNotification(ctx, sqlc.ResolveNotificationParams{
		UserID: "u2", SessionID: sa2, Kind: "session_invitation", Resolution: pgtype.Text{String: "acted", Valid: true}})
	if err != nil || n != 2 {
		t.Fatalf("resolve = %d, %v, want 2", n, err)
	}
	if got := f.unreadNotifications(t, "u2"); got != 0 {
		t.Errorf("unread after resolve = %d, want 0", got)
	}
	if n, _ := f.q.ResolveNotification(ctx, sqlc.ResolveNotificationParams{
		UserID: "u2", SessionID: sa2, Kind: "session_invitation", Resolution: pgtype.Text{String: "withdrawn", Valid: true}}); n != 0 {
		t.Errorf("a second resolve changed %d rows, want 0 (the first resolution stands)", n)
	}
	var res string
	if err := f.pool.QueryRow(ctx, `SELECT resolution FROM notifications WHERE id = $1`, n2.ID).Scan(&res); err != nil || res != "acted" {
		t.Errorf("resolution = %q, %v, want acted", res, err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE notifications SET resolution = 'bogus' WHERE id = $1`, n3.ID); err == nil {
		t.Error("a bogus resolution was accepted")
	}

	// Expire and read-all.
	f.notify(t, "u2", "k4", f.orgA, f.pa1, sa)
	f.notify(t, "u2", "k5", f.orgB, f.pb1, f.add(t, 3, f.pb1, "idle", "m", 0))
	if c, _ := f.q.MarkAllNotificationsRead(ctx, "u2"); c != 4 {
		t.Errorf("read-all changed %d, want 4 (k2, k3, k4, k5; k1 was already read)", c)
	}
	if got := f.unreadNotifications(t, "u2"); got != 0 {
		t.Errorf("unread after read-all = %d, want 0", got)
	}
	n5, _ := f.notify(t, "u2", "k6", f.orgA, f.pa1, sa)
	if c, err := f.q.ExpireSessionNotifications(ctx, sqlc.ExpireSessionNotificationsParams{UserID: "u2", SessionID: sa}); err != nil || c < 1 {
		t.Fatalf("expire = %d, %v", c, err)
	}
	if err := f.pool.QueryRow(ctx, `SELECT resolution FROM notifications WHERE id = $1`, n5.ID).Scan(&res); err != nil || res != "expired" {
		t.Errorf("resolution = %q, %v, want expired", res, err)
	}
}

func TestNotificationsCascadeWithSession(t *testing.T) {
	t.Parallel()
	f := newActivityFixture(t)
	ctx := context.Background()
	sa := f.add(t, 1, f.pa1, "idle", "m", 0)
	f.notify(t, "u2", "k1", f.orgA, f.pa1, sa)
	if _, err := f.pool.Exec(ctx, `DELETE FROM sessions WHERE id = $1`, sa); err != nil {
		t.Fatal(err)
	}
	if got := f.unreadNotifications(t, "u2"); got != 0 {
		t.Errorf("unread after the session was deleted = %d, want 0", got)
	}
}

// The backfill of 000144: one unread row per open invitation.
func TestNotificationsMigrationBackfill(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pool, _ := migrateBefore(t, "000144")
	seedDefaultOrganization(t, pool)
	org := uuidText(DefaultOrganization())
	const proj, sess = "99999999-9999-4999-8999-99999999c001", "99999999-9999-4999-8999-99999999c002"
	for _, q := range []string{
		`INSERT INTO projects (id, slug, name, created_by, restrict_providers, organization_id) VALUES ('` + proj + `', 'p', 'P', 'u1', false, '` + org + `')`,
		`INSERT INTO sessions (id, project_id, created_by, harness_kind, provider_name, model, status) VALUES ('` + sess + `', '` + proj + `', 'u1', 'h', 'p', 'm', 'idle')`,
		`INSERT INTO session_participants (session_id, user_id, role, state, invited_by) VALUES ('` + sess + `', 'u2', 'participant', 'invited', 'u1')`,
		`INSERT INTO session_participants (session_id, user_id, role, state, invited_by, joined_at) VALUES ('` + sess + `', 'u3', 'participant', 'joined', 'u1', now())`,
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatalf("seed: %v\n%s", err, q)
		}
	}
	sigBefore := schemaSignature(t, pool)
	if _, err := pool.Exec(ctx, migrationSection(t, "000144_notifications.sql", true)); err != nil {
		t.Fatalf("up: %v", err)
	}
	var user, kind, key string
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM notifications`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("%d rows backfilled, %v, want 1 (only the invited person)", n, err)
	}
	if err := pool.QueryRow(ctx, `SELECT user_id, kind, dedupe_key FROM notifications WHERE read_at IS NULL AND resolved_at IS NULL`).Scan(&user, &kind, &key); err != nil {
		t.Fatal(err)
	}
	if user != "u2" || kind != "session_invitation" || len(key) < len("invite:"+sess+":1") || key[:len("invite:"+sess+":")] != "invite:"+sess+":" {
		t.Errorf("backfilled row = %q %q %q", user, kind, key)
	}
	if _, err := pool.Exec(ctx, migrationSection(t, "000144_notifications.sql", false)); err != nil {
		t.Fatalf("down: %v", err)
	}
	if diff := signatureDiff(sigBefore, schemaSignature(t, pool)); diff != "" {
		t.Errorf("down left a different schema:\n%s", diff)
	}
}
