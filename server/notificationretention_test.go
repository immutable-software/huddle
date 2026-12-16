package server

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// fakeRetentionStore answers each rule from a script: batches[rule] is what
// the next call returns, one batch per call; once the script is spent the rule
// returns no rows. calls counts every call a rule received, and params keeps
// what each call was given.
type fakeRetentionStore struct {
	batches map[string][][]string
	errs    map[string]error
	calls   map[string]int
	params  map[string][]any
}

func newFakeRetentionStore() *fakeRetentionStore {
	return &fakeRetentionStore{batches: map[string][][]string{}, errs: map[string]error{}, calls: map[string]int{}, params: map[string][]any{}}
}

func (f *fakeRetentionStore) next(rule string, p any) ([]string, error) {
	f.calls[rule]++
	f.params[rule] = append(f.params[rule], p)
	if err := f.errs[rule]; err != nil {
		return nil, err
	}
	if len(f.batches[rule]) == 0 {
		return nil, nil
	}
	b := f.batches[rule][0]
	f.batches[rule] = f.batches[rule][1:]
	return b, nil
}

func (f *fakeRetentionStore) DeleteClosedNotifications(_ context.Context, p sqlc.DeleteClosedNotificationsParams) ([]string, error) {
	return f.next("closed", p)
}

func (f *fakeRetentionStore) DeleteUnresolvedReadNotifications(_ context.Context, p sqlc.DeleteUnresolvedReadNotificationsParams) ([]string, error) {
	return f.next("unresolved_read", p)
}

func (f *fakeRetentionStore) DeleteAgedNotifications(_ context.Context, p sqlc.DeleteAgedNotificationsParams) ([]string, error) {
	return f.next("aged", p)
}

func (f *fakeRetentionStore) DeleteOverCapNotifications(_ context.Context, p sqlc.DeleteOverCapNotificationsParams) ([]string, error) {
	return f.next("over_cap", p)
}

// users returns n copies of the owner prefix, one per row a batch deleted.
func users(n int, prefix string) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = prefix
	}
	return out
}

// wakeLog records every wake call, one entry per call.
type wakeLog struct{ calls [][]string }

func (w *wakeLog) wake(users ...string) { w.calls = append(w.calls, append([]string(nil), users...)) }

func allRules() NotificationRetentionConfig {
	return NotificationRetentionConfig{Closed: 30 * 24 * time.Hour, Read: 90 * 24 * time.Hour, Created: 180 * 24 * time.Hour, RowCap: 200}
}

// TestRetentionRulesRunWithTheirLimits: each rule gets its own duration in
// seconds and the batch size; the cap gets the cap.
func TestRetentionRulesRunWithTheirLimits(t *testing.T) {
	st := newFakeRetentionStore()
	r := NewNotificationRetention(st, nil, allRules(), nil)
	r.sweepOnce(context.Background())
	want := map[string]any{
		"closed":          sqlc.DeleteClosedNotificationsParams{RetentionSeconds: 30 * 86400, RowLimit: notificationRetentionBatch},
		"unresolved_read": sqlc.DeleteUnresolvedReadNotificationsParams{RetentionSeconds: 90 * 86400, RowLimit: notificationRetentionBatch},
		"aged":            sqlc.DeleteAgedNotificationsParams{RetentionSeconds: 180 * 86400, RowLimit: notificationRetentionBatch},
		"over_cap":        sqlc.DeleteOverCapNotificationsParams{RowCap: 200, RowLimit: notificationRetentionBatch},
	}
	for rule, p := range want {
		if got := st.params[rule]; len(got) != 1 || !reflect.DeepEqual(got[0], p) {
			t.Errorf("%s called with %+v, want one call with %+v", rule, got, p)
		}
	}
}

// TestRetentionRuleOffIsNotRun: a zero duration or cap turns its rule off, and
// the others still run.
func TestRetentionRuleOffIsNotRun(t *testing.T) {
	st := newFakeRetentionStore()
	cfg := allRules()
	cfg.Read, cfg.RowCap = 0, 0
	NewNotificationRetention(st, nil, cfg, nil).sweepOnce(context.Background())
	if st.calls["unresolved_read"] != 0 || st.calls["over_cap"] != 0 {
		t.Errorf("off rules were called: unresolved_read %d, over_cap %d", st.calls["unresolved_read"], st.calls["over_cap"])
	}
	if st.calls["closed"] != 1 || st.calls["aged"] != 1 {
		t.Errorf("on rules calls: closed %d, aged %d, want 1 each", st.calls["closed"], st.calls["aged"])
	}
}

// TestRetentionBatchesUntilAShortBatch: a rule keeps deleting while batches come
// back full, and stops at the first short one.
func TestRetentionBatchesUntilAShortBatch(t *testing.T) {
	st := newFakeRetentionStore()
	st.batches["closed"] = [][]string{
		users(notificationRetentionBatch, "u1"),
		users(notificationRetentionBatch, "u2"),
		users(3, "u3"),
	}
	w := &wakeLog{}
	counts := NewNotificationRetention(st, w.wake, NotificationRetentionConfig{Closed: time.Hour}, nil).sweepOnce(context.Background())
	if st.calls["closed"] != 3 {
		t.Errorf("closed batches = %d, want 3 (two full, one short)", st.calls["closed"])
	}
	if got, want := counts["closed"], 2*notificationRetentionBatch+3; got != want {
		t.Errorf("deleted = %d, want %d", got, want)
	}
	if len(w.calls) != 3 {
		t.Fatalf("wake calls = %d, want one per batch that deleted rows", len(w.calls))
	}
}

// TestRetentionWakesTheOwnersOfEachBatch: each batch wakes its own owners once,
// and a batch that deleted nothing wakes nobody.
func TestRetentionWakesTheOwnersOfEachBatch(t *testing.T) {
	st := newFakeRetentionStore()
	st.batches["aged"] = [][]string{{"ann", "bob", "ann", "ann"}}
	w := &wakeLog{}
	NewNotificationRetention(st, w.wake, NotificationRetentionConfig{Created: time.Hour}, nil).sweepOnce(context.Background())
	if len(w.calls) != 1 {
		t.Fatalf("wake calls = %v, want one", w.calls)
	}
	if got := w.calls[0]; !slices.Equal(got, []string{"ann", "bob"}) {
		t.Errorf("woke %v, want the distinct owners ann and bob", got)
	}

	w = &wakeLog{}
	NewNotificationRetention(newFakeRetentionStore(), w.wake, allRules(), nil).sweepOnce(context.Background())
	if len(w.calls) != 0 {
		t.Errorf("a pass that deleted nothing woke %v", w.calls)
	}
}

// TestRetentionRuleErrorEndsOnlyThatRule: a failing statement stops its rule
// for this pass and the other rules still run.
func TestRetentionRuleErrorEndsOnlyThatRule(t *testing.T) {
	st := newFakeRetentionStore()
	st.errs["closed"] = errors.New("boom")
	st.batches["aged"] = [][]string{{"ann"}}
	counts := NewNotificationRetention(st, nil, allRules(), nil).sweepOnce(context.Background())
	if st.calls["closed"] != 1 {
		t.Errorf("closed was retried in one pass: %d calls", st.calls["closed"])
	}
	if counts["aged"] != 1 {
		t.Errorf("aged after the error = %d, want 1", counts["aged"])
	}
}

// TestRetentionCountsEachRule: the counts name the rule that deleted each row,
// so the log says which rule did the work.
func TestRetentionCountsEachRule(t *testing.T) {
	st := newFakeRetentionStore()
	st.batches["closed"] = [][]string{{"a", "b"}}
	st.batches["over_cap"] = [][]string{{"a"}}
	counts := NewNotificationRetention(st, nil, allRules(), nil).sweepOnce(context.Background())
	if counts["closed"] != 2 || counts["over_cap"] != 1 || counts["aged"] != 0 || counts["unresolved_read"] != 0 {
		t.Errorf("counts = %v", counts)
	}
}

// TestRetentionNilWakeIsSafe: a sweep with no wake still deletes.
func TestRetentionNilWakeIsSafe(t *testing.T) {
	st := newFakeRetentionStore()
	st.batches["closed"] = [][]string{{"a"}}
	counts := NewNotificationRetention(st, nil, NotificationRetentionConfig{Closed: time.Hour}, nil).sweepOnce(context.Background())
	if counts["closed"] != 1 {
		t.Errorf("counts = %v", counts)
	}
}

// TestSessionAPINotifyListingUsersIsSafeWithoutRunner: the hook the sweep uses
// is nil-safe, as the other wake hooks are.
func TestSessionAPINotifyListingUsersIsSafeWithoutRunner(t *testing.T) {
	var a *SessionAPI
	a.NotifyListingUsers("ann")
	(&SessionAPI{}).NotifyListingUsers("ann")
}
