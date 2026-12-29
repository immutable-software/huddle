package server

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// Session transcripts (IMM-3675). A session's Claude transcript is a .jsonl
// file under $CLAUDE_CONFIG_DIR/projects/ on the project's sessions volume,
// named by the session id. The API cannot reach that volume (the files broker
// serves the files claim and NFS extras only), but every launch in a project
// runs a harness that mounts it. So a launch carries the ids whose transcripts
// the harness removes, in HUDDLE_TRANSCRIPT_PURGE, and the harness deletes
// their files before it runs the session (harnesses/claude/src/transcripts.ts).
//
// The ids are of two kinds:
//   - the sessions deleted since a launch last carried them, from
//     session_transcript_purges (migration 000160, written by a trigger on
//     sessions, so every delete is covered). A row is kept for transcriptPurgeGrace
//     so a launch that fails after it was sent is followed by one that carries it
//     again; the grace is then forgotten by the launch that finds it older.
//   - the sessions of the project idle, stopped, failed or interrupted for longer
//     than HUDDLE_SESSION_TRANSCRIPT_RETENTION (not written since). These are not
//     recorded anywhere: they are asked for again by each launch while they stay
//     idle, and a session resumed since has a newer updated_at, so it is left out.
//
// A session whose transcript is removed resumes with its stored events but none of
// its earlier agent memory: the harness starts a new SDK session under the same
// id (session.ts). The launching session's own id is never in the list.

// TranscriptPurgeEnv is the launch variable carrying the comma separated session
// ids whose transcripts the harness removes. The HUDDLE_ prefix is reserved, so a
// project secret cannot set it. Names only: ids, never a secret.
const TranscriptPurgeEnv = "HUDDLE_TRANSCRIPT_PURGE"

const (
	// transcriptPurgeLimit bounds the ids one launch carries, so the env stays small.
	transcriptPurgeLimit = 200
	// transcriptPurgeGrace is how long a deleted session's purge is carried by
	// the launches of its project before it is forgotten.
	transcriptPurgeGrace = 30 * 24 * time.Hour
)

// WithTranscriptRetention sets how long a session may go unwritten before the
// launches in its project ask for its transcript to be removed (IMM-3675,
// config's SessionTranscriptRetention). 0 keeps idle transcripts; the transcripts
// of deleted sessions are removed either way. Call it before Start.
func (a *SessionAPI) WithTranscriptRetention(d time.Duration) *SessionAPI {
	a.runner.transcriptRetention = max(d, 0)
	return a
}

// transcriptPurgeValue is the HUDDLE_TRANSCRIPT_PURGE value for a launch of row,
// or "" for none. It reads the store and forgets the expired purges of the
// project; a store error is logged and the launch goes on without the list.
func (c *sessionRunner) transcriptPurgeValue(base context.Context, row sqlc.Session) string {
	if c.store == nil || !row.ProjectID.Valid {
		return ""
	}
	ctx, cancel := context.WithTimeout(base, labWriteTimeout)
	defer cancel()
	now := time.Now()
	ids := make([]string, 0, transcriptPurgeLimit)
	purges, err := c.store.ListSessionTranscriptPurges(ctx, sqlc.ListSessionTranscriptPurgesParams{
		ProjectID: row.ProjectID, RowLimit: transcriptPurgeLimit,
	})
	if err != nil {
		c.log.Warn("sessions: list deleted sessions' transcripts to purge failed", zap.Error(err))
	}
	for _, p := range purges {
		if p.SessionID.Valid && p.SessionID != row.ID {
			ids = append(ids, uuidString(p.SessionID))
		}
	}
	deleted := len(ids)
	if c.transcriptRetention > 0 && len(ids) < transcriptPurgeLimit {
		idle, err := c.store.ListIdleSessionsToPrune(ctx, sqlc.ListIdleSessionsToPruneParams{
			ProjectID: row.ProjectID, ExcludeID: row.ID,
			UpdatedBefore: pgtype.Timestamptz{Time: now.Add(-c.transcriptRetention), Valid: true},
			RowLimit:      int32(transcriptPurgeLimit - len(ids)),
		})
		if err != nil {
			c.log.Warn("sessions: list idle sessions whose transcripts to prune failed", zap.Error(err))
		}
		for _, r := range idle {
			if r.Valid && r != row.ID {
				ids = append(ids, uuidString(r))
			}
		}
	}
	if _, err := c.store.DeleteExpiredSessionTranscriptPurges(ctx, sqlc.DeleteExpiredSessionTranscriptPurgesParams{
		ProjectID: row.ProjectID, Cutoff: pgtype.Timestamptz{Time: now.Add(-transcriptPurgeGrace), Valid: true},
	}); err != nil {
		c.log.Warn("sessions: forget expired transcript purges failed", zap.Error(err))
	}
	if len(ids) == 0 {
		return ""
	}
	c.log.Info("sessions: launch asks its harness to remove session transcripts",
		zap.String("project", uuidString(row.ProjectID)),
		zap.String("session_id", uuidString(row.ID)),
		zap.Int("deleted_sessions", deleted),
		zap.Int("idle_sessions", len(ids)-deleted),
		zap.Duration("transcript_retention", c.transcriptRetention))
	return strings.Join(ids, ",")
}
