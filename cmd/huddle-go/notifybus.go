package main

import (
	"context"
	"sync"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/db"
)

// attachNotify makes the in-memory brokers cross-replica (IMM-3452): the
// session event streams, the project file streams and the blocked set publish
// and listen over one Listener (db/notify.go) on pool's database. runBackground
// runs it (runNotify). A part that is nil is skipped.
func (d *deps) attachNotify(pool *pgxpool.Pool) {
	if pool == nil {
		return
	}
	l := db.NewListener(pool, db.ListenerOptions{})
	d.notifier = l
	d.sessionAPI.WithNotifyBus(l)
	if d.projectFiles != nil {
		d.projectFiles.AttachNotify(l)
		if d.filesWrite != nil {
			d.filesWrite.WithChangeSignal(d.projectFiles)
		}
	}
	d.blocked.AttachNotify(l)
}

// runNotify runs the shared Listener until ctx ends, in the background, and
// returns the function that stops it and waits.
func (d *deps) runNotify(ctx context.Context, log *zap.Logger) (stop func()) {
	if d.notifier == nil {
		return func() {}
	}
	var wg sync.WaitGroup
	lctx, cancel := context.WithCancel(ctx)
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = d.notifier.Run(lctx, func(msg string, err error) {
			if log != nil {
				log.Warn(msg, zap.Error(err))
			}
		})
	}()
	return func() { cancel(); wg.Wait() }
}
