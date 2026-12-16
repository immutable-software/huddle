package server

import (
	"context"
	"time"

	"go.uber.org/zap"

	"github.com/andrewmyhre/go-web-base/core/logging"
	"github.com/andrewmyhre/huddle/db/sqlc"
)

// The notification retention sweep (IMM-3440, docs/design/notifications.md
// section 5). Four rules delete a person's notifications: a row dismissed or
// resolved closed_retention ago, an unresolved row read read_retention ago, any
// row created created_retention ago, and the rows over row_cap a person keeps
// (the read ones first, oldest first). Each rule runs in batches of
// notificationRetentionBatch rows, one DELETE per batch by id, so any number of
// API replicas may run the sweep at once.
//
// A batch that deletes rows wakes the listing streams of the people who owned
// them (listingbroker.go: a job that deletes listed rows must wake the
// streams), so an open panel drops the rows without waiting for its next event.

// notificationRetentionEvery is how often the sweep runs, after one at start.
const notificationRetentionEvery = time.Hour

// notificationRetentionBatch is the most rows one statement deletes.
const notificationRetentionBatch = 500

// notificationRetentionPassTimeout bounds one pass's work.
const notificationRetentionPassTimeout = 10 * time.Minute

// notificationRetentionStore is what the sweep needs of the database: one
// statement per rule. Each returns the user of every row it deleted.
type notificationRetentionStore interface {
	DeleteClosedNotifications(context.Context, sqlc.DeleteClosedNotificationsParams) ([]string, error)
	DeleteUnresolvedReadNotifications(context.Context, sqlc.DeleteUnresolvedReadNotificationsParams) ([]string, error)
	DeleteAgedNotifications(context.Context, sqlc.DeleteAgedNotificationsParams) ([]string, error)
	DeleteOverCapNotifications(context.Context, sqlc.DeleteOverCapNotificationsParams) ([]string, error)
}

// NotificationRetentionConfig holds the rules' limits (settings
// NotificationClosedRetentionKey and the rest). A zero duration or cap turns
// that rule off.
type NotificationRetentionConfig struct {
	Closed, Read, Created time.Duration
	RowCap                int
}

// NotificationRetention is the sweep. wake is the listing broker's notify for
// a set of users (SessionAPI.NotifyListingUsers); nil wakes nobody.
type NotificationRetention struct {
	store notificationRetentionStore
	wake  func(users ...string)
	cfg   NotificationRetentionConfig
	log   *zap.Logger
}

// NewNotificationRetention builds the sweep. Start it with Run.
func NewNotificationRetention(store notificationRetentionStore, wake func(users ...string), cfg NotificationRetentionConfig, log *zap.Logger) *NotificationRetention {
	if log == nil {
		log = zap.NewNop()
	}
	return &NotificationRetention{store: store, wake: wake, cfg: cfg, log: log}
}

// Run sweeps now and every notificationRetentionEvery until ctx ends.
func (r *NotificationRetention) Run(ctx context.Context) {
	// replica-safe: each statement deletes by id and batches, so several replicas may run the sweep at once
	t := time.NewTicker(notificationRetentionEvery)
	defer t.Stop()
	for {
		r.sweepOnce(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// notificationRule is one rule of the sweep: run deletes one batch and returns
// the owners of the rows it deleted.
type notificationRule struct {
	name string
	on   bool
	run  func(ctx context.Context, batch int32) ([]string, error)
}

// rules lists the sweep's rules in the order they run. The time rules run
// first, so the cap only counts what is left.
func (r *NotificationRetention) rules() []notificationRule {
	secs := func(d time.Duration) float64 { return d.Seconds() }
	return []notificationRule{
		{"closed", r.cfg.Closed > 0, func(ctx context.Context, batch int32) ([]string, error) {
			return r.store.DeleteClosedNotifications(ctx, sqlc.DeleteClosedNotificationsParams{
				RetentionSeconds: secs(r.cfg.Closed), RowLimit: batch,
			})
		}},
		{"unresolved_read", r.cfg.Read > 0, func(ctx context.Context, batch int32) ([]string, error) {
			return r.store.DeleteUnresolvedReadNotifications(ctx, sqlc.DeleteUnresolvedReadNotificationsParams{
				RetentionSeconds: secs(r.cfg.Read), RowLimit: batch,
			})
		}},
		{"aged", r.cfg.Created > 0, func(ctx context.Context, batch int32) ([]string, error) {
			return r.store.DeleteAgedNotifications(ctx, sqlc.DeleteAgedNotificationsParams{
				RetentionSeconds: secs(r.cfg.Created), RowLimit: batch,
			})
		}},
		{"over_cap", r.cfg.RowCap > 0, func(ctx context.Context, batch int32) ([]string, error) {
			return r.store.DeleteOverCapNotifications(ctx, sqlc.DeleteOverCapNotificationsParams{
				RowCap: int64(r.cfg.RowCap), RowLimit: batch,
			})
		}},
	}
}

// sweepOnce runs every enabled rule to the end: each rule deletes batches until
// one comes back short. It wakes the owners after each batch that deleted rows,
// and logs the counts. An error ends that rule for this pass and the next pass
// tries again.
func (r *NotificationRetention) sweepOnce(ctx context.Context) map[string]int {
	counts := map[string]int{}
	wctx, cancel := context.WithTimeout(ctx, notificationRetentionPassTimeout)
	defer cancel()
	for _, rule := range r.rules() {
		if !rule.on {
			continue
		}
		for {
			owners, err := rule.run(wctx, notificationRetentionBatch)
			if err != nil {
				if ctx.Err() == nil {
					r.log.Warn("notifications: retention batch failed", zap.String("scope", logging.ScopeAPI), zap.String("rule", rule.name), zap.Error(err))
				}
				break
			}
			if len(owners) > 0 {
				counts[rule.name] += len(owners)
				if r.wake != nil {
					r.wake(distinctStrings(owners)...)
				}
			}
			if len(owners) < notificationRetentionBatch {
				break
			}
		}
	}
	total := 0
	for _, n := range counts {
		total += n
	}
	if total > 0 {
		r.log.Info("notifications: retention deleted rows", zap.String("scope", logging.ScopeAPI),
			zap.Int("deleted", total), zap.Int("closed", counts["closed"]), zap.Int("unresolved_read", counts["unresolved_read"]),
			zap.Int("aged", counts["aged"]), zap.Int("over_cap", counts["over_cap"]))
	}
	return counts
}

// distinctStrings returns s without repeats, in first-seen order.
func distinctStrings(s []string) []string {
	seen := make(map[string]struct{}, len(s))
	out := make([]string, 0, len(s))
	for _, v := range s {
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}
