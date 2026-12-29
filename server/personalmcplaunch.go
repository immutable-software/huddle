package server

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
	"go.uber.org/zap"
)

// Personal MCP servers at launch (IMM-2747, plan item 4g1 of
// docs/personal-organization.md, epic IMM-2724; the one rule is IMM-2782).
//
// A personal server is the owner's own account. A launch lists the starter's
// servers when:
//
//   - the session was started by a person, and the servers are that person's:
//     a session a project token started has no owner and gets none;
//   - the session is attended: an unattended session gets no MCP server;
//   - the allow_personal_mcp switches of the organization and the project both
//     allow them (personalmcpswitches.go), saying nothing when one does not.
//
// Who else is in the session does not decide the list. What decides a call is
// who started the turn (mcprequester.go, IMM-3639): a `my_*` call goes through
// only on a turn the connection's owner started, and is refused at the proxy
// otherwise. A child takes its parent's starter and unattended flag, so it
// never has more servers than its parent; its calls are refused, since its turn
// is a brief, not the owner's message. The launch leaves no notice about the
// servers it attached (IMM-3639 dropped "this session uses <name>'s <server>").

// mcpLaunch is who a launch is for, as withMCPServers needs it.
type mcpLaunch struct {
	// starter is the session's starter (its created_by): the owner of the
	// personal servers it may have.
	starter string
	// unattended: no servers at all.
	unattended bool
}

// WithPersonalMCPServers has a launch attach the starter's personal MCP
// servers under the rules above (MCPStore.PersonalLaunch).
func (a *SessionAPI) WithPersonalMCPServers(list func(ctx context.Context, owner string) ([]string, error)) *SessionAPI {
	a.personalMCP = list
	return a
}

// launchMCPNames is the launch's server names: the project's enabled servers
// (WithMCPServers) and the starter's personal ones when personalMCPNames allows
// them. A failure to read the personal ones leaves them out and logs: a
// personal server never blocks a launch either.
func (a *SessionAPI) launchMCPNames(ctx context.Context, project pgtype.UUID, l mcpLaunch) (names []string, owner string, err error) {
	names, err = a.mcpServers(ctx, project)
	if err != nil {
		return nil, "", err
	}
	personal := a.personalMCPNames(ctx, project, l)
	if len(personal) > 0 {
		// The owner this launch decided on: the run resolves personal
		// servers for this person and nobody else.
		owner = l.starter
	}
	return append(names, personal...), owner, nil
}

// personalMCPNames is the owner's personal servers this launch may attach.
func (a *SessionAPI) personalMCPNames(ctx context.Context, project pgtype.UUID, l mcpLaunch) []string {
	owner := l.starter
	if a.personalMCP == nil || l.unattended || owner == "" || strings.HasPrefix(owner, "token:") {
		return nil
	}
	if !a.personalMCPAllowed(ctx, project) {
		return nil
	}
	names, err := a.personalMCP(ctx, owner)
	if err != nil {
		a.log.Warn("session: read the starter's personal MCP servers failed", zap.String("request_id", RequestIDFromContext(ctx)), zap.Error(err))
		return nil
	}
	return names
}
