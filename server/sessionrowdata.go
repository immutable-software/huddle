package server

import (
	"context"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"
)

// Session list row data (IMM-3303): the last message a person sent, the issue
// the session is for and the people in it, so the side menu's row can show them
// without a read of each session.

const (
	// maxLastMessageRunes bounds a row's last_message, in code points.
	maxLastMessageRunes = 200
	// maxRowParticipants bounds a row's participant_ids.
	maxRowParticipants = 5
)

// SessionIssue is the issue a session is for, as a session list shows it.
type SessionIssue struct {
	Key string `json:"key" doc:"The issue key in upper case, for example IMM-1234."`
	URL string `json:"url,omitempty" required:"false" doc:"A link to the issue. Absent today: the key is derived from the branch name and no issue tracker is linked, so there is no address to give."`
}

// issueKeyInSegment is a key at the start of a branch segment: letters, a hyphen
// and digits, then the end of the segment or a character that is neither a letter
// nor a digit (fix/imm-1234-slug, feat/IMM-7_x), so imm-1234abc is no key.
var issueKeyInSegment = regexp.MustCompile(`^([A-Za-z]+-[0-9]+)(?:[^A-Za-z0-9].*)?$`)

// linkedIssueFromBranch is the issue named by a branch such as
// fix/imm-1234-slug: the first path segment after the type prefix starts with
// a key, whatever its case. A branch with no type prefix (one segment) or whose
// second segment does not start with a key names none. There is no stored link
// between a session and an issue, so the branch is all there is to go on.
func linkedIssueFromBranch(branch string) *SessionIssue {
	parts := strings.Split(branch, "/")
	if len(parts) < 2 {
		return nil
	}
	m := issueKeyInSegment.FindStringSubmatch(parts[1])
	if m == nil {
		return nil
	}
	return &SessionIssue{Key: strings.ToUpper(m[1])}
}

// lastMessageText is a message as a row shows it: its whitespace runs (and so its
// line breaks) collapsed to one space, cut to maxLastMessageRunes code points
// without splitting one. Empty when nothing is left.
func lastMessageText(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= maxLastMessageRunes {
		return s
	}
	n := 0
	for i := range s {
		if n == maxLastMessageRunes {
			return s[:i]
		}
		n++
	}
	return s
}

// rowParticipants is the ids a row carries: none when its starter is the only
// person in it, which created_by already says (a row of a session nobody joined
// is as it was before this field, and a client shows the starter then).
func rowParticipants(ids []string, createdBy string) []string {
	if len(ids) == 1 && ids[0] == createdBy {
		return nil
	}
	return ids
}

// sessionRowData is what rowDataOf reads for one session.
type sessionRowData struct {
	lastMessage    string
	participantIDs []string
}

// rowDataOf reads the last message and the participants of each of ids in one
// query. The ids are rows the caller was already allowed to read.
func (a *SessionAPI) rowDataOf(ctx context.Context, ids []pgtype.UUID) (map[string]sessionRowData, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := a.q.ListSessionRowData(ctx, ids)
	if err != nil {
		return nil, a.internal(ctx, "list session row data", err)
	}
	out := make(map[string]sessionRowData, len(rows))
	for _, r := range rows {
		p := r.ParticipantIds
		if len(p) > maxRowParticipants {
			p = p[:maxRowParticipants]
		}
		out[uuidString(r.SessionID)] = sessionRowData{lastMessage: lastMessageText(r.LastMessage), participantIDs: p}
	}
	return out, nil
}

// fillRowData sets LastMessage, LinkedIssue and ParticipantIDs on each of cs
// (whose Branch is set already): one read for the page.
func (a *SessionAPI) fillRowData(ctx context.Context, cs []Conversation) error {
	ids := make([]pgtype.UUID, 0, len(cs))
	for i := range cs {
		if id, err := parseUUID(cs[i].ID); err == nil {
			ids = append(ids, id)
		}
	}
	data, err := a.rowDataOf(ctx, ids)
	if err != nil {
		return err
	}
	for i := range cs {
		d := data[cs[i].ID]
		cs[i].LastMessage = d.lastMessage
		cs[i].ParticipantIDs = rowParticipants(d.participantIDs, cs[i].CreatedBy)
		cs[i].LinkedIssue = linkedIssueFromBranch(cs[i].Branch)
	}
	return nil
}
