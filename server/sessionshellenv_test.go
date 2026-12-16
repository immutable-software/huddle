package server

import (
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/harness/runtime"
	"github.com/andrewmyhre/huddle/integrations"
)

func shellTestRow(child bool) sqlc.Session {
	row := sqlc.Session{ID: pgtype.UUID{Bytes: [16]byte{1}, Valid: true}, ProjectID: pgtype.UUID{Bytes: [16]byte{2}, Valid: true}}
	if child {
		row.ParentSessionID = pgtype.UUID{Bytes: [16]byte{3}, Valid: true}
	}
	return row
}

func shellTestPlan() labPlan {
	return labPlan{
		env: map[string]string{
			"ANTHROPIC_API_KEY": "sk-provider", "ANTHROPIC_BASE_URL": "http://relay", "HUDDLE_MODEL": "m",
			"HUDDLE_PROVIDER": "anthropic", labToolSearchEnv: "off",
			EgressProxyURLEnv: "http://proxy", EgressProxyTokenEnv: "ptok", EgressProxyDestsEnv: "a.example",
			"HUDDLE_HUB_TOKEN": "hub", "CLAUDE_CODE_OAUTH_TOKEN": "oauth", "ANTHROPIC_AUTH_TOKEN": "auth",
		},
		projectEnv:     map[string]string{"AWS_ACCESS_KEY_ID": "AKIA", "DB_PASSWORD": "pw"},
		github:         gitHubLaunch{tokens: []launchToken{{token: "ghs_x", expires: time.Unix(1e9, 0), repos: []string{"o/r"}}}},
		mounts:         []integrations.Mount{{Name: "data", Path: "/mnt/data"}},
		harness:        LabHarness{Image: "img:1"},
		serviceEgress:  []runtime.ServiceEndpoint{{}},
		internetEgress: true,
	}
}

func TestShellExcludedEnvList(t *testing.T) {
	got := append([]string(nil), shellExcludedEnv...)
	sort.Strings(got)
	want := []string{
		"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL", "CLAUDE_CODE_OAUTH_TOKEN",
		"HUDDLE_EGRESS_PROXY_DESTS", "HUDDLE_EGRESS_PROXY_TOKEN", "HUDDLE_EGRESS_PROXY_URL",
		"HUDDLE_HUB_ADDR", "HUDDLE_HUB_TOKEN", "HUDDLE_LAUNCH_ID", "HUDDLE_MODEL", "HUDDLE_PROVIDER", "HUDDLE_TOOL_SEARCH",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("shellExcludedEnv changed (a change needs the design's review):\n got %v\nwant %v", got, want)
	}
}

// The shell env is exactly the agent's launch env minus the excluded names,
// and every excluded name is absent.
func TestShellPlanEnvIsAgentEnvMinusExcluded(t *testing.T) {
	p, row := shellTestPlan(), shellTestRow(false)
	agent, _, _ := p.launchEnv(row)
	sp := (&sessionRunner{}).shellPlan(row, p)
	want := map[string]string{}
	for k, v := range agent {
		if !shellEnvExcluded(k) {
			want[k] = v
		}
	}
	if !reflect.DeepEqual(sp.Env, want) {
		t.Fatalf("shell env %v, want %v", sp.Env, want)
	}
	for _, k := range shellExcludedEnv {
		if _, ok := sp.Env[k]; ok {
			t.Errorf("%s is in the shell env", k)
		}
	}
	for _, k := range []string{"AWS_ACCESS_KEY_ID", "DB_PASSWORD", GitHubTokenEnv, SessionIDEnv, VolumeMountsEnv, ProjectSecretNamesEnv} {
		if sp.Env[k] == "" {
			t.Errorf("%s missing from the shell env", k)
		}
	}
	if sp.Env[SessionIDEnv] != uuidString(row.ID) {
		t.Errorf("session id %q", sp.Env[SessionIDEnv])
	}
	if !reflect.DeepEqual(sp.Spec.Env, sp.Env) {
		t.Error("spec env differs from plan env")
	}
	// The agent's own map is not changed by the shell plan.
	if agent2, _, _ := p.launchEnv(row); !reflect.DeepEqual(agent, agent2) {
		t.Error("planning a shell changed the launch env")
	}
}

// A secret added after the plan was first built is in the next shell's env by
// construction, with no list of names to update.
func TestShellPlanFollowsNewSecrets(t *testing.T) {
	p, row := shellTestPlan(), shellTestRow(false)
	if _, ok := (&sessionRunner{}).shellPlan(row, p).Env["NEW_SECRET"]; ok {
		t.Fatal("present before it exists")
	}
	p.projectEnv["NEW_SECRET"] = "v"
	sp := (&sessionRunner{}).shellPlan(row, p)
	if sp.Env["NEW_SECRET"] != "v" {
		t.Fatal("a secret added later is missing")
	}
	if got := sp.Env[ProjectSecretNamesEnv]; got == "" || !containsName(got, "NEW_SECRET") {
		t.Fatalf("secret names %q lack NEW_SECRET", got)
	}
	found := false
	for _, v := range sp.Values {
		found = found || string(v) == "v"
	}
	if !found {
		t.Error("the new secret's value is not scrubbed")
	}
}

func containsName(list, name string) bool {
	for _, n := range splitComma(list) {
		if n == name {
			return true
		}
	}
	return false
}

func splitComma(s string) []string {
	var out []string
	cur := ""
	for _, r := range s {
		if r == ',' {
			out = append(out, cur)
			cur = ""
			continue
		}
		cur += string(r)
	}
	return append(out, cur)
}

// A subscription session's shell never has the subscription's volume, its
// provider egress or the proxy, and no variable that would use one.
func TestShellPlanSubscriptionNeverMounted(t *testing.T) {
	p, row := shellTestPlan(), shellTestRow(false)
	p.subscription, p.subscriptionOwner = "11111111-1111-1111-1111-111111111111", "owner"
	p.egress = []runtime.Endpoint{{}}
	p.proxy = &LaunchProxy{URL: "http://proxy", Token: "ptok"}
	p.projectEnv["ANTHROPIC_API_KEY"] = "from-project"
	sp := (&sessionRunner{}).shellPlan(row, p)
	s := sp.Spec
	if s.SubscriptionID != "" || s.ProviderEgress != nil || s.EgressProxy || s.HarnessCLIImage != "" || s.Command != nil {
		t.Fatalf("harness fields in the shell spec: %+v", s)
	}
	if s.LaunchKind != runtime.LaunchKindShell {
		t.Errorf("launch kind %q", s.LaunchKind)
	}
	for k := range sp.Env {
		if runtime.SubscriptionEnvWithheld(k) || shellEnvExcluded(k) {
			t.Errorf("%s in a subscription shell", k)
		}
	}
	if sp.Env["DB_PASSWORD"] != "pw" {
		t.Error("project secrets missing")
	}
}

// Unattended is a harness control set outside launchEnv, so it changes
// nothing; a child keeps its worktree id as its agent does, and a root
// session has none.
func TestShellPlanChildAndUnattended(t *testing.T) {
	p := shellTestPlan()
	root := (&sessionRunner{}).shellPlan(shellTestRow(false), p)
	if _, ok := root.Env[WorktreeIDEnv]; ok {
		t.Error("a root session's shell has a worktree id")
	}
	unattended := shellTestRow(false)
	unattended.Unattended = true
	if u := (&sessionRunner{}).shellPlan(unattended, p); !reflect.DeepEqual(u.Env, root.Env) {
		t.Error("unattended changes the shell env")
	}
	childRow := shellTestRow(true)
	child := (&sessionRunner{}).shellPlan(childRow, p)
	if child.Env[WorktreeIDEnv] != uuidString(childRow.ID) || child.Env[SessionIDEnv] != uuidString(childRow.ID) {
		t.Errorf("child ids %q %q", child.Env[WorktreeIDEnv], child.Env[SessionIDEnv])
	}
	for _, k := range []string{UnattendedEnv, AskPermissionEnv, ProfileEnv, MCPServersEnv, SkillsEnv, SessionContextEnv, AgentInstructionsEnv} {
		if _, ok := child.Env[k]; ok {
			t.Errorf("harness control %s in the shell env", k)
		}
	}
}

// The shell has the agent's image, volumes and egress.
func TestShellPlanSpecMatchesAgent(t *testing.T) {
	p, row := shellTestPlan(), shellTestRow(false)
	s := (&sessionRunner{}).shellPlan(row, p).Spec
	if s.Image != "img:1" || s.ProjectID != uuidString(row.ProjectID) || s.SessionID != uuidString(row.ID) ||
		!reflect.DeepEqual(s.Mounts, p.mounts) || !reflect.DeepEqual(s.ServiceEgress, p.serviceEgress) || !s.InternetEgress {
		t.Fatalf("spec %+v", s)
	}
}
