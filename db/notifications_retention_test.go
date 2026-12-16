package db

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	sqlc "github.com/andrewmyhre/huddle/db/sqlc"
)

// The notification retention deletes (IMM-3440, docs/design/notifications.md
// section 5) against Postgres. Runs only where HUDDLE_TEST_DATABASE_URL is set
// (CI). Each row's timestamps are set in days ago, nil for NULL.

// ageNotification sets a row's created, read, dismissed and resolved times to
// the given days ago (nil leaves that column NULL).
func (f *activityFixture) ageNotification(t *testing.T, id pgtype.UUID, created int, read, dismissed, resolved *int) {
	t.Helper()
	_, err := f.pool.Exec(context.Background(), `
UPDATE notifications SET
    created_at = now() - make_interval(days => $2::int),
    read_at = CASE WHEN $3::int IS NULL THEN NULL ELSE now() - make_interval(days => $3::int) END,
    dismissed_at = CASE WHEN $4::int IS NULL THEN NULL ELSE now() - make_interval(days => $4::int) END,
    resolved_at = CASE WHEN $5::int IS NULL THEN NULL ELSE now() - make_interval(days => $5::int) END,
    resolution = CASE WHEN $5::int IS NULL THEN NULL ELSE 'acted' END
WHERE id = $1`, id, created, read, dismissed, resolved)
	if err != nil {
		t.Fatalf("age notification: %v", err)
	}
}

func ptr(v int) *int { return &v }

// retentionRow inserts one row for user and ages it.
func (f *activityFixture) retentionRow(t *testing.T, user, key string, session pgtype.UUID, created int, read, dismissed, resolved *int) pgtype.UUID {
	t.Helper()
	n, ok := f.notify(t, user, key, f.orgA, f.pa1, session)
	if !ok {
		t.Fatalf("row %s not inserted", key)
	}
	f.ageNotification(t, n.ID, created, read, dismissed, resolved)
	return n.ID
}

// remaining lists the sorted keys of the rows left for user.
func (f *activityFixture) remaining(t *testing.T, user string) []string {
	t.Helper()
	rows, err := f.pool.Query(context.Background(), `SELECT dedupe_key FROM notifications WHERE user_id = $1`, user)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			t.Fatal(err)
		}
		keys = append(keys, k)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	slices.Sort(keys) // in Go, so the collation of the database does not matter
	return keys
}

// deleteClosed, deleteUnresolvedRead, deleteAged and deleteOverCap run one
// statement with the given limits; they return the owners of the rows deleted.
func (f *activityFixture) deleteClosed(t *testing.T, seconds float64, limit int32) []string {
	t.Helper()
	out, err := f.q.DeleteClosedNotifications(context.Background(), sqlc.DeleteClosedNotificationsParams{RetentionSeconds: seconds, RowLimit: limit})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func (f *activityFixture) deleteUnresolvedRead(t *testing.T, seconds float64, limit int32) []string {
	t.Helper()
	out, err := f.q.DeleteUnresolvedReadNotifications(context.Background(), sqlc.DeleteUnresolvedReadNotificationsParams{RetentionSeconds: seconds, RowLimit: limit})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func (f *activityFixture) deleteAged(t *testing.T, seconds float64, limit int32) []string {
	t.Helper()
	out, err := f.q.DeleteAgedNotifications(context.Background(), sqlc.DeleteAgedNotificationsParams{RetentionSeconds: seconds, RowLimit: limit})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func (f *activityFixture) deleteOverCap(t *testing.T, cap int64, limit int32) []string {
	t.Helper()
	out, err := f.q.DeleteOverCapNotifications(context.Background(), sqlc.DeleteOverCapNotificationsParams{RowCap: cap, RowLimit: limit})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

const day = 86400.0

// TestNotificationRetentionRules: each rule deletes the rows it names and keeps
// the rest. Ages are in days; the rules are 30 after dismissed or resolved, 90
// after an unresolved row was read, 180 after created.
func TestNotificationRetentionRules(t *testing.T) {
	t.Parallel()
	f := newActivityFixture(t)
	s := f.add(t, 1, f.pa1, "idle", "m", 0)

	// Rule 1: dismissed or resolved more than 30 days ago.
	f.retentionRow(t, "ret1", "dismissed-old", s, 31, ptr(31), ptr(31), nil)        // gone
	f.retentionRow(t, "ret1", "dismissed-new", s, 40, ptr(40), ptr(29), nil)        // kept: dismissed 29 days ago
	f.retentionRow(t, "ret1", "resolved-old", s, 40, ptr(40), nil, ptr(31))         // gone
	f.retentionRow(t, "ret1", "resolved-new", s, 40, ptr(40), nil, ptr(10))         // kept
	f.retentionRow(t, "ret1", "dismissed-recent-created", s, 10, nil, ptr(31), nil) // gone: dismissed 31 days ago, created 10
	// Rule 2: unresolved and read more than 90 days ago.
	f.retentionRow(t, "ret1", "unresolved-read-old", s, 100, ptr(91), nil, nil) // gone
	f.retentionRow(t, "ret1", "unresolved-read-new", s, 100, ptr(89), nil, nil) // kept
	f.retentionRow(t, "ret1", "unread-old", s, 100, nil, nil, nil)              // kept: never read, under 180 days
	// Rule 3: created more than 180 days ago, whatever else.
	f.retentionRow(t, "ret1", "unread-ancient", s, 181, nil, nil, nil)                    // gone
	f.retentionRow(t, "ret1", "resolved-ancient-created", s, 181, ptr(181), nil, ptr(10)) // gone by rule 3 only (resolved 10 days ago)
	f.retentionRow(t, "ret1", "fresh", s, 1, nil, nil, nil)                               // kept

	// Each rule takes only its own rows: rule 1 leaves the read-old rows alone.
	if got := f.deleteClosed(t, 30*day, 500); len(got) != 3 {
		t.Errorf("closed rule deleted %d rows, want 3 (dismissed-old, resolved-old, dismissed-recent-created)", len(got))
	}
	if got := f.deleteUnresolvedRead(t, 90*day, 500); len(got) != 1 {
		t.Errorf("unresolved-read rule deleted %d rows, want 1", len(got))
	}
	if got := f.deleteAged(t, 180*day, 500); len(got) != 2 {
		t.Errorf("aged rule deleted %d rows, want 2 (unread-ancient, resolved-ancient-created)", len(got))
	}
	want := []string{"dismissed-new", "fresh", "resolved-new", "unread-old", "unresolved-read-new"}
	if got := f.remaining(t, "ret1"); !slices.Equal(got, want) {
		t.Errorf("remaining = %v, want %v", got, want)
	}
}

// TestNotificationRetentionReturnsOwners: each deleted row reports its owner,
// so the sweep wakes the right people.
func TestNotificationRetentionReturnsOwners(t *testing.T) {
	t.Parallel()
	f := newActivityFixture(t)
	s := f.add(t, 1, f.pa1, "idle", "m", 0)
	f.retentionRow(t, "ret2a", "k", s, 40, nil, ptr(40), nil)
	f.retentionRow(t, "ret2b", "k", s, 40, nil, nil, ptr(40))
	f.retentionRow(t, "ret2c", "k", s, 40, ptr(40), ptr(40), nil)
	f.retentionRow(t, "ret2d", "k", s, 40, nil, nil, nil)
	got := f.deleteClosed(t, 30*day, 500)
	slices.Sort(got)
	if want := []string{"ret2a", "ret2b", "ret2c"}; !slices.Equal(got, want) {
		t.Errorf("owners = %v, want %v", got, want)
	}
}

// TestNotificationRetentionBatches: a statement deletes at most row_limit rows,
// so a sweep of many rows runs in batches, and a short batch means the end.
func TestNotificationRetentionBatches(t *testing.T) {
	t.Parallel()
	f := newActivityFixture(t)
	s := f.add(t, 1, f.pa1, "idle", "m", 0)
	const rows = 1200
	// One insert of rows, all dismissed 40 days ago.
	if _, err := f.pool.Exec(context.Background(), `
INSERT INTO notifications (user_id, kind, organization_id, session_id, actor_id, dedupe_key, data, created_at, dismissed_at)
SELECT 'batch-user', 'session_invitation', $1, $2, 'u1', 'batch:' || g, '{}', now() - interval '40 days', now() - interval '40 days'
FROM generate_series(1, $3::int) g`, f.orgA, s, rows); err != nil {
		t.Fatal(err)
	}
	batches := []int{}
	total := 0
	for {
		got := f.deleteClosed(t, 30*day, 500)
		batches = append(batches, len(got))
		total += len(got)
		if len(got) < 500 {
			break
		}
	}
	if want := []int{500, 500, 200}; !slices.Equal(batches, want) {
		t.Errorf("batches = %v, want %v", batches, want)
	}
	if total != rows {
		t.Errorf("deleted %d rows, want %d", total, rows)
	}
	if got := f.remaining(t, "batch-user"); len(got) != 0 {
		t.Errorf("%d rows left", len(got))
	}
}

// TestNotificationRetentionCap: a person keeps at most row_cap rows; the read
// rows go first, oldest first, and unread rows only when no read row is left.
func TestNotificationRetentionCap(t *testing.T) {
	t.Parallel()
	f := newActivityFixture(t)
	s := f.add(t, 1, f.pa1, "idle", "m", 0)

	// capped: 200 unread rows and 3 read rows, the read ones the newest. The
	// cap of 200 takes the three read rows, though they are the newest, and
	// keeps every unread one.
	for i := range 200 {
		f.retentionRow(t, "capped", fmt.Sprintf("unread-%03d", i), s, 1+i, nil, nil, nil)
	}
	for i := range 3 {
		f.retentionRow(t, "capped", fmt.Sprintf("read-%d", i), s, 0, ptr(0), nil, nil)
	}
	// Few rows: a person under the cap loses nothing.
	for i := range 5 {
		f.retentionRow(t, "under", fmt.Sprintf("u-%d", i), s, 1, nil, nil, nil)
	}
	// unreadonly: 203 unread rows, no read one: the oldest three go.
	for i := range 203 {
		f.retentionRow(t, "unreadonly", fmt.Sprintf("old-%03d", i), s, 1+i, nil, nil, nil)
	}

	got := f.deleteOverCap(t, 200, 500)
	if len(got) != 6 {
		t.Fatalf("cap deleted %d rows, want 6 (3 read of capped, 3 oldest of unreadonly)", len(got))
	}
	if n := countOf(got, "capped"); n != 3 {
		t.Errorf("capped lost %d rows, want its 3 read rows", n)
	}
	if n := countOf(got, "unreadonly"); n != 3 {
		t.Errorf("unreadonly lost %d rows, want 3", n)
	}
	if n := countOf(got, "under"); n != 0 {
		t.Errorf("under the cap lost %d rows", n)
	}
	if n := len(f.remaining(t, "capped")); n != 200 {
		t.Errorf("capped keeps %d rows, want 200 unread", n)
	}
	if n := len(f.remaining(t, "unreadonly")); n != 200 {
		t.Errorf("unreadonly keeps %d rows, want 200", n)
	}
	if n := len(f.remaining(t, "under")); n != 5 {
		t.Errorf("under keeps %d rows, want 5", n)
	}
	// The read rows are the ones that went; every survivor of capped is unread.
	for _, k := range f.remaining(t, "capped") {
		if len(k) >= 4 && k[:4] == "read" {
			t.Errorf("read row %s survived the cap", k)
		}
	}
	// A second pass finds nothing over the cap.
	if again := f.deleteOverCap(t, 200, 500); len(again) != 0 {
		t.Errorf("second pass deleted %d rows", len(again))
	}
}

// TestNotificationRetentionCapOldestReadFirst: among read rows the oldest go
// first, and the unread rows are kept.
func TestNotificationRetentionCapOldestReadFirst(t *testing.T) {
	t.Parallel()
	f := newActivityFixture(t)
	s := f.add(t, 1, f.pa1, "idle", "m", 0)
	for i := range 201 {
		// Created and read i+1 days ago: r-000 is the newest, r-200 the oldest.
		f.retentionRow(t, "order", fmt.Sprintf("r-%03d", i), s, i+1, ptr(i+1), nil, nil)
	}
	// Read rows only: the cap takes one, the oldest (r-200).
	got := f.deleteOverCap(t, 200, 500)
	if len(got) != 1 {
		t.Fatalf("cap deleted %d rows, want 1", len(got))
	}
	left := f.remaining(t, "order")
	if len(left) != 200 || slices.Contains(left, "r-200") || !slices.Contains(left, "r-199") {
		t.Errorf("after the cap: %d rows, r-200 kept = %v", len(left), slices.Contains(left, "r-200"))
	}
}

func countOf(s []string, v string) int {
	n := 0
	for _, x := range s {
		if x == v {
			n++
		}
	}
	return n
}
