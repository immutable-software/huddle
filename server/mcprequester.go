package server

import (
	"context"
	"errors"
	"strings"

	"go.uber.org/zap"

	harnessv1 "github.com/andrewmyhre/huddle/harness/gen/harnessv1"
)

// The per-call check of personal MCP servers (IMM-2782, IMM-3639).
//
// A personal server is its owner's own account. Only its owner may use its
// tools, decided by who started the turn: a call to a personal server (`my_*`)
// goes through only on a turn the connection's owner started, and then it is
// like any other tool (the session's permission mode and rules apply, with no
// owner-only prompt). On any other turn the proxy refuses the call with a
// short error result ("only <owner> can use my_gmail"); it never raises a
// prompt. Who else is in the session does not matter, and nothing is attached
// or detached when someone joins or leaves.
//
// Who the requester is (when in doubt, nobody):
//
//   - A turn a person's message started: that person. The steps the agent
//     takes within that turn have the same requester. A message folded into a
//     turn already running joins it when the agent takes it in, so from then
//     on the turn has both authors.
//   - A turn that combines messages from several people: refused, unless every
//     author is the owner (which is one person).
//   - A message from a project token: the token's creator, when that is a
//     person. Otherwise nobody.
//   - A turn a sub-agent's result started (IMM-3096): nobody, even when the
//     turn that dispatched it was the owner's. The result is the child's text,
//     not the owner's message.
//   - A turn the harness started by itself, which no message asked for:
//     nobody.
//   - A dispatched sub-agent (a child session) and a workflow step: nobody,
//     fixed at launch (mcpRequester.fixed) and on a relaunch. Their turns are a
//     brief, not their owner's message.
//   - A goal kick (sessiongoalkick.go) is a message by the person who set or
//     approved the goal, and is that person's turn.
//
// An unattended session has no MCP server at all, so it never has a requester
// to check. The check is made where the proxy resolves a call (mcpCheck), so
// it holds for a harness that never learns the list changed.

// mcpRequester is who a turn's personal-server calls act for.
type mcpRequester struct {
	// who is the one person every author of the turn resolves to; empty when
	// refuse says why there is none.
	who string
	// refuse says, in words the agent can relay, why no one person asked.
	refuse string
	// fixed is set on a child's or a workflow step's requester: nobody,
	// which the session's own messages do not change.
	fixed bool
}

const (
	requesterNobody  = "nobody who can own a personal server asked for this turn"
	requesterSeveral = "several people asked for this turn"
	requesterUnknown = "who asked for this turn could not be read"
	requesterBrief   = "a sub-agent or workflow step's brief started this turn"
)

// mcpTokenOwners reads the person who created a project token. It is an
// optional part of the MCP store: one without it resolves a token's message
// to nobody, the safe side.
type mcpTokenOwners interface {
	// ProjectTokenCreator is the created_by of the token named name in the
	// project, and false when there is none.
	ProjectTokenCreator(ctx context.Context, projectID, name string) (string, bool, error)
}

// turnAuthorsLocked is the authors of the messages the current turn has taken
// in: sent to the harness, not finished, and (from a harness that says so)
// consumed by the agent. A message the agent has not read yet is not part of
// the turn, so it asks nothing of it. A turn no message started (one the
// harness began itself) has no author and so no requester. r.mu must be held.
func (r *sessionRun) turnAuthorsLocked() []string {
	var authors []string
	for i := range r.prompts {
		p := &r.prompts[i]
		if p.done || !p.sent {
			continue
		}
		if r.consumedCapable && p.consumedAt.IsZero() {
			continue
		}
		authors = append(authors, p.author)
	}
	return authors
}

// mcpTurn is who asked for the turn at the moment an MCP request arrived: the
// run's fixed requester (a child's), or the authors then. The request is served
// on its own goroutine, possibly after the next message was taken in, and it
// must be judged by the turn that made it (IMM-2782).
type mcpTurn struct {
	fixed   mcpRequester
	authors []string
}

type mcpTurnKey struct{}

func withMCPTurn(ctx context.Context, t mcpTurn) context.Context {
	return context.WithValue(ctx, mcpTurnKey{}, t)
}

// captureTurn reads the turn now, under mu and without a database read.
func (r *sessionRun) captureTurn() mcpTurn {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.mcpRequester.fixed {
		return mcpTurn{fixed: r.mcpRequester}
	}
	return mcpTurn{authors: r.turnAuthorsLocked()}
}

// requesterNow is who asked for the turn: the one captured when the request
// arrived when ctx carries it, else the turn the run is in now.
func (r *sessionRun) requesterNow(ctx context.Context) mcpRequester {
	t, ok := ctx.Value(mcpTurnKey{}).(mcpTurn)
	if !ok {
		t = r.captureTurn()
	}
	if t.fixed.fixed {
		return t.fixed
	}
	return r.resolveRequester(ctx, t.authors)
}

// resolveRequester turns the authors of a turn into the one person who asked
// for it, or the reason there is none.
func (r *sessionRun) resolveRequester(ctx context.Context, authors []string) mcpRequester {
	if len(authors) == 0 {
		return mcpRequester{refuse: requesterNobody}
	}
	who := ""
	for _, a := range authors {
		if strings.HasPrefix(a, subagentSubjectPrefix) {
			// A sub-agent's result started the turn (IMM-3096): no person asked.
			return mcpRequester{refuse: requesterNobody}
		}
		person := a
		if strings.HasPrefix(a, "token:") {
			var ok bool
			var err error
			person, ok, err = r.tokenCreator(ctx, strings.TrimPrefix(a, "token:"))
			if err != nil {
				r.log.Warn("session: read a project token's creator for an MCP call failed", zap.Error(err))
				return mcpRequester{refuse: requesterUnknown}
			}
			if !ok {
				return mcpRequester{refuse: requesterNobody}
			}
		}
		if person == "" || strings.HasPrefix(person, "token:") {
			return mcpRequester{refuse: requesterNobody}
		}
		if who != "" && who != person {
			return mcpRequester{refuse: requesterSeveral}
		}
		who = person
	}
	return mcpRequester{who: who}
}

func (r *sessionRun) tokenCreator(ctx context.Context, name string) (string, bool, error) {
	p := r.c.mcp
	if p == nil {
		return "", false, nil
	}
	t, ok := p.servers.(mcpTokenOwners)
	if !ok {
		return "", false, nil
	}
	return t.ProjectTokenCreator(ctx, r.projectID, name)
}

// briefRequester is the requester of a dispatched sub-agent or a workflow
// step, at its launch and on a relaunch: nobody, whoever started its parent's
// turn or the workflow (IMM-3639).
func briefRequester() mcpRequester {
	return mcpRequester{refuse: requesterBrief, fixed: true}
}

// personalCallRefusal is the words for the agent when the turn's requester
// does not own the personal server name, or "" when the call may go on.
func (r *sessionRun) personalCallRefusal(ctx context.Context, name string) string {
	owner := r.mcpOwnerNow()
	q := r.requesterNow(ctx)
	if owner != "" && q.who == owner {
		return ""
	}
	owned := "its owner"
	if r.c.names != nil && owner != "" {
		if us, err := r.c.names(ctx, []string{owner}); err == nil && len(us) == 1 {
			if n := senderLabel(us[0]); n != "" {
				owned = r.scrub.text(n)
			}
		}
	}
	return "only " + owned + " can use " + name
}

// personalNotConfigured is the refusal mcpCheck returns for a personal call
// the requester does not own.
func (r *sessionRun) personalNotConfigured(ctx context.Context, name string) (harnessv1.McpErrorKind, string, bool) {
	if msg := r.personalCallRefusal(ctx, name); msg != "" {
		return harnessv1.McpErrorKind_MCP_ERROR_KIND_NOT_CONFIGURED, msg, true
	}
	return 0, "", false
}

// isPersonalMCPTool reports whether tool is mcp__my_<name>__<tool>: the
// server name, cut at the first "__" after "mcp__" (a server's name never
// holds "__"), starts my_. So a server named "my" is not personal, while its
// tool "mcp__my__read" is not mistaken for one.
func isPersonalMCPTool(tool string) bool {
	rest, ok := strings.CutPrefix(tool, mcpToolPrefix)
	if !ok {
		return false
	}
	server, _, _ := strings.Cut(rest, "__")
	return strings.HasPrefix(server, mcpPersonalPrefix)
}

// personalPromptDecision is the denial of a held prompt for a personal tool,
// with the refusal for the agent.
func personalPromptDecision(id, msg string) *harnessv1.PermissionDecision {
	return &harnessv1.PermissionDecision{
		RequestId:  id,
		Allow:      false,
		Message:    msg,
		AnsweredBy: harnessv1.PermissionAnswerer_PERMISSION_ANSWERER_RULE,
		Answerer:   "huddle:personal-mcp",
	}
}

// refusePersonalPending denies the held prompts for a personal tool whose
// server the current turn's requester does not own, and returns the rest of
// held. The harness asks before the call reaches the proxy, so without this a
// call on someone else's turn would wait for a person, only to be refused at
// the proxy (IMM-3639). It is judged by the turn now: the agent holding the
// prompt is still in that turn. A tool of a my_ server that is not one of the
// session's personal servers (a shared one from before the reservation) is
// left to the normal rules, as the proxy leaves it.
func (r *sessionRun) refusePersonalPending(ctx context.Context, held []heldCall) []heldCall {
	out := held[:0:0]
	for _, c := range held {
		if c.kind != heldPermission || !isPersonalMCPTool(c.toolName) {
			out = append(out, c)
			continue
		}
		server, _, _ := strings.Cut(strings.TrimPrefix(c.toolName, mcpToolPrefix), "__")
		if !r.personalServer(ctx, server) {
			out = append(out, c)
			continue
		}
		msg := r.personalCallRefusal(ctx, server)
		if msg == "" {
			out = append(out, c)
			continue
		}
		switch err := r.decidePermission(ctx, personalPromptDecision(c.id, msg)); {
		case err == nil:
			r.log.Info("permission prompt for a personal tool refused: not the owner's turn",
				zap.String("session_id", r.idStr), zap.String("permission_request_id", c.id))
		case errors.Is(err, errPermissionNotPending), errors.Is(err, errPermissionsUnsupported), errors.Is(err, errPermissionNoHarness):
		default:
			r.log.Warn("personal tool refusal not delivered", zap.String("session_id", r.idStr),
				zap.String("permission_request_id", c.id), zap.Error(err))
		}
	}
	return out
}

// personalServer reports whether name is one of the session's personal
// servers, as the proxy resolves it. A lookup that fails counts as personal,
// so the prompt is refused (fail closed).
func (r *sessionRun) personalServer(ctx context.Context, name string) bool {
	p := r.c.mcp
	if p == nil || p.servers == nil {
		return true
	}
	cfg, ok, err := p.servers.MCPServer(withMCPOwner(ctx, r.mcpOwnerNow()), r.projectID, name)
	if err != nil {
		return true
	}
	return !ok || cfg.Tier == MCPTierPersonal
}
