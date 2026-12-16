package github

import (
	"fmt"
	"strings"

	"github.com/andrewmyhre/huddle/integrations"
)

var _ integrations.SessionDescriber = (*GitHub)(nil)

// huddleGitHubServer is the built-in MCP server name of the agent tools
// (server.HuddleGitHubServer).
const huddleGitHubServer = "huddle_github"

// SessionLine is GitHub's line in session.md (IMM-3054): the linked
// repositories and where they are cloned, that GH_TOKEN is set (the name, never
// the value) and whose account it reaches (IMM-3421), and whether the
// huddle_github tools are attached. The harness
// appends the clone outcomes of each repository itself.
func (*GitHub) SessionLine(in integrations.SessionLaunch) (string, bool) {
	if len(in.Repositories) == 0 {
		return "enabled for the organization, but no repository is linked to this project, so you have no git access through it.", true
	}
	parts := make([]string, len(in.Repositories))
	for i, r := range in.Repositories {
		parts[i] = integrations.CodeSpan(r.Name) + " (" + integrations.CodeSpan(r.Path) + ")"
	}
	s := fmt.Sprintf("linked repositories: %s. The harness clones them before your first turn; the Repositories section below says what happened.", strings.Join(parts, ", "))
	if in.GitHubToken {
		s += " Each clone's own git config holds its scoped token, so plain `git fetch` and `git push` work in it, and `gh` uses the same token for the repository it targets (the clone you run it in, `-R owner/repo`, or a `gh api repos/owner/repo/...` path)."
		// IMM-3421: the gh wrapper's default, named so the agent knows which
		// account a gh search or gh api graphql reaches.
		def := "the first installation's"
		if in.GitHubDefaultAccount != "" {
			def = "the " + integrations.CodeSpan(in.GitHubDefaultAccount) + " installation's"
		}
		s += " `GH_TOKEN` is set to " + def + " token, which gh uses for commands that name no repository (gh search, gh api graphql)."
	} else {
		s += " `GH_TOKEN` is not set, so you have no git or gh access to them this session."
	}
	for _, m := range in.MCPServers {
		if m == huddleGitHubServer {
			return s + " The `mcp__" + huddleGitHubServer + "__*` tools (pull requests, issues, checks) are attached.", true
		}
	}
	return s + " The `mcp__" + huddleGitHubServer + "__*` tools are not attached.", true
}
