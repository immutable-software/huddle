package server

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/db"
)

// Run pushes across replicas (IMM-3453, plan row P4 of
// docs/design/multiple-replicas.md, finding A9).
//
// A change to permission rules, a project's egress rules, MCP servers or a
// session's permission mode is pushed to the runs of the process that took the
// write, as before. It also sends a NOTIFY on RunPushChannel, and every
// replica pushes to the runs it hosts. The payload is a kind and ids only,
// never rule content: the receiving side re-reads the current state from the
// database (each push already does), so a revoked rule cannot be kept alive by
// a stale or forged payload. A notification is lossy, so after a reconnect (and
// every minute, the Listener's safety net) every local run is pushed again.
//
// The writer receives its own notification too; the push is idempotent (the
// egress push skips a run that already has the rules), so it is harmless.

// RunPushChannel is the NOTIFY channel of run pushes.
const RunPushChannel = "run_push"

// Scopes of a payload.
const (
	runPushScopeProject = "project"
	runPushScopeOrg     = "org"
	runPushScopeSession = "session"
	runPushScopeAll     = "all"
)

const runPushRevoke = "revoke"

// runPushBound bounds one fanned-in push batch.
const runPushBound = 2 * time.Minute

type runPushFanout struct {
	l *db.Listener
}

// WithRunPushFanout makes changes reach the runs of every replica, over the
// process's shared listener.
func (a *SessionAPI) WithRunPushFanout(l *db.Listener) *SessionAPI {
	if l == nil {
		return a
	}
	a.runPush = &runPushFanout{l: l}
	l.Subscribe(RunPushChannel, func(ctx context.Context, payloads []string) error {
		go a.handleRunPush(context.WithoutCancel(ctx), payloads)
		return nil
	})
	l.OnResync(func(ctx context.Context) error {
		go a.pushAllLocalRuns(context.WithoutCancel(ctx))
		return nil
	})
	return a
}

// notifyRunPush tells the other replicas of a change. id is empty for scope
// all. A failed notify is logged: the 60 second resync is the backstop.
func (a *SessionAPI) notifyRunPush(ctx context.Context, kind, scope string, id pgtype.UUID, revoke bool) {
	if a.runPush == nil {
		return
	}
	payload := kind + ":" + scope
	if scope != runPushScopeAll {
		if !id.Valid {
			return
		}
		payload += ":" + uuidString(id)
	}
	if revoke {
		payload += ":" + runPushRevoke
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := a.runPush.l.Notify(ctx, RunPushChannel, payload); err != nil {
		a.log.Warn("run push: notify failed; other replicas catch up at their next resync", zap.String("payload", payload), zap.Error(err))
	}
}

func (a *SessionAPI) handleRunPush(ctx context.Context, payloads []string) {
	if a.runner == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, runPushBound)
	defer cancel()
	for _, p := range payloads {
		parts := strings.Split(p, ":")
		if len(parts) < 2 {
			continue
		}
		kind, scope := parts[0], parts[1]
		var id pgtype.UUID
		rest := parts[2:]
		if scope != runPushScopeAll {
			if len(rest) == 0 || id.Scan(rest[0]) != nil {
				continue
			}
			rest = rest[1:]
		}
		// A revoke flag is kept; a malformed payload is read as a revoke, the
		// side that fails closed.
		revoke := len(rest) > 0 && rest[0] == runPushRevoke
		switch kind {
		case "rules":
			switch scope {
			case runPushScopeProject:
				a.runner.pushProjectRules(ctx, id, revoke)
			case runPushScopeOrg:
				a.runner.pushOrganizationRules(ctx, id, revoke)
			case runPushScopeAll:
				a.runner.pushRulesTo(ctx, a.runner.activeRuns(), revoke)
			}
		case "egress":
			if scope == runPushScopeProject {
				a.egressChangedLocal(ctx, id)
			}
		case "mcp":
			switch scope {
			case runPushScopeProject, runPushScopeAll:
				a.mcpChangedLocal(ctx, id)
			}
		case "mode":
			if scope == runPushScopeSession {
				if r := a.runner.activeSession(uuidString(id)); r != nil {
					r.kickAuto()
				}
			}
		}
	}
}

// pushAllLocalRuns re-pushes the current rules, egress, MCP servers and
// permission mode to every run this process hosts. Rules go as a revoke: it
// is not known what was missed, so a run that cannot be told is stopped.
func (a *SessionAPI) pushAllLocalRuns(ctx context.Context) {
	if a.runner == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, runPushBound)
	defer cancel()
	runs := a.runner.activeRuns()
	if len(runs) == 0 {
		return
	}
	a.runner.pushRulesTo(ctx, runs, true)
	projects := map[string]bool{}
	for _, r := range runs {
		projects[r.projectID] = true
	}
	for p := range projects {
		var id pgtype.UUID
		if id.Scan(p) == nil {
			a.egressChangedLocal(ctx, id)
		}
	}
	a.mcpChangedLocal(ctx, pgtype.UUID{})
	for _, r := range runs {
		r.kickAuto()
	}
}
