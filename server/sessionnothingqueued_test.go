package server

import (
	"errors"
	"net/http"
	"testing"
)

// TestAttachmentsOnlySendResumesIdleSession (IMM-3632): a send with blank
// text and an attachment to a session with a message queued for nothing is
// not "nothing to send": the attachment is the message. It resumed through
// the automatic-resume check and failed with errNothingQueued.
func TestAttachmentsOnlySendResumesIdleSession(t *testing.T) {
	t.Parallel()
	host := newFileHost(t, true, map[string][]byte{"/a.png": testPNG}, nil)
	rig := attachmentRig(t, nil, attachmentPolicyFor(t, "127.0.0.0/8", host))
	id := createdID(t, rig.createWith(t, "hello", attachmentsBody()))
	rig.waitTurns(t, id, 1)
	rig.endIdle(t, id, 0)
	launches := len(rig.launcher.all())

	rec := rig.sendWith(t, id, "", attachmentsBody(host.srv.URL+"/a.png?"+attachmentQuery))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("attachments-only send = %d %s, want 202", rec.Code, rec.Body)
	}
	waitUntil(t, "relaunched", func() bool { return len(rig.launcher.all()) == launches+1 })
}

// TestUserSendNothingQueuedIsConflict (IMM-3632): if a user send ever finds
// its resume has nothing queued (the startup sweep sent it first), the
// answer is a clean 409, never an unexpected-error 500.
func TestUserSendNothingQueuedIsConflict(t *testing.T) {
	t.Parallel()
	err := userSendErr(errNothingQueued)
	var he interface{ GetStatus() int }
	if !errors.As(err, &he) || he.GetStatus() != http.StatusConflict {
		t.Fatalf("userSendErr = %v, want a 409", err)
	}
}
