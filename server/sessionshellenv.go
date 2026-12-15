package server

import (
	"strings"

	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/harness/runtime"
)

// launchEnv is the environment of a session launch's pod that the plan
// decides: the project's secrets, the plan's own values (provider,
// proxy), the scoped GitHub token, the volume mounts and the session ids
// (IMM-2461, IMM-3004, IMM-3182). names are the project secrets and the
// GitHub names the harness redacts (ProjectSecretNamesEnv), values every
// value to scrub from output, whatever its name.
//
// launchSession builds the agent's env from it and shellPlan (IMM-3404)
// builds the shell's, so a new source of env reaches both, and the shell
// takes it out again only by name (shellExcludedEnv).
func (p labPlan) launchEnv(row sqlc.Session) (env map[string]string, names []string, values [][]byte) {
	id := uuidString(row.ID)
	env = make(map[string]string, len(p.projectEnv)+len(p.env)+4)
	// The project's secrets first (IMM-2461), so every value the server
	// sets below wins on a name both use; the API refuses such names
	// anyway (validateSecretName).
	for k, v := range p.projectEnv {
		env[k] = v
	}
	for k, v := range p.env {
		env[k] = v
	}
	if p.subscription != "" {
		// No fallback to an API key, ever (IMM-2958): whatever a project
		// secret or the plan put in env that would take precedence over the
		// subscription's login is removed, after every source has been merged.
		stripSubscriptionEnv(env)
	}
	// The scoped GitHub token (IMM-3004), after the project's secrets so its
	// names win, and redacted and scrubbed like one.
	ghNames, ghValues := p.github.apply(env)
	// The project's volume mounts, for the harness's system prompt (IMM-3182).
	applyVolumeMounts(env, p.mounts)
	names, values = projectSecretsDelivered(p.projectEnv, env)
	names, values = append(names, ghNames...), append(values, ghValues...)
	if len(names) > 0 {
		// Names only, so the harness redacts these values whatever their
		// names look like (harnesses/claude, secretValues).
		env[ProjectSecretNamesEnv] = strings.Join(names, ",")
	}
	env[SessionIDEnv] = id
	if row.ParentSessionID.Valid {
		env[WorktreeIDEnv] = id
	}
	return env, names, values
}

// shellExcludedEnv is the one list of names the session shell (IMM-3396,
// docs/design/session-shell.md section 1) does not get from the agent's
// env. They are the harness's control credentials, not the project's: with
// them a shell could pose as the harness or spend the organization's
// provider.
//
//   - ANTHROPIC_API_KEY, ANTHROPIC_AUTH_TOKEN, ANTHROPIC_BASE_URL and
//     CLAUDE_CODE_OAUTH_TOKEN: the provider credential and where it goes.
//   - HUDDLE_MODEL, HUDDLE_PROVIDER, HUDDLE_TOOL_SEARCH: the model and
//     provider the harness runs.
//   - HUDDLE_HUB_ADDR, HUDDLE_HUB_TOKEN, HUDDLE_LAUNCH_ID: the harness's hub
//     credentials. The kubernetes driver adds them to the pod, never the
//     plan, so they are listed for the day a plan carries them.
//   - the egress proxy's URL, token and destinations (IMM-3319).
//
// shellEnvExcluded also drops every name runtime.SubscriptionEnvWithheld
// withholds (ANTHROPIC_*, CLAUDE_CODE_OAUTH_*, ...), so a provider variable
// this list has not heard of still stays out. The subscription's own
// credential is a volume, never env, and shellPlan never mounts it.
//
// Only this list and that predicate decide what the shell loses; nothing
// else is copied or filtered by hand. TestShellExcludedEnvList pins it.
var shellExcludedEnv = []string{
	"ANTHROPIC_API_KEY",
	"ANTHROPIC_AUTH_TOKEN",
	"ANTHROPIC_BASE_URL",
	"CLAUDE_CODE_OAUTH_TOKEN",
	"HUDDLE_MODEL",
	"HUDDLE_PROVIDER",
	labToolSearchEnv,
	"HUDDLE_HUB_ADDR",
	"HUDDLE_HUB_TOKEN",
	"HUDDLE_LAUNCH_ID",
	EgressProxyURLEnv,
	EgressProxyTokenEnv,
	EgressProxyDestsEnv,
}

// shellEnvExcluded reports whether the shell does not get the env name.
func shellEnvExcluded(name string) bool {
	for _, x := range shellExcludedEnv {
		if name == x {
			return true
		}
	}
	return runtime.SubscriptionEnvWithheld(name)
}

// ShellPlan is what a session's shell pod runs with (IMM-3404): the env and
// the pod's identity and volumes as the agent's launch has them, less what
// the shell must not have. The pod manager (IMM-3405) builds the pod from
// it. It holds secrets: never log it.
type ShellPlan struct {
	// Env is the agent's launch env (labPlan.launchEnv) without
	// shellExcludedEnv. A project secret added since the agent launched is
	// in it when the plan was built from a fresh read.
	Env map[string]string
	// Values are the values to scrub from anything the shell's output
	// reaches: the project secrets and the GitHub token, as for the agent.
	Values [][]byte
	// Spec is the launch spec the driver reads for the pod's image,
	// ServiceAccount (the project's), volumes, working directory and egress
	// policy. LaunchKind is LaunchKindShell. It carries none of the
	// harness's: no command, provider egress, egress proxy, harness CLI
	// image or subscription, so the subscription's auth volume is never
	// mounted.
	Spec runtime.Spec
}

// shellPlan is the plan for a shell on the session row from the launch plan
// p. env and spec are copied, so the plan can be changed freely. The
// agent's harness controls (unattended, permission mode, profile, MCP,
// skills, goal, instructions) are set by launchSession outside launchEnv, so
// a shell never has them, and an unattended or child session's shell is as
// any other's: the project's secrets, the GitHub token and the session ids
// (a child keeps HUDDLE_WORKTREE_ID, as its agent has it).
func (c *sessionRunner) shellPlan(row sqlc.Session, p labPlan) ShellPlan {
	agent, _, values := p.launchEnv(row)
	env := make(map[string]string, len(agent))
	for k, v := range agent {
		if !shellEnvExcluded(k) {
			env[k] = v
		}
	}
	return ShellPlan{
		Env:    env,
		Values: values,
		Spec: runtime.Spec{
			LaunchKind: runtime.LaunchKindShell,
			// The image stored on the session, as the agent's.
			Image: sessionImage(row, p.harness.Image),
			Env:   env,
			// The project's own volumes, the session's repositories and
			// mounts.
			ProjectID:     uuidString(row.ProjectID),
			SessionID:     uuidString(row.ID),
			Mounts:        p.mounts,
			RepoWorkspace: c.repoWorkspaceFor(p.github.workspace, row.ID),
			// The project's egress, identical to the agent's.
			ServiceEgress:  p.serviceEgress,
			InternetEgress: p.internetEgress,
			Resources:      p.resources,
		},
	}
}
