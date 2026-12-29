package server

import (
	"context"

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
	if !a.runner.harnessLive(ctx, uuidString(row.ID)) {
		return a.Get(ctx, &GetSessionInput{ProjectID: in.ProjectID, SessionID: in.SessionID})
	}
	defer a.runner.forgetPods()
	defer a.wakeStream(in.SessionID)
	return a.endHarness(ctx, in, row, SessionEndRestart, "session pod released by the user")
}
