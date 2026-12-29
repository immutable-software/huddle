package server

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// These tests cover the transcript purge list (IMM-3675) over memConvDB: the
// purge a delete leaves (the trigger of migration 000161, mirrored here), the
// idle prune, the grace, and the retention 0 switch. The SQL itself is tested
// against Postgres in db/session_transcripts_test.go, in CI.

// memPurge is one session_transcript_purges row of the fake.
type memPurge struct {
	project pgtype.UUID
	at      time.Time
}

// recordPurgeLocked is the trigger: a deleted session of a project is owed a
// purge, once. The caller holds m.mu.
func (m *memConvDB) recordPurgeLocked(c sqlc.Session) {
	if m.purges == nil {
		m.purges = map[pgtype.UUID]memPurge{}
	}
	if _, ok := m.purges[c.ID]; ok || !c.ProjectID.Valid {
		return
	}
	// The wall clock, as the trigger's now(): the fake's clock ticks from a fixed date.
	m.purges[c.ID] = memPurge{project: c.ProjectID, at: time.Now()}
}

// ListSessionTranscriptPurges mirrors the query: the project's purges, oldest
// first, at most the row limit.
func (m *memConvDB) ListSessionTranscriptPurges(_ context.Context, a sqlc.ListSessionTranscriptPurgesParams) ([]sqlc.ListSessionTranscriptPurgesRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var rows []sqlc.ListSessionTranscriptPurgesRow
	for id, p := range m.purges {
		if p.project == a.ProjectID {
			rows = append(rows, sqlc.ListSessionTranscriptPurgesRow{SessionID: id, DeletedAt: pgtype.Timestamptz{Time: p.at, Valid: true}})
		}
	}
	slices.SortFunc(rows, func(x, y sqlc.ListSessionTranscriptPurgesRow) int {
		if !x.DeletedAt.Time.Equal(y.DeletedAt.Time) {
			return x.DeletedAt.Time.Compare(y.DeletedAt.Time)
		}
		return strings.Compare(uuidString(x.SessionID), uuidString(y.SessionID))
	})
	if len(rows) > int(a.RowLimit) {
		rows = rows[:a.RowLimit]
	}
	return rows, nil
}

// DeleteExpiredSessionTranscriptPurges mirrors the query: the project's purges
// older than the cutoff are forgotten.
func (m *memConvDB) DeleteExpiredSessionTranscriptPurges(_ context.Context, a sqlc.DeleteExpiredSessionTranscriptPurgesParams) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for id, p := range m.purges {
		if p.project == a.ProjectID && p.at.Before(a.Cutoff.Time) {
			delete(m.purges, id)
			n++
		}
	}
	return n, nil
}

// ListIdleSessionsToPrune mirrors the query: the project's sessions other than
// the launching one, in an idle, stopped, failed or interrupted status, not
// written since the cutoff, oldest first.
func (m *memConvDB) ListIdleSessionsToPrune(_ context.Context, a sqlc.ListIdleSessionsToPruneParams) ([]pgtype.UUID, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	type cand struct {
		id pgtype.UUID
		at time.Time
	}
	var cs []cand
	for id, c := range m.convs {
		if c.ProjectID != a.ProjectID || id == a.ExcludeID || !slices.Contains([]string{"idle", "stopped", "failed", "interrupted"}, c.Status) {
			continue
		}
		if !c.UpdatedAt.Time.Before(a.UpdatedBefore.Time) {
			continue
		}
		cs = append(cs, cand{id, c.UpdatedAt.Time})
	}
	slices.SortFunc(cs, func(x, y cand) int {
		if !x.at.Equal(y.at) {
			return x.at.Compare(y.at)
		}
		return strings.Compare(uuidString(x.id), uuidString(y.id))
	})
	var ids []pgtype.UUID
	for _, c := range cs {
		ids = append(ids, c.id)
	}
	if len(ids) > int(a.RowLimit) {
		ids = ids[:a.RowLimit]
	}
	return ids, nil
}

// The launch's store only needs these for a launch that does not reach the
// purge (the convAPIRig launches through its fake launcher, not this store).
func (f *fakeConvStore) ListSessionTranscriptPurges(context.Context, sqlc.ListSessionTranscriptPurgesParams) ([]sqlc.ListSessionTranscriptPurgesRow, error) {
	return nil, nil
}

func (f *fakeConvStore) DeleteExpiredSessionTranscriptPurges(context.Context, sqlc.DeleteExpiredSessionTranscriptPurgesParams) (int64, error) {
	return 0, nil
}

func (f *fakeConvStore) ListIdleSessionsToPrune(context.Context, sqlc.ListIdleSessionsToPruneParams) ([]pgtype.UUID, error) {
	return nil, nil
}

// ageSession sets a session's updated_at to ago before now.
func (rig *convAPIRig) ageSession(cid pgtype.UUID, ago time.Duration) {
	rig.db.mu.Lock()
	defer rig.db.mu.Unlock()
	c := rig.db.convs[cid]
	c.UpdatedAt = pgtype.Timestamptz{Time: time.Now().Add(-ago), Valid: true}
	rig.db.convs[cid] = c
}

// purgeIDs is the ids transcriptPurgeValue gives a launch of row, as a set.
func purgeIDs(t *testing.T, rig *convAPIRig, row sqlc.Session) []string {
	t.Helper()
	v := rig.api.runner.transcriptPurgeValue(context.Background(), row)
	if v == "" {
		return nil
	}
	return strings.Split(v, ",")
}

// rowOf reads a session row of the fake.
func (rig *convAPIRig) rowOf(cid pgtype.UUID) sqlc.Session {
	rig.db.mu.Lock()
	defer rig.db.mu.Unlock()
	return rig.db.convs[cid]
}

// TestTranscriptPurgeOnDelete (IMM-3675): a session deleted through the API is
// owed a purge, and the next launch in its project carries it; a session of
// another project is not carried there.
func TestTranscriptPurgeOnDelete(t *testing.T) {
	t.Parallel()
	rig := newConvAPIRig(t, nil)
	rig.grantDelete()
	rig.api.WithTranscriptRetention(0)
	_, lcid := rig.seededSession(t, 1)
	gone := rig.seedStatus(t, SessionStopped)
	var goneID pgtype.UUID
	if err := goneID.Scan(gone); err != nil {
		t.Fatal(err)
	}
	if got := purgeIDs(t, rig, rig.rowOf(lcid)); got != nil {
		t.Fatalf("a launch before any delete carries %v", got)
	}
	if rec := rig.deleteConv(t, rig.project, gone); rec.Code != 204 {
		t.Fatalf("delete = %d: %s", rec.Code, rec.Body)
	}
	got := purgeIDs(t, rig, rig.rowOf(lcid))
	if !slices.Equal(got, []string{gone}) {
		t.Errorf("the next launch carries %v, want [%s]", got, gone)
	}
	// Carried again by the launch that failed after it was sent (the grace).
	if got := purgeIDs(t, rig, rig.rowOf(lcid)); !slices.Equal(got, []string{gone}) {
		t.Errorf("a second launch carries %v, want the purge kept", got)
	}
	// Never the launching session's own id, even if it were purged.
	if got := purgeIDs(t, rig, rig.rowOf(lcid)); slices.Contains(got, uuidString(lcid)) {
		t.Errorf("the launching session is in its own purge list: %v", got)
	}
	// The other project's launch does not carry it.
	_, ocid := rig.seededSession(t, 2)
	rig.db.mu.Lock()
	o := rig.db.convs[ocid]
	o.ProjectID = mustUUID(t, rig.other)
	rig.db.convs[ocid] = o
	rig.db.mu.Unlock()
	if got := purgeIDs(t, rig, rig.rowOf(ocid)); len(got) != 0 {
		t.Errorf("another project's launch carries %v", got)
	}
}

// TestTranscriptPurgeForgottenAfterGrace (IMM-3675): a purge is carried for the
// grace and then forgotten, so a launch long after carries nothing.
func TestTranscriptPurgeForgottenAfterGrace(t *testing.T) {
	t.Parallel()
	rig := newConvAPIRig(t, nil)
	rig.grantDelete()
	rig.api.WithTranscriptRetention(0)
	_, lcid := rig.seededSession(t, 1)
	gone := rig.seedStatus(t, SessionStopped)
	if rec := rig.deleteConv(t, rig.project, gone); rec.Code != 204 {
		t.Fatalf("delete = %d: %s", rec.Code, rec.Body)
	}
	rig.db.mu.Lock()
	var goneID pgtype.UUID
	if err := goneID.Scan(gone); err != nil {
		t.Fatal(err)
	}
	p := rig.db.purges[goneID]
	p.at = p.at.Add(-transcriptPurgeGrace - time.Hour)
	rig.db.purges[goneID] = p
	rig.db.mu.Unlock()
	// Still carried by the launch that reads it: it is forgotten after the read.
	if got := purgeIDs(t, rig, rig.rowOf(lcid)); !slices.Equal(got, []string{gone}) {
		t.Errorf("the launch that reads an expired purge carries %v, want it once more", got)
	}
	if got := purgeIDs(t, rig, rig.rowOf(lcid)); len(got) != 0 {
		t.Errorf("a launch after the grace carries %v, want none", got)
	}
}

// TestTranscriptIdlePrune (IMM-3675): with a retention, a launch carries the
// project's sessions idle, stopped, failed or interrupted for longer than it,
// oldest first; running, queued, recently written and other-project sessions
// are left out, and so is the launching session.
func TestTranscriptIdlePrune(t *testing.T) {
	t.Parallel()
	rig := newConvAPIRig(t, nil)
	rig.api.WithTranscriptRetention(7 * 24 * time.Hour)
	_, lcid := rig.seededSession(t, 1)
	rig.setStatus(lcid, "idle")
	rig.ageSession(lcid, 30*24*time.Hour)

	mk := func(n int, status string, ago time.Duration, project string) string {
		id, cid := rig.seededSession(t, n)
		rig.setStatus(cid, status)
		rig.ageSession(cid, ago)
		if project != "" {
			rig.db.mu.Lock()
			c := rig.db.convs[cid]
			c.ProjectID = mustUUID(t, project)
			rig.db.convs[cid] = c
			rig.db.mu.Unlock()
		}
		return id
	}
	idleOld := mk(2, "idle", 10*24*time.Hour, "")
	stoppedOld := mk(3, SessionStopped, 9*24*time.Hour, "")
	failedOld := mk(4, "failed", 8*24*time.Hour, "")
	mk(5, "running", 20*24*time.Hour, "")
	mk(6, "queued", 20*24*time.Hour, "")
	mk(7, "idle", 1*24*time.Hour, "")
	mk(8, "idle", 20*24*time.Hour, rig.other)

	got := purgeIDs(t, rig, rig.rowOf(lcid))
	want := []string{idleOld, stoppedOld, failedOld}
	if !slices.Equal(got, want) {
		t.Errorf("idle prune carries %v, want %v (oldest first)", got, want)
	}
}

// TestTranscriptIdlePruneOffKeepsIdle: a retention of 0 keeps idle transcripts;
// a deleted session's purge is still carried.
func TestTranscriptIdlePruneOffKeepsIdle(t *testing.T) {
	t.Parallel()
	rig := newConvAPIRig(t, nil)
	rig.grantDelete()
	rig.api.WithTranscriptRetention(0)
	_, lcid := rig.seededSession(t, 1)
	rig.setStatus(lcid, "idle")
	_, idleCID := rig.seededSession(t, 2)
	rig.setStatus(idleCID, "idle")
	rig.ageSession(idleCID, 30*24*time.Hour)
	if got := purgeIDs(t, rig, rig.rowOf(lcid)); len(got) != 0 {
		t.Errorf("retention 0 carries %v, want none", got)
	}
	gone := rig.seedStatus(t, SessionStopped)
	if rec := rig.deleteConv(t, rig.project, gone); rec.Code != 204 {
		t.Fatalf("delete = %d: %s", rec.Code, rec.Body)
	}
	if got := purgeIDs(t, rig, rig.rowOf(lcid)); !slices.Equal(got, []string{gone}) {
		t.Errorf("retention 0 carries %v, want only the deleted session %s", got, gone)
	}
}

// TestTranscriptPurgeLogsTheLaunch: a launch that carries ids logs how many are
// deleted sessions and how many idle ones (the server's side of "logged").
func TestTranscriptPurgeLogsTheLaunch(t *testing.T) {
	t.Parallel()
	rig := newConvAPIRig(t, nil)
	rig.grantDelete()
	rig.api.WithTranscriptRetention(0)
	_, lcid := rig.seededSession(t, 1)
	gone := rig.seedStatus(t, SessionStopped)
	if rec := rig.deleteConv(t, rig.project, gone); rec.Code != 204 {
		t.Fatalf("delete = %d: %s", rec.Code, rec.Body)
	}
	purgeIDs(t, rig, rig.rowOf(lcid))
	logs := rig.logs.String()
	if !strings.Contains(logs, "launch asks its harness to remove session transcripts") || !strings.Contains(logs, `"deleted_sessions":1`) {
		t.Errorf("the launch did not log its purge list: %s", logs)
	}
}
