package main

import (
	"github.com/andrewmyhre/huddle/db"
	"github.com/andrewmyhre/huddle/server"
)

// attachNotify makes the in-memory brokers cross-replica (IMM-3452): the
// session event streams, the project file streams and the blocked set publish
// and listen over the process's one Listener (d.listener, db/notify.go, run by
// runBackground), alongside the policy sync and the listing broker (IMM-3449).
// It opens no connection of its own. A part that is nil is skipped.
func (d *deps) attachNotify() {
	l := d.listener
	if l == nil {
		return
	}
	d.attachNotifyBus(l)
}

// attachNotifyBus subscribes the brokers on bus.
func (d *deps) attachNotifyBus(bus interface {
	server.NotifyBus
}) {
	d.sessionAPI.WithNotifyBus(bus)
	if d.projectFiles != nil {
		d.projectFiles.AttachNotify(bus)
		if d.filesWrite != nil {
			d.filesWrite.WithChangeSignal(d.projectFiles)
		}
	}
	d.blocked.AttachNotify(bus)
}

var _ server.NotifyBus = (*db.Listener)(nil)
