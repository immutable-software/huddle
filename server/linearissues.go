package server

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/integrations/linear"
)

// LinearIssues is the store of the Linear issue states a session's linked
// issue key shows (IMM-3370, docs/design/linear-integration.md sections 2, 4
// and 5).
//
// Lookup is the read: it answers from the linear_issues table only and never
// calls Linear. A key with no row, or a row older than LinearIssueStaleAfter,
// is queued for a background fetch and the read answers what it has (nothing
// for a miss, the stale row for a stale one).
//
// Only keys whose team key is a team the session's project links are matched
// or fetched (owner decision, IMM-3362): a key of any other prefix is not
// looked at. The fetcher groups queued keys per organization and team and
// asks Linear for up to linear.MaxIssuesPerQuery of them in one GraphQL query,
// with the organization's own token, at most linearIssueWorkers queries at
// once and at most one in flight per organization and team. A key already
// queued or in flight is not queued again; a key Linear did not answer is not
// asked again for LinearIssueStaleAfter.
//
// Rate limits: when Linear refuses for its rate limit, or its headers say the
// budget is nearly spent, the organization's queue waits until the reset
// Linear gave (or a doubling backoff from linearBackoffMin to
// linearBackoffMax when it gave none); the refused keys stay queued. A 401 or
// 403 means the grant no longer works: the organization is marked
// needs_reconnect (LinearTokens.MarkNeedsReconnect), which stops further
// fetches until an admin connects Linear again.
type LinearIssues struct {
	q      linearIssueQueries
	tokens linearIssueTokens
	hc     *http.Client
	now    func() time.Time
	wait   func(ctx context.Context, d time.Duration) error
	log    *zap.Logger

	mu      sync.Mutex
	ctx     context.Context // set by Start; nil: nothing is fetched
	queues  map[linearQueueKey]*linearQueue
	miss    map[linearMissKey]time.Time
	pause   map[pgtype.UUID]time.Time
	backoff map[pgtype.UUID]time.Duration
	sem     chan struct{}
	wg      sync.WaitGroup
}

// The fetch policy.
const (
	// LinearIssueStaleAfter is how long a stored state is shown without
	// being fetched again (design section 4: ten minutes, until the webhook
	// keeps rows current).
	LinearIssueStaleAfter = 10 * time.Minute
	// linearIssueWorkers bounds the queries in flight across organizations.
	linearIssueWorkers = 4
	// linearIssueQueueCap bounds the keys queued for one organization and
	// team; more are dropped and a later read queues them again.
	linearIssueQueueCap = 500
	// linearIssueLookupCap bounds the keys one read looks at.
	linearIssueLookupCap = 200
	// linearBackoffMin and linearBackoffMax bound the wait after a rate limit
	// with no reset time, or a failed call.
	linearBackoffMin = 30 * time.Second
	linearBackoffMax = 15 * time.Minute
	// linearRateFloor: when Linear says this few requests are left, the
	// organization waits for the reset rather than spend the last ones.
	linearRateFloor = 5
	// linearFetchTimeout bounds one fetch (the token and the query).
	linearFetchTimeout = 20 * time.Second
	// linearMissCap bounds the remembered misses before expired ones are
	// dropped.
	linearMissCap = 10000
)

// linearIssueQueries is what the store needs of the database (sqlc.Queries).
type linearIssueQueries interface {
	ListLinearIssues(ctx context.Context, arg sqlc.ListLinearIssuesParams) ([]sqlc.LinearIssue, error)
	UpsertLinearIssue(ctx context.Context, arg sqlc.UpsertLinearIssueParams) (int64, error)
	ListProjectLinearTeams(ctx context.Context, projectID pgtype.UUID) ([]sqlc.ListProjectLinearTeamsRow, error)
}

// linearIssueTokens is the organization's token store (LinearTokens).
type linearIssueTokens interface {
	AccessToken(ctx context.Context, org pgtype.UUID) (string, error)
	MarkNeedsReconnect(ctx context.Context, org pgtype.UUID) error
}

type linearQueueKey struct {
	org  pgtype.UUID
	team string
}

type linearMissKey struct {
	org pgtype.UUID
	key string
}

// linearQueue is one organization and team's queued keys. order keeps the
// order they were queued in; queued and inflight dedupe.
type linearQueue struct {
	order    []string
	queued   map[string]int // key to issue number
	inflight map[string]bool
	running  bool
}

// LinearIssue is a stored issue state, as the session read will show it.
type LinearIssue struct {
	Key       string
	URL       string
	TeamID    string
	StateID   string
	StateName string
	// StateType is Linear's state type (triage, backlog, unstarted,
	// started, completed, canceled); linear.StageOf maps it to a stage.
	StateType string
	UpdatedAt time.Time
	FetchedAt time.Time
	// Stale: the row is older than LinearIssueStaleAfter and a fetch was
	// queued; it is still the best answer there is.
	Stale bool
}

// NewLinearIssues returns the store. tokens is the organization token store
// (LinearTokens); Linear is reached through the public-address client.
func NewLinearIssues(pool *pgxpool.Pool, tokens *LinearTokens, log *zap.Logger) *LinearIssues {
	var q linearIssueQueries
	if pool != nil {
		q = sqlc.New(pool)
	}
	var ts linearIssueTokens
	if tokens != nil {
		ts = tokens
	}
	return newLinearIssues(q, ts, newProviderClient(nil), log)
}

func newLinearIssues(q linearIssueQueries, tokens linearIssueTokens, hc *http.Client, log *zap.Logger) *LinearIssues {
	if log == nil {
		log = zap.NewNop()
	}
	return &LinearIssues{q: q, tokens: tokens, hc: hc, now: time.Now, wait: sleepCtx, log: log,
		queues: map[linearQueueKey]*linearQueue{}, miss: map[linearMissKey]time.Time{},
		pause: map[pgtype.UUID]time.Time{}, backoff: map[pgtype.UUID]time.Duration{},
		sem: make(chan struct{}, linearIssueWorkers)}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Start lets the store fetch in the background until ctx ends. The returned
// function stops it and waits for the fetches in flight.
func (l *LinearIssues) Start(ctx context.Context) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	l.mu.Lock()
	l.ctx = ctx
	l.mu.Unlock()
	return func() {
		cancel()
		l.wg.Wait()
	}
}

// Lookup answers the stored state of the issue keys a project's sessions
// name, by upper-case key. It reads the database only. Keys whose team key the
// project does not link are ignored; a linked key with no row, or a stale one,
// is queued for a background fetch.
func (l *LinearIssues) Lookup(ctx context.Context, org, project pgtype.UUID, keys []string) (map[string]LinearIssue, error) {
	out := map[string]LinearIssue{}
	if l == nil || l.q == nil || len(keys) == 0 {
		return out, nil
	}
	teams, err := l.q.ListProjectLinearTeams(ctx, project)
	if err != nil {
		return nil, err
	}
	linked := map[string]string{} // team key to team id
	for _, t := range teams {
		if t.OrganizationID != org {
			continue
		}
		if _, ok := linked[t.TeamKey]; !ok {
			linked[t.TeamKey] = t.TeamID
		}
	}
	if len(linked) == 0 {
		return out, nil
	}
	type want struct {
		team   string
		number int
	}
	wanted := map[string]want{}
	var ids []string
	for _, k := range keys {
		k = strings.ToUpper(strings.TrimSpace(k))
		teamKey, n, ok := linear.ParseIssueKey(k)
		if !ok {
			continue
		}
		team, ok := linked[teamKey]
		if !ok {
			continue
		}
		if _, dup := wanted[k]; dup {
			continue
		}
		wanted[k] = want{team: team, number: n}
		ids = append(ids, k)
		if len(ids) >= linearIssueLookupCap {
			break
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := l.q.ListLinearIssues(ctx, sqlc.ListLinearIssuesParams{OrganizationID: org, Identifiers: ids})
	if err != nil {
		return nil, err
	}
	now := l.now()
	for _, r := range rows {
		w, ok := wanted[r.Identifier]
		if !ok || r.TeamID != w.team {
			// A row of another team than the linked one (the team key now
			// names a different team): not shown, fetched again.
			continue
		}
		iss := LinearIssue{Key: r.Identifier, URL: r.Url, TeamID: r.TeamID, StateID: r.StateID, StateName: r.StateName,
			StateType: r.StateType, UpdatedAt: r.LinearUpdatedAt.Time, FetchedAt: r.FetchedAt.Time}
		iss.Stale = !r.FetchedAt.Valid || now.Sub(r.FetchedAt.Time) >= LinearIssueStaleAfter
		out[r.Identifier] = iss
	}
	var queue []linearQueued
	for _, k := range ids {
		if iss, ok := out[k]; ok && !iss.Stale {
			continue
		}
		w := wanted[k]
		queue = append(queue, linearQueued{team: w.team, key: k, number: w.number})
	}
	l.enqueue(org, queue)
	return out, nil
}

// linearQueued is one key to fetch.
type linearQueued struct {
	team, key string
	number    int
}

// enqueue queues a read's keys for their organization and team, skipping a
// key that is queued or in flight already, was a miss lately, or whose queue
// is full. All are queued under one lock before any worker starts, so the
// keys of one read share batches. It starts each queue's worker when none
// runs.
func (l *LinearIssues) enqueue(org pgtype.UUID, items []linearQueued) {
	if len(items) == 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ctx == nil || l.ctx.Err() != nil {
		return
	}
	now := l.now()
	var start []linearQueueKey
	for _, it := range items {
		mk := linearMissKey{org, it.key}
		if until, ok := l.miss[mk]; ok {
			if now.Before(until) {
				continue
			}
			delete(l.miss, mk)
		}
		qk := linearQueueKey{org: org, team: it.team}
		q := l.queues[qk]
		if q == nil {
			q = &linearQueue{queued: map[string]int{}, inflight: map[string]bool{}}
			l.queues[qk] = q
		}
		if _, ok := q.queued[it.key]; ok || q.inflight[it.key] || len(q.queued) >= linearIssueQueueCap {
			continue
		}
		q.queued[it.key] = it.number
		q.order = append(q.order, it.key)
		if !q.running {
			q.running = true
			start = append(start, qk)
		}
	}
	for _, qk := range start {
		l.wg.Add(1)
		go l.run(l.ctx, qk)
	}
}

// run works one organization and team's queue until it is empty: wait out a
// pause, take a slot, fetch one batch, repeat.
func (l *LinearIssues) run(ctx context.Context, qk linearQueueKey) {
	defer l.wg.Done()
	for {
		l.mu.Lock()
		q := l.queues[qk]
		if len(q.order) == 0 || ctx.Err() != nil {
			q.running = false
			if len(q.order) == 0 && len(q.inflight) == 0 {
				delete(l.queues, qk)
			}
			l.mu.Unlock()
			return
		}
		until := l.pause[qk.org]
		l.mu.Unlock()
		if d := until.Sub(l.now()); d > 0 {
			if l.wait(ctx, d) != nil {
				continue // ctx ended: the top of the loop stops
			}
		}
		select {
		case l.sem <- struct{}{}:
		case <-ctx.Done():
			continue
		}
		l.mu.Lock()
		// A pause may have been set while this worker waited for a slot.
		if l.pause[qk.org].After(l.now()) {
			l.mu.Unlock()
			<-l.sem
			continue
		}
		n := min(len(q.order), linear.MaxIssuesPerQuery)
		batch := make(map[string]int, n)
		for _, k := range q.order[:n] {
			batch[k] = q.queued[k]
			q.inflight[k] = true
			delete(q.queued, k)
		}
		q.order = append([]string(nil), q.order[n:]...)
		l.mu.Unlock()

		requeue := l.fetch(ctx, qk, batch)

		l.mu.Lock()
		for k := range batch {
			delete(q.inflight, k)
		}
		// A batch to try again goes back at the front, in key order.
		var again []string
		for k := range requeue {
			if _, ok := q.queued[k]; !ok {
				q.queued[k] = requeue[k]
				again = append(again, k)
			}
		}
		sort.Strings(again)
		q.order = append(again, q.order...)
		l.mu.Unlock()
		<-l.sem
	}
}

// fetch asks Linear for one batch and stores the answer. It answers the keys
// to queue again (a rate limit); every other outcome settles the batch.
func (l *LinearIssues) fetch(ctx context.Context, qk linearQueueKey, batch map[string]int) map[string]int {
	if l.tokens == nil {
		l.missAll(qk.org, batch, LinearIssueStaleAfter)
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, linearFetchTimeout)
	defer cancel()
	org := uuidString(qk.org)
	tok, err := l.tokens.AccessToken(ctx, qk.org)
	switch {
	case errors.Is(err, ErrLinearReconnect), errors.Is(err, ErrLinearNotConnected):
		// Nothing to fetch with until an admin connects Linear (again).
		l.missAll(qk.org, batch, LinearIssueStaleAfter)
		l.setPause(qk.org, LinearIssueStaleAfter)
		return nil
	case err != nil:
		l.log.Warn("linear issues: no access token", zap.String("organization", org), zap.Error(err))
		l.missAll(qk.org, batch, linearBackoffMin)
		l.setPause(qk.org, l.nextBackoff(qk.org))
		return nil
	}
	numbers := make([]int, 0, len(batch))
	for _, n := range batch {
		numbers = append(numbers, n)
	}
	sort.Ints(numbers)
	issues, rl, err := linear.NewClient(linear.AppConfig{}, l.hc).WithClock(l.now).Issues(ctx, tok, qk.team, numbers)
	var limited *linear.RateLimitedError
	switch {
	case errors.Is(err, linear.ErrRefused):
		l.log.Info("linear issues: the grant was refused; the organization must connect Linear again", zap.String("organization", org))
		if err := l.tokens.MarkNeedsReconnect(ctx, qk.org); err != nil {
			l.log.Warn("linear issues: could not mark needs_reconnect", zap.String("organization", org), zap.Error(err))
		}
		l.missAll(qk.org, batch, LinearIssueStaleAfter)
		l.setPause(qk.org, LinearIssueStaleAfter)
		return nil
	case errors.As(err, &limited):
		var d time.Duration
		if r := limited.Reset.Sub(l.now()); r > 0 {
			d = min(r, linearBackoffMax)
		} else {
			d = l.nextBackoff(qk.org)
		}
		l.log.Warn("linear issues: rate limited", zap.String("organization", org), zap.Duration("wait", d))
		l.setPause(qk.org, d)
		return batch
	case err != nil:
		l.log.Warn("linear issues: fetch failed", zap.String("organization", org), zap.Error(err))
		l.missAll(qk.org, batch, linearBackoffMin)
		l.setPause(qk.org, l.nextBackoff(qk.org))
		return nil
	}
	l.mu.Lock()
	delete(l.backoff, qk.org)
	l.mu.Unlock()
	if rl.Remaining >= 0 && rl.Remaining <= linearRateFloor {
		if d := rl.Reset.Sub(l.now()); d > 0 {
			l.setPause(qk.org, min(d, linearBackoffMax))
		} else {
			l.setPause(qk.org, linearBackoffMin)
		}
	}
	for _, iss := range issues {
		if _, ok := batch[iss.Identifier]; !ok {
			continue
		}
		_, err := l.q.UpsertLinearIssue(ctx, sqlc.UpsertLinearIssueParams{OrganizationID: qk.org, Identifier: iss.Identifier,
			IssueID: iss.ID, TeamID: iss.TeamID, StateID: iss.StateID, StateName: iss.StateName, StateType: iss.StateType,
			Url: iss.URL, LinearUpdatedAt: pgtype.Timestamptz{Time: iss.UpdatedAt, Valid: true}})
		if err != nil {
			l.log.Warn("linear issues: store failed", zap.String("organization", org), zap.Error(err))
		}
	}
	// Every key of the batch is settled for the staleness window: a stored
	// one is fresh now, and one Linear did not answer (deleted, moved to
	// another team, or an older answer than a stored webhook's) is not asked
	// for again on every read.
	l.missAll(qk.org, batch, LinearIssueStaleAfter)
	return nil
}

// missAll remembers keys not to queue again for d.
func (l *LinearIssues) missAll(org pgtype.UUID, keys map[string]int, d time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if len(l.miss) >= linearMissCap {
		for k, until := range l.miss {
			if !now.Before(until) {
				delete(l.miss, k)
			}
		}
	}
	for k := range keys {
		if len(l.miss) >= linearMissCap {
			return
		}
		l.miss[linearMissKey{org, k}] = now.Add(d)
	}
}

// setPause holds the organization's queues for d, never shortening a longer
// pause already set.
func (l *LinearIssues) setPause(org pgtype.UUID, d time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if until := l.now().Add(d); until.After(l.pause[org]) {
		l.pause[org] = until
	}
}

// nextBackoff doubles the organization's backoff, from linearBackoffMin to
// linearBackoffMax; a successful fetch resets it.
func (l *LinearIssues) nextBackoff(org pgtype.UUID) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	d := l.backoff[org]
	if d == 0 {
		d = linearBackoffMin
	} else {
		d = min(2*d, linearBackoffMax)
	}
	l.backoff[org] = d
	return d
}
