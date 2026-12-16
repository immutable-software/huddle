package server

import (
	"context"
	"errors"
	"time"

	"github.com/andrewmyhre/huddle/db"
	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

// Provider slots in Postgres (IMM-3461, docs/design/multiple-replicas.md row
// P11). With a slotDB attached, providerSlots keeps no line in memory: every
// turn's claim is a row of provider_slot_holds, a waiter until granted_at is
// set. A grant runs in a transaction under pg_advisory_xact_lock of the
// provider, so the limit is exact across replicas, and any replica may grant
// a waiter that another replica owns. The owner learns of it by a NOTIFY on
// slotsChannel (over the process's one db.Listener) or, as the backstop, the
// poll. The holds of a replica that is not alive are deleted by a sweep.

const (
	// slotsChannel is the NOTIFY channel; the payload is the provider key.
	slotsChannel = "provider_slots"
	// slotsPollEvery is the backstop for a lost NOTIFY: each poll grants
	// every line a local waiter is on and reads the waiters' rows.
	slotsPollEvery = 2 * time.Second
	// slotsSweepEvery is how often holds of dead replicas are looked for.
	slotsSweepEvery = 10 * time.Second
	// slotsDBTimeout bounds one database round of a join, release or grant.
	slotsDBTimeout = 10 * time.Second
)

// slotDB is the database side of providerSlots.
// staleHold is a hold whose delete failed.
type staleHold struct {
	id  pgtype.UUID
	key string
}

type slotDB struct {
	pool  *pgxpool.Pool
	boot  string
	alive func(ctx context.Context, bootID string) (bool, error)
	log   *zap.Logger

	poll, sweep time.Duration
	wake        chan struct{}

	// local is this process's slots by hold id, waiting or granted, guarded
	// by providerSlots.mu.
	local map[string]*providerSlot
	// stale is holds whose release failed, deleted again at the next poll.
	stale []staleHold
}

// useDatabase moves s's lines to the database: boot is this replica's boot
// id, alive says whether another one is (ReplicaRegistry.Alive). Call it
// before any slot is taken. The returned run does the wake, poll and sweep
// until ctx ends; subscribe is how it hears of a NOTIFY (db.Listener).
func (s *providerSlots) useDatabase(pool *pgxpool.Pool, l *db.Listener, boot string, alive func(context.Context, string) (bool, error), log *zap.Logger) (run func(ctx context.Context)) {
	if log == nil {
		log = zap.NewNop()
	}
	d := &slotDB{pool: pool, boot: boot, alive: alive, log: log, poll: slotsPollEvery, sweep: slotsSweepEvery,
		wake: make(chan struct{}, 1), local: map[string]*providerSlot{}}
	s.mu.Lock()
	s.db = d
	s.mu.Unlock()
	if l != nil {
		l.Subscribe(slotsChannel, func(context.Context, []string) error {
			d.signal()
			return nil
		})
	}
	return func(ctx context.Context) { d.run(ctx, s) }
}

func (d *slotDB) signal() {
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// inTx runs fn in a transaction holding key's advisory lock.
func (d *slotDB) inTx(ctx context.Context, key string, fn func(q *sqlc.Queries) error) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := sqlc.New(d.pool).WithTx(tx)
	if err := q.LockProviderSlots(ctx, key); err != nil {
		return err
	}
	if err := fn(q); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// join takes a place in key's line: one insert and one grant round in a
// single transaction, so a provider with room grants it at once. When the
// database fails the slot is granted without a hold (fail open: a wedged
// database must not stop every turn), and the failure is logged.
func (d *slotDB) join(s *providerSlots, key string, limit int, authoritative bool, launchAt time.Time) *providerSlot {
	p := &providerSlot{s: s, key: key, ready: make(chan struct{}), launchAt: launchAt}
	id, err := newUUID()
	if err == nil {
		p.id = id
		s.mu.Lock()
		d.local[uuidString(id)] = p
		s.mu.Unlock()
		var granted []pgtype.UUID
		ctx, cancel := context.WithTimeout(context.Background(), slotsDBTimeout)
		err = d.inTx(ctx, key, func(q *sqlc.Queries) error {
			if err := q.UpsertProviderSlotLine(ctx, sqlc.UpsertProviderSlotLineParams{ProviderKey: key, LimitN: int32(limit), Authoritative: authoritative}); err != nil {
				return err
			}
			arg := sqlc.InsertProviderSlotHoldParams{ID: id, ProviderKey: key, BootID: d.boot}
			if !launchAt.IsZero() {
				arg.LaunchAt = pgtype.Timestamptz{Time: launchAt, Valid: true}
			}
			if err := q.InsertProviderSlotHold(ctx, arg); err != nil {
				return err
			}
			var gerr error
			granted, gerr = d.grantLocked(ctx, q, key)
			return gerr
		})
		cancel()
		if err == nil {
			p.row = true
			d.granted(s, key, granted)
			return p
		}
	}
	d.log.Warn("provider slots: join failed, granting without a hold", zap.String("provider", key), zap.Error(err))
	s.mu.Lock()
	delete(d.local, uuidString(p.id))
	p.granted = true
	close(p.ready)
	s.mu.Unlock()
	return p
}

// grantLocked grants waiters on key while the provider has room, in the
// order the in-memory line used: the waiters that are not tickets first come
// first served, except that after ticketEvery grants to them while a ticket
// waits the oldest ticket goes next (IMM-2438). The advisory lock of key
// must be held. It returns the holds granted.
func (d *slotDB) grantLocked(ctx context.Context, q *sqlc.Queries, key string) ([]pgtype.UUID, error) {
	line, err := q.GetProviderSlotLine(ctx, key)
	if err != nil {
		return nil, nil // no line: nobody has joined
	}
	held, err := q.CountProviderSlotsHeld(ctx, key)
	if err != nil {
		return nil, err
	}
	const unlimited = 1 << 30
	room := int(line.LimitN) - int(held)
	if line.LimitN == 0 {
		room = unlimited
	}
	skips := int(line.Skips)
	startSkips := skips
	var out []pgtype.UUID
	for room > 0 {
		n := int32(min(room, 500))
		waiters, err := q.ListProviderSlotWaiters(ctx, sqlc.ListProviderSlotWaitersParams{ProviderKey: key, MaxRows: n})
		if err != nil {
			return out, err
		}
		tickets, err := q.ListProviderSlotTickets(ctx, sqlc.ListProviderSlotTicketsParams{ProviderKey: key, MaxRows: n})
		if err != nil {
			return out, err
		}
		if len(waiters) == 0 && len(tickets) == 0 {
			break
		}
		ticketsWaiting, err := q.CountProviderSlotTickets(ctx, key)
		if err != nil {
			return out, err
		}
		left := int(ticketsWaiting)
		wi, ti, before := 0, 0, len(out)
		for room > 0 {
			var pick pgtype.UUID
			isTicket := false
			switch {
			case wi >= len(waiters) && ti >= len(tickets):
			case wi >= len(waiters):
				pick, isTicket = tickets[ti], true
			case ti < len(tickets) && skips >= ticketEvery:
				pick, isTicket = tickets[ti], true
			default:
				pick = waiters[wi]
			}
			if !pick.Valid || (wi >= len(waiters) && len(waiters) == int(n)) {
				break
			}
			if isTicket {
				ti++
				left--
				skips = 0
			} else {
				wi++
				if left > 0 {
					skips++
				}
			}
			if err := q.GrantProviderSlotHold(ctx, pick); err != nil {
				return out, err
			}
			out = append(out, pick)
			room--
		}
		if len(out) == before {
			break
		}
	}
	if skips != startSkips {
		if err := q.SetProviderSlotSkips(ctx, sqlc.SetProviderSlotSkipsParams{ProviderKey: key, Skips: int32(skips)}); err != nil {
			return out, err
		}
	}
	return out, nil
}

// granted marks the local slots among ids granted, and tells the other
// replicas when some of ids are theirs.
func (d *slotDB) granted(s *providerSlots, key string, ids []pgtype.UUID) {
	if len(ids) == 0 {
		return
	}
	foreign := false
	s.mu.Lock()
	for _, id := range ids {
		if p := d.local[uuidString(id)]; p != nil {
			d.markLocked(p)
		} else {
			foreign = true
		}
	}
	s.mu.Unlock()
	if foreign {
		d.notify(key)
	}
}

// markLocked grants a local slot. s.mu must be held.
func (d *slotDB) markLocked(p *providerSlot) {
	if p.granted || p.released {
		return
	}
	p.granted = true
	close(p.ready)
}

func (d *slotDB) notify(key string) {
	ctx, cancel := context.WithTimeout(context.Background(), slotsDBTimeout)
	defer cancel()
	if err := db.Notify(ctx, d.pool, slotsChannel, key); err != nil {
		d.log.Warn("provider slots: notify failed", zap.Error(err))
	}
}

// grantKey runs one grant round on key.
func (d *slotDB) grantKey(s *providerSlots, key string) {
	ctx, cancel := context.WithTimeout(context.Background(), slotsDBTimeout)
	defer cancel()
	var granted []pgtype.UUID
	err := d.inTx(ctx, key, func(q *sqlc.Queries) error {
		var err error
		granted, err = d.grantLocked(ctx, q, key)
		return err
	})
	if err != nil {
		d.log.Warn("provider slots: grant failed", zap.String("provider", key), zap.Error(err))
		return
	}
	d.granted(s, key, granted)
}

// release deletes p's hold, or its place in the line, and grants the next.
func (d *slotDB) release(s *providerSlots, p *providerSlot) {
	s.mu.Lock()
	delete(d.local, uuidString(p.id))
	s.mu.Unlock()
	if !p.row {
		return
	}
	d.deleteHold(s, p.id, p.key)
}

func (d *slotDB) deleteHold(s *providerSlots, id pgtype.UUID, key string) {
	ctx, cancel := context.WithTimeout(context.Background(), slotsDBTimeout)
	defer cancel()
	var granted []pgtype.UUID
	// The advisory lock first, then the row, in the order a grant takes
	// them, so a delete and a grant of the same row cannot wait on each other.
	err := d.inTx(ctx, key, func(q *sqlc.Queries) error {
		if _, err := q.DeleteProviderSlotHold(ctx, id); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		var err error
		granted, err = d.grantLocked(ctx, q, key)
		return err
	})
	if err != nil {
		d.log.Warn("provider slots: release failed, retrying at the next poll", zap.Error(err))
		s.mu.Lock()
		d.stale = append(d.stale, staleHold{id: id, key: key})
		s.mu.Unlock()
		return
	}
	d.granted(s, key, granted)
	d.notify(key) // a slot is free: the owners of waiters granted by it hear of it
}

// setLimit stores an edited limit and grants the waiters it lets in.
func (d *slotDB) setLimit(s *providerSlots, key string, limit int) {
	ctx, cancel := context.WithTimeout(context.Background(), slotsDBTimeout)
	defer cancel()
	var granted []pgtype.UUID
	err := d.inTx(ctx, key, func(q *sqlc.Queries) error {
		if err := q.UpsertProviderSlotLine(ctx, sqlc.UpsertProviderSlotLineParams{ProviderKey: key, LimitN: int32(limit), Authoritative: true}); err != nil {
			return err
		}
		var err error
		granted, err = d.grantLocked(ctx, q, key)
		return err
	})
	if err != nil {
		d.log.Warn("provider slots: set limit failed", zap.String("provider", key), zap.Error(err))
		return
	}
	d.granted(s, key, granted)
	d.notify(key)
}

// promote moves a waiting hold to the front of its line.
func (d *slotDB) promote(p *providerSlot) bool {
	ctx, cancel := context.WithTimeout(context.Background(), slotsDBTimeout)
	defer cancel()
	if !p.row {
		return false
	}
	if _, err := sqlc.New(d.pool).PromoteProviderSlotHold(ctx, p.id); err != nil {
		return false
	}
	return true
}

// places is the line place of every local waiting slot (or of only, when
// given).
func (d *slotDB) places(s *providerSlots, only *providerSlot) map[*providerSlot]int {
	s.mu.Lock()
	byID := map[string]*providerSlot{}
	keys := map[string]bool{}
	var ids []pgtype.UUID
	for sid, p := range d.local {
		if p.granted || p.released || !p.row || (only != nil && p != only) {
			continue
		}
		byID[sid] = p
		keys[p.key] = true
		ids = append(ids, p.id)
	}
	s.mu.Unlock()
	out := map[*providerSlot]int{}
	if len(ids) == 0 {
		return out
	}
	ks := make([]string, 0, len(keys))
	for k := range keys {
		ks = append(ks, k)
	}
	ctx, cancel := context.WithTimeout(context.Background(), slotsDBTimeout)
	defer cancel()
	rows, err := sqlc.New(d.pool).ListProviderSlotLinePlaces(ctx, sqlc.ListProviderSlotLinePlacesParams{Keys: ks, Ids: ids})
	if err != nil {
		d.log.Warn("provider slots: read places failed", zap.Error(err))
		return out
	}
	for _, r := range rows {
		if p := byID[uuidString(r.ID)]; p != nil {
			out[p] = int(r.Place)
		}
	}
	return out
}

func (d *slotDB) counts(key string) (running, waiting int) {
	ctx, cancel := context.WithTimeout(context.Background(), slotsDBTimeout)
	defer cancel()
	q := sqlc.New(d.pool)
	h, _ := q.CountProviderSlotsHeld(ctx, key)
	w, _ := q.CountProviderSlotsWaiting(ctx, key)
	return int(h), int(w)
}

// run is the wake, poll and sweep loop. On a NOTIFY it reads the rows of the
// local waiters; on the poll it also grants every line a local waiter is on
// (a lost NOTIFY, a changed limit) and retries failed releases; the sweep
// deletes the holds of dead replicas.
func (d *slotDB) run(ctx context.Context, s *providerSlots) {
	// replica-safe: every grant and sweep runs in a transaction under the provider's advisory lock, so any number of replicas may run it
	poll := time.NewTicker(d.poll)
	// replica-safe: deleting the holds of a dead owner is idempotent and the grant after it is under the advisory lock
	sweep := time.NewTicker(d.sweep)
	defer poll.Stop()
	defer sweep.Stop()
	defer d.leave(s)
	for {
		select {
		case <-ctx.Done():
			return
		case <-d.wake:
			d.readLocal(s)
		case <-poll.C:
			d.pollOnce(s)
		case <-sweep.C:
			d.sweepDead(ctx, s)
		}
	}
}

// pollOnce is the backstop round.
func (d *slotDB) pollOnce(s *providerSlots) {
	s.mu.Lock()
	stale := d.stale
	d.stale = nil
	keys := map[string]bool{}
	for _, p := range d.local {
		if !p.granted && !p.released {
			keys[p.key] = true
		}
	}
	s.mu.Unlock()
	for _, id := range stale {
		d.deleteHold(s, id.id, id.key)
	}
	for k := range keys {
		d.grantKey(s, k)
	}
	d.readLocal(s)
}

// readLocal closes the ready channel of every local waiter whose row is
// granted, and puts back the row of one that is gone (swept by a replica
// that thought this one dead).
func (d *slotDB) readLocal(s *providerSlots) {
	s.mu.Lock()
	var ids []pgtype.UUID
	for _, p := range d.local {
		if !p.granted && !p.released && p.row {
			ids = append(ids, p.id)
		}
	}
	s.mu.Unlock()
	if len(ids) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), slotsDBTimeout)
	defer cancel()
	rows, err := sqlc.New(d.pool).ListProviderSlotHolds(ctx, ids)
	if err != nil {
		d.log.Warn("provider slots: read holds failed", zap.Error(err))
		return
	}
	seen := map[string]bool{}
	s.mu.Lock()
	for _, r := range rows {
		sid := uuidString(r.ID)
		seen[sid] = true
		if r.Granted {
			if p := d.local[sid]; p != nil {
				d.markLocked(p)
			}
		}
	}
	var lost []*providerSlot
	for _, id := range ids {
		sid := uuidString(id)
		if p := d.local[sid]; p != nil && !seen[sid] && !p.granted && !p.released {
			lost = append(lost, p)
		}
	}
	s.mu.Unlock()
	for _, p := range lost {
		arg := sqlc.InsertProviderSlotHoldParams{ID: p.id, ProviderKey: p.key, BootID: d.boot}
		if !p.launchAt.IsZero() {
			arg.LaunchAt = pgtype.Timestamptz{Time: p.launchAt, Valid: true}
		}
		if err := sqlc.New(d.pool).InsertProviderSlotHold(ctx, arg); err != nil {
			d.log.Warn("provider slots: put back a waiter's row failed", zap.Error(err))
		}
	}
}

// sweepDead deletes the holds of every replica that is not alive, then
// grants the lines they were on.
func (d *slotDB) sweepDead(ctx context.Context, s *providerSlots) {
	if d.alive == nil {
		return
	}
	c, cancel := context.WithTimeout(ctx, slotsDBTimeout)
	defer cancel()
	boots, err := sqlc.New(d.pool).ListProviderSlotBootIDs(c)
	if err != nil {
		d.log.Warn("provider slots: list owners failed", zap.Error(err))
		return
	}
	for _, b := range boots {
		if b == d.boot {
			continue
		}
		ok, err := d.alive(c, b)
		if err != nil || ok {
			continue
		}
		keys, err := sqlc.New(d.pool).DeleteProviderSlotHoldsOfBoot(c, b)
		if err != nil {
			d.log.Warn("provider slots: sweep failed", zap.String("boot", b), zap.Error(err))
			continue
		}
		seen := map[string]bool{}
		for _, k := range keys {
			if !seen[k] {
				seen[k] = true
				d.grantKey(s, k)
				d.notify(k)
			}
		}
	}
}

// sweepOnce is sweepDead for a test.
func (d *slotDB) sweepOnce(ctx context.Context, s *providerSlots) { d.sweepDead(ctx, s) }

// leave deletes this replica's holds on a clean stop, so the lines move at
// once instead of when the sweep finds the replica dead.
func (d *slotDB) leave(s *providerSlots) {
	ctx, cancel := context.WithTimeout(context.Background(), slotsDBTimeout)
	defer cancel()
	keys, err := sqlc.New(d.pool).DeleteProviderSlotHoldsOfBoot(ctx, d.boot)
	if err != nil {
		return
	}
	seen := map[string]bool{}
	for _, k := range keys {
		if !seen[k] {
			seen[k] = true
			d.grantKey(s, k)
			d.notify(k)
		}
	}
}
