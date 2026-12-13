package server

import (
	"context"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// Pins (IMM-3299, part of IMM-3129): a person's own mark on a session, so the
// UI can list it first for them. A pin is personal and private: it is keyed by
// the caller's own subject, the list and the read show only the caller's, and
// no route reads or writes another person's. Pinning needs the same
// permission as reading the session, and a session the caller cannot see (of
// another project, or another person's for a ReadOwn caller) answers 404 as
// everywhere. Pinning and unpinning are idempotent.

// ConversationPinPath pins (PUT) or unpins (DELETE) a session for the caller.
const ConversationPinPath = ConversationPath + "/pin"

// SessionPinOutput is the response of PUT and DELETE .../pin.
type SessionPinOutput struct {
	Body struct {
		Pinned bool `json:"pinned" doc:"Whether the caller has the session pinned after the call: true for PUT, false for DELETE."`
	}
}

// PinSession is PUT .../conversations/{conversationID}/pin. A project token is
// refused: a pin is a person's.
func (a *SessionAPI) PinSession(ctx context.Context, in *SessionInput) (*SessionPinOutput, error) {
	s, row, err := a.pinTarget(ctx, in)
	if err != nil {
		return nil, err
	}
	if err := a.q.PinSession(ctx, sqlc.PinSessionParams{UserID: s.UserID, SessionID: row.ID}); err != nil {
		return nil, a.internal(ctx, "pin session", err)
	}
	// A pin is per person: wake only this person's streams.
	a.listingChangedFor(s.UserID)
	out := &SessionPinOutput{}
	out.Body.Pinned = true
	return out, nil
}

// UnpinSession is DELETE .../conversations/{conversationID}/pin.
func (a *SessionAPI) UnpinSession(ctx context.Context, in *SessionInput) (*SessionPinOutput, error) {
	s, row, err := a.pinTarget(ctx, in)
	if err != nil {
		return nil, err
	}
	if err := a.q.UnpinSession(ctx, sqlc.UnpinSessionParams{UserID: s.UserID, SessionID: row.ID}); err != nil {
		return nil, a.internal(ctx, "unpin session", err)
	}
	a.listingChangedFor(s.UserID)
	return &SessionPinOutput{}, nil
}

// pinTarget is the signed-in person and the session they may read.
func (a *SessionAPI) pinTarget(ctx context.Context, in *SessionInput) (*Session, sqlc.Session, error) {
	s, ok := SessionFromContext(ctx)
	if !ok {
		return nil, sqlc.Session{}, huma.Error403Forbidden("a pin belongs to a signed-in person")
	}
	row, err := a.session(ctx, in.ProjectID, in.SessionID)
	if err != nil {
		return nil, sqlc.Session{}, err
	}
	return s, row, nil
}

// pinnedIDs is which of cs the caller pinned. A project token has no pins.
func (a *SessionAPI) pinnedIDs(ctx context.Context, cs []Conversation) (map[string]bool, error) {
	out := map[string]bool{}
	s, ok := SessionFromContext(ctx)
	if !ok || len(cs) == 0 {
		return out, nil
	}
	ids := make([]pgtype.UUID, 0, len(cs))
	for _, c := range cs {
		id, err := parseUUID(c.ID)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	found, err := a.q.ListPinnedSessionIDs(ctx, sqlc.ListPinnedSessionIDsParams{UserID: s.UserID, Ids: ids})
	if err != nil {
		return nil, err
	}
	for _, id := range found {
		out[uuidString(id)] = true
	}
	return out, nil
}

// activityPins is which of the page's sessions, and which of its workflow runs
// (runs are the runs the rows name), the caller pinned (IMM-3300): one query
// each for the page, as the Activity listing fills them. Empty for a token, a
// pin being a person's.
func (a *SessionAPI) activityPins(ctx context.Context, sessions, runs []pgtype.UUID) (map[string]bool, map[string]bool, error) {
	pinnedSessions, pinnedRuns := map[string]bool{}, map[string]bool{}
	s, ok := SessionFromContext(ctx)
	if !ok {
		return pinnedSessions, pinnedRuns, nil
	}
	if len(sessions) > 0 {
		found, err := a.q.ListPinnedSessionIDs(ctx, sqlc.ListPinnedSessionIDsParams{UserID: s.UserID, Ids: sessions})
		if err != nil {
			return nil, nil, err
		}
		for _, id := range found {
			pinnedSessions[uuidString(id)] = true
		}
	}
	if len(runs) > 0 {
		found, err := a.q.ListPinnedWorkflowRunIDs(ctx, sqlc.ListPinnedWorkflowRunIDsParams{UserID: s.UserID, Ids: runs})
		if err != nil {
			return nil, nil, err
		}
		for _, id := range found {
			pinnedRuns[uuidString(id)] = true
		}
	}
	return pinnedSessions, pinnedRuns, nil
}
