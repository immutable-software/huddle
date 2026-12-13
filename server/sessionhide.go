package server

import (
	"context"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// Hide and Archive on sessions (IMM-3326, part of IMM-3129). They replace
// Delete in the UI; Delete stays in the API.
//
// Hide is the caller's own, as a pin is (sessionpin.go): the session leaves
// their lists and nobody else's, and unhide brings it back. It is not the
// dismissal of IMM-2618, which is one flag for everyone, only for a failed or
// interrupted session, and ends when the status changes. Storage is
// session_hidden (migration 000135), keyed by the caller's subject. It needs
// the permission that reads the session; one the caller cannot see is 404.
// Idempotent. A project token answers 403: a hide is a person's.
//
// Archive is everyone's: the session leaves every list for everybody until it
// is unarchived (session_archives, migration 000135, one row per session with
// who and when). It takes AgentConversations: Delete in the project, a
// Project Manager's and so every role above one (docs/roles.md): the right
// that already means "decide for everyone in the project what happens to a
// session", and the one the rename and collaborative-session rules call the
// project manager. The route checks it, so a Contributor never reaches the
// handler. A session archived is still read by id, and archiving does not
// stop it: a running session keeps running (stopping is Stop's). A token is
// refused: an archive is a person's decision.

// ConversationHidePath hides (PUT) or unhides (DELETE) a session for the caller.
const ConversationHidePath = ConversationPath + "/hide"

// ConversationArchivePath archives (PUT) or unarchives (DELETE) a session for everyone.
const ConversationArchivePath = ConversationPath + "/archive"

// SessionHideOutput is the response of PUT and DELETE .../hide.
type SessionHideOutput struct {
	Body struct {
		Hidden bool `json:"hidden" doc:"Whether the caller has the session hidden after the call: true for PUT, false for DELETE."`
	}
}

// SessionArchiveOutput is the response of PUT and DELETE .../archive.
type SessionArchiveOutput struct {
	Body struct {
		Archived bool `json:"archived" doc:"Whether the session is archived after the call: true for PUT, false for DELETE."`
	}
}

// HideSession is PUT .../conversations/{conversationID}/hide.
func (a *SessionAPI) HideSession(ctx context.Context, in *SessionInput) (*SessionHideOutput, error) {
	s, row, err := a.pinTarget(ctx, in)
	if err != nil {
		return nil, err
	}
	if err := a.q.HideSession(ctx, sqlc.HideSessionParams{UserID: s.UserID, SessionID: row.ID}); err != nil {
		return nil, a.internal(ctx, "hide session", err)
	}
	a.listingChangedFor(s.UserID)
	out := &SessionHideOutput{}
	out.Body.Hidden = true
	return out, nil
}

// UnhideSession is DELETE .../conversations/{conversationID}/hide.
func (a *SessionAPI) UnhideSession(ctx context.Context, in *SessionInput) (*SessionHideOutput, error) {
	s, row, err := a.pinTarget(ctx, in)
	if err != nil {
		return nil, err
	}
	if err := a.q.UnhideSession(ctx, sqlc.UnhideSessionParams{UserID: s.UserID, SessionID: row.ID}); err != nil {
		return nil, a.internal(ctx, "unhide session", err)
	}
	a.listingChangedFor(s.UserID)
	return &SessionHideOutput{}, nil
}

// ArchiveSession is PUT .../conversations/{conversationID}/archive.
func (a *SessionAPI) ArchiveSession(ctx context.Context, in *SessionInput) (*SessionArchiveOutput, error) {
	s, row, err := a.archiveTarget(ctx, in)
	if err != nil {
		return nil, err
	}
	if err := a.q.ArchiveSession(ctx, sqlc.ArchiveSessionParams{SessionID: row.ID, ArchivedBy: s.UserID}); err != nil {
		return nil, a.internal(ctx, "archive session", err)
	}
	a.listingChanged(row.ProjectID)
	a.wakeStream(in.SessionID)
	out := &SessionArchiveOutput{}
	out.Body.Archived = true
	return out, nil
}

// UnarchiveSession is DELETE .../conversations/{conversationID}/archive.
func (a *SessionAPI) UnarchiveSession(ctx context.Context, in *SessionInput) (*SessionArchiveOutput, error) {
	_, row, err := a.archiveTarget(ctx, in)
	if err != nil {
		return nil, err
	}
	if err := a.q.UnarchiveSession(ctx, row.ID); err != nil {
		return nil, a.internal(ctx, "unarchive session", err)
	}
	a.listingChanged(row.ProjectID)
	a.wakeStream(in.SessionID)
	return &SessionArchiveOutput{}, nil
}

// archiveTarget is the signed-in person and the session they may read. The
// route has already checked AgentConversations: Delete in the project.
func (a *SessionAPI) archiveTarget(ctx context.Context, in *SessionInput) (*Session, sqlc.Session, error) {
	if err := refuseToken(ctx, "archive sessions"); err != nil {
		return nil, sqlc.Session{}, err
	}
	s, ok := SessionFromContext(ctx)
	if !ok {
		return nil, sqlc.Session{}, huma.Error403Forbidden("an archive belongs to a signed-in person")
	}
	row, err := a.session(ctx, in.ProjectID, in.SessionID)
	if err != nil {
		return nil, sqlc.Session{}, err
	}
	return s, row, nil
}

// idsOf is the ids of cs.
func idsOf(cs []Conversation) ([]pgtype.UUID, error) {
	ids := make([]pgtype.UUID, 0, len(cs))
	for _, c := range cs {
		id, err := parseUUID(c.ID)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// hideArchiveFlags is which of cs the caller hid and which are archived, for
// one page of a list or a read: one query each.
func (a *SessionAPI) hideArchiveFlags(ctx context.Context, cs []Conversation) (hidden, archived map[string]bool, err error) {
	ids, err := idsOf(cs)
	if err != nil {
		return nil, nil, a.internal(ctx, "read session ids", err)
	}
	if hidden, err = a.hiddenIDs(ctx, ids); err != nil {
		return nil, nil, a.internal(ctx, "read hides", err)
	}
	if archived, err = a.archivedIDs(ctx, ids); err != nil {
		return nil, nil, a.internal(ctx, "read archives", err)
	}
	return hidden, archived, nil
}

// hiddenIDs is which of ids the caller hid. A project token has no hides.
func (a *SessionAPI) hiddenIDs(ctx context.Context, ids []pgtype.UUID) (map[string]bool, error) {
	out := map[string]bool{}
	s, ok := SessionFromContext(ctx)
	if !ok || len(ids) == 0 {
		return out, nil
	}
	found, err := a.q.ListHiddenSessionIDs(ctx, sqlc.ListHiddenSessionIDsParams{UserID: s.UserID, Ids: ids})
	if err != nil {
		return nil, err
	}
	for _, id := range found {
		out[uuidString(id)] = true
	}
	return out, nil
}

// archivedIDs is which of ids are archived.
func (a *SessionAPI) archivedIDs(ctx context.Context, ids []pgtype.UUID) (map[string]bool, error) {
	out := map[string]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	found, err := a.q.ListArchivedSessionIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, id := range found {
		out[uuidString(id)] = true
	}
	return out, nil
}
