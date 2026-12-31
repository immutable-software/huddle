package server

import (
	"context"
	"errors"

	"github.com/danielgtaylor/huma/v2"
)

// ConversationReleasePath releases an idle session's harness pod (IMM-3640).
const ConversationReleasePath = ConversationPath + "/release"

// Release is POST .../conversations/{conversationID}/release (IMM-3640): an idle session that still holds its harness
// pod gives it back. The harness stops and the session stays idle and resumable (the same end state as a restart), so
// the next message starts a new pod on the same SDK session and keeps the permission mode. It needs the right Stop
// needs. 409 unless the session is idle; a session with no pod is answered as it is (200), so a repeat or a release
// that raced another changes nothing.
func (a *SessionAPI) Release(ctx context.Context, in *SessionInput) (*ConversationOutput, error) {
	row, err := a.participantSession(ctx, in.ProjectID, in.SessionID)
	if err != nil {
		return nil, err
	}
	if row.Status != SessionIdle {
		return nil, huma.Error409Conflict("only an idle session can release its pod")
	}
	if row.SingleReply {
		return nil, huma.Error409Conflict(errSingleReply.Error())
	}
	id := uuidString(row.ID)
	if !a.runner.harnessLive(ctx, id) {
		return a.Get(ctx, &GetSessionInput{ProjectID: in.ProjectID, SessionID: in.SessionID})
	}
	defer a.runner.forgetPods()
	// A release changes the pods list whoever reads the session (IMM-3737); deferred, so after the pod is gone.
	defer a.runner.listing.notifyAll()
	defer a.wakeStream(in.SessionID)
	if run := a.runner.activeSession(id); run != nil {
		// The run here decides it, by the rules the idle timer uses (IMM-3641): nothing is released while a turn, a
		// prompt, a sub-agent or a shell holds the pod, and the answer says what does.
		released, blocker, err := run.requestRelease(ctx, SessionEndIdleRelease)
		switch {
		case errors.Is(err, errLabRunEnded):
			// Ended meanwhile: as it is now.
		case err != nil:
			return nil, a.internal(ctx, "release the pod", err)
		case !released:
			return nil, huma.Error409Conflict("the pod cannot be released now: " + blocker)
		default:
			// Released: the run is ending now. Answer once it has, with a fresh pod listing, so the read says
			// harness_live false rather than the run (or a cached listing) that was still there a moment ago.
			select {
			case <-run.finished:
			case <-ctx.Done():
			}
		}
		a.runner.forgetPods()
		return a.Get(ctx, &GetSessionInput{ProjectID: in.ProjectID, SessionID: in.SessionID})
	}
	// A pod with no run here (one the driver lists, whose run ended or is on another server): end it as a restart does.
	return a.endHarness(ctx, in, row, SessionEndIdleRelease, "session pod released by the user")
}
