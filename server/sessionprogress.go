package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// A session's progress gauge (IMM-3204): one indicator an agent sets through
// the built-in huddle_progress server's progress_set tool and clears with
// progress_clear, for the objective it is working through (an epic, a goal).
// It is stored on the session (table session_progress), so it survives a
// reload and the agent's context being summarised, and every change stores a
// progress_changed notice that wakes the session's streams: the UI reads the
// gauge from GET .../progress and updates its card in place.
//
// Every guard runs here, from the call's arguments: the title is 1 to 100
// characters with no control character; done of total needs 0 <= done <=
// total and total >= 1; percent is a whole number from 0 to 100; the two
// shapes are never mixed. The server is on for every project (it holds no
// credential and reaches nothing outside the session's own row).

// HuddleProgressServer is the built-in server's name: its tools are
// mcp__huddle_progress__<tool>. validateMCPName refuses it, so no project
// server can take it.
const HuddleProgressServer = "huddle_progress"

// The tools.
const (
	HuddleProgressToolSet   = "progress_set"
	HuddleProgressToolClear = "progress_clear"
)

// NoticeProgressChanged is the notice stored in a session's stream when its
// gauge is set, updated or cleared. The UI shows no row for it: it re-reads
// the gauge.
const NoticeProgressChanged = "progress_changed"

const (
	// maxProgressTitle is the longest title, in characters.
	maxProgressTitle = 100
	// maxProgressArgs bounds the raw arguments of a call.
	maxProgressArgs = 4 << 10
	// maxProgressTotal keeps done and total inside a 32-bit column.
	maxProgressTotal = 1_000_000
)

// ConversationProgressPath reads a session's progress gauge.
const ConversationProgressPath = ConversationPath + "/progress"

// SessionProgress is a session's gauge as it is stored.
type SessionProgress struct {
	Title     string    `json:"title" doc:"What the gauge is for, as the agent named it."`
	Done      *int      `json:"done" doc:"Items done, for a discrete gauge; null for a percentage."`
	Total     *int      `json:"total" doc:"Items in all, for a discrete gauge; null for a percentage."`
	Percent   int       `json:"percent" minimum:"0" maximum:"100" doc:"The gauge's fill, a whole percentage. For a discrete gauge it is done of total, rounded down."`
	Label     string    `json:"label" doc:"The value in words: \"9 of 17\" or \"53%\"."`
	UpdatedAt time.Time `json:"updated_at" doc:"When the agent last reported."`
}

func progressFromRow(r sqlc.SessionProgress) *SessionProgress {
	p := &SessionProgress{Title: r.Title, UpdatedAt: r.UpdatedAt.Time}
	if r.Done.Valid && r.Total.Valid {
		d, t := int(r.Done.Int32), int(r.Total.Int32)
		p.Done, p.Total = &d, &t
		p.Percent = int(int64(d) * 100 / int64(t))
		p.Label = fmt.Sprintf("%d of %d", d, t)
		return p
	}
	p.Percent = int(r.Percent.Int32)
	p.Label = fmt.Sprintf("%d%%", p.Percent)
	return p
}

// SessionProgressOutput is the response of GET .../progress.
type SessionProgressOutput struct {
	Body struct {
		Progress *SessionProgress `json:"progress" doc:"The gauge, or null when none is set."`
	}
}

// GetProgress is GET .../conversations/{conversationID}/progress.
func (a *SessionAPI) GetProgress(ctx context.Context, in *SessionGoalInput) (*SessionProgressOutput, error) {
	row, err := a.participantSession(ctx, in.ProjectID, in.SessionID)
	if err != nil {
		return nil, err
	}
	out := &SessionProgressOutput{}
	p, err := a.q.GetSessionProgress(ctx, row.ID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return nil, a.internal(ctx, "read session progress", err)
	default:
		out.Body.Progress = progressFromRow(p)
	}
	return out, nil
}

// huddleProgressStore is the queries the built-in server uses; *sqlc.Queries
// is one.
type huddleProgressStore interface {
	SetSessionProgress(ctx context.Context, arg sqlc.SetSessionProgressParams) (sqlc.SessionProgress, error)
	ClearSessionProgress(ctx context.Context, sessionID pgtype.UUID) (int64, error)
}

// HuddleProgress is the built-in server.
type HuddleProgress struct {
	store huddleProgressStore
	log   *zap.Logger
}

// NewHuddleProgress returns the built-in server.
func NewHuddleProgress(store huddleProgressStore, log *zap.Logger) *HuddleProgress {
	if log == nil {
		log = zap.NewNop()
	}
	return &HuddleProgress{store: store, log: log}
}

// SetHuddleProgress makes the API serve the built-in huddle_progress server.
// A nil h is a no-op; a second call is an error, because the name is taken.
func (a *SessionAPI) SetHuddleProgress(h *HuddleProgress) error {
	if h == nil {
		return nil
	}
	return a.builtinRegistry().register(HuddleProgressServer, h)
}

// Enabled: the server is on for every project.
func (h *HuddleProgress) Enabled(context.Context, pgtype.UUID) (bool, error) { return true, nil }

const huddleProgressTools = `[
{"name":"progress_set","description":"Show a progress gauge for the objective you are working through (an epic, a goal), pinned in the session and updated in place; it replaces the one shown before. Give a title, and either done and total (a whole number of items done of items in all), or percent (0 to 100). Call it again as you progress; it is not a chat message.","inputSchema":{"type":"object","properties":{"title":{"type":"string","maxLength":100,"description":"What the gauge is for, e.g. \"IMM-3188 The new workflow editor\"."},"done":{"type":"integer","minimum":0,"description":"Items done; needs total."},"total":{"type":"integer","minimum":1,"description":"Items in all; at least done."},"percent":{"type":"integer","minimum":0,"maximum":100,"description":"Whole percent; use this or done and total, not both."}},"required":["title"],"additionalProperties":false}},
{"name":"progress_clear","description":"Remove the progress gauge, for when the objective is finished or abandoned.","inputSchema":{"type":"object","properties":{},"additionalProperties":false}}
]`

// List is the tools/list answer.
func (h *HuddleProgress) List(context.Context, pgtype.UUID) (string, error) {
	return huddleProgressTools, nil
}

func progressRefusal(text string) BuiltinMCPResult {
	return BuiltinMCPResult{Text: text, IsError: true}
}

// progressArgs are progress_set's arguments; a pointer says the field was given.
type progressArgs struct {
	Title   *string  `json:"title"`
	Done    *float64 `json:"done"`
	Total   *float64 `json:"total"`
	Percent *float64 `json:"percent"`
}

// wholeNumber reads a JSON number that must be a whole number in [lo, hi].
func wholeNumber(name string, v float64, lo, hi int) (int, error) {
	if v != float64(int64(v)) {
		return 0, fmt.Errorf("%s must be a whole number", name)
	}
	if v < float64(lo) || v > float64(hi) {
		return 0, fmt.Errorf("%s must be from %d to %d", name, lo, hi)
	}
	return int(v), nil
}

// checkedProgress validates progress_set's arguments, or says why not.
func checkedProgress(raw string) (sqlc.SetSessionProgressParams, error) {
	var p sqlc.SetSessionProgressParams
	if len(raw) > maxProgressArgs {
		return p, errors.New("the call's arguments are over 4 KiB: use a shorter title")
	}
	var a progressArgs
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&a); err != nil {
		return p, errors.New("the arguments are not valid: give title, and either done and total or percent")
	}
	if a.Title == nil {
		return p, errors.New("title is required")
	}
	title := strings.TrimSpace(*a.Title)
	switch {
	case title == "":
		return p, errors.New("title must not be empty")
	case utf8.RuneCountInString(title) > maxProgressTitle:
		return p, errors.New("title must be at most 100 characters")
	case strings.IndexFunc(title, unicode.IsControl) >= 0:
		return p, errors.New("title must not contain a newline or other control character")
	}
	p.Title = title
	discrete := a.Done != nil || a.Total != nil
	switch {
	case discrete && a.Percent != nil:
		return p, errors.New("give done and total, or percent, not both")
	case discrete:
		if a.Done == nil || a.Total == nil {
			return p, errors.New("done and total are given together")
		}
		total, err := wholeNumber("total", *a.Total, 1, maxProgressTotal)
		if err != nil {
			return p, err
		}
		done, err := wholeNumber("done", *a.Done, 0, total)
		if err != nil {
			return p, errors.New("done must be a whole number from 0 to total")
		}
		p.Done = pgtype.Int4{Int32: int32(done), Valid: true}
		p.Total = pgtype.Int4{Int32: int32(total), Valid: true}
	case a.Percent != nil:
		pc, err := wholeNumber("percent", *a.Percent, 0, 100)
		if err != nil {
			return p, err
		}
		p.Percent = pgtype.Int4{Int32: int32(pc), Valid: true}
	default:
		return p, errors.New("give done and total, or percent")
	}
	return p, nil
}

// Call runs one tool.
func (h *HuddleProgress) Call(ctx context.Context, c BuiltinMCPCall) BuiltinMCPResult {
	switch c.Tool {
	case HuddleProgressToolSet:
		p, err := checkedProgress(c.Args)
		if err != nil {
			return progressRefusal(err.Error())
		}
		p.SessionID = c.Session
		row, err := h.store.SetSessionProgress(ctx, p)
		if err != nil {
			h.log.Warn("huddle progress: store the gauge failed", zap.String("session_id", uuidString(c.Session)), zap.Error(err))
			return progressRefusal("the progress could not be saved; try again")
		}
		g := progressFromRow(row)
		return BuiltinMCPResult{
			Text:       fmt.Sprintf("Progress shown: %s, %s.", g.Title, g.Label),
			Notice:     "Progress: " + g.Title + ", " + g.Label,
			NoticeCode: NoticeProgressChanged,
		}
	case HuddleProgressToolClear:
		n, err := h.store.ClearSessionProgress(ctx, c.Session)
		if err != nil {
			h.log.Warn("huddle progress: clear the gauge failed", zap.String("session_id", uuidString(c.Session)), zap.Error(err))
			return progressRefusal("the progress could not be cleared; try again")
		}
		if n == 0 {
			return BuiltinMCPResult{Text: "No progress was shown."}
		}
		return BuiltinMCPResult{Text: "Progress cleared.", Notice: "Progress cleared", NoticeCode: NoticeProgressChanged}
	}
	return progressRefusal("the server has no tool " + quoteName(c.Tool))
}
