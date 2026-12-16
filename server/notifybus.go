package server

import (
	"context"
	"time"

	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/db"
)

// NotifyBus is the cross-replica wake-up channel the in-memory brokers publish
// to and listen on (IMM-3452, plan row P3 of docs/design/multiple-replicas.md).
// *db.Listener is the one implementation: a Postgres LISTEN/NOTIFY connection
// shared by the process. A nil bus leaves a broker local, as on one replica.
//
// A payload is an id and never data, and a wake-up is a hint: every consumer
// still reads the store, and keeps its poll as the backstop for a lost NOTIFY.
type NotifyBus interface {
	Subscribe(channel string, h db.NotifyHandler)
	OnResync(fn func(ctx context.Context) error)
	Notify(ctx context.Context, channel, payload string) error
}

// Channels the brokers use.
const (
	// ChannelSessionEvents carries a session id: events of that session were stored, or its run ended.
	ChannelSessionEvents = "session_events"
	// ChannelProjectFiles carries a files broker project key whose folder changed.
	ChannelProjectFiles = "project_files"
	// ChannelBlockedChanged carries no payload: the blocked set changed.
	ChannelBlockedChanged = "blocked_changed"
)

// publishTimeout bounds one NOTIFY, which runs off the caller's path.
const publishTimeout = 5 * time.Second

// publish sends payload on channel without blocking the caller. A failure is
// logged and dropped: the poll and the periodic resync are the backstop.
func publish(bus NotifyBus, log *zap.Logger, channel, payload string) {
	if bus == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), publishTimeout)
		defer cancel()
		if err := bus.Notify(ctx, channel, payload); err != nil && log != nil {
			log.Warn("publish a wake-up", zap.String("channel", channel), zap.Error(err))
		}
	}()
}

// attach makes b cross-replica over bus on channel: notify also publishes the
// id, a notification from any replica wakes the local streams of that id, and
// a (re)connect or the safety net resync wakes all of them, since a NOTIFY
// sent while the connection was down is gone.
func (b *eventBroker) attach(bus NotifyBus, channel string, log *zap.Logger) {
	if b == nil || bus == nil {
		return
	}
	b.mu.Lock()
	b.bus, b.channel, b.log = bus, channel, log
	b.mu.Unlock()
	bus.Subscribe(channel, func(_ context.Context, ids []string) error {
		for _, id := range ids {
			b.wake(id)
		}
		return nil
	})
	bus.OnResync(func(context.Context) error {
		b.wakeAll()
		return nil
	})
}

// wakeAll wakes every stream this broker holds.
func (b *eventBroker) wakeAll() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, m := range b.subs {
		for s := range m {
			select {
			case s.C <- struct{}{}:
			default:
			}
		}
	}
}
