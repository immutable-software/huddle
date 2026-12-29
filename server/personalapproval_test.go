package server

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/db/sqlc"
	harnessv1 "github.com/andrewmyhre/huddle/harness/gen/harnessv1"
	"github.com/andrewmyhre/huddle/harness/state"
)

// IMM-3639: a personal tool behaves like any other tool on a turn its owner
// started (no owner-only answer, always-allow allowed), and is refused without
// a prompt on any other turn (mcprequester.go).

func TestIsPersonalMCPTool(t *testing.T) {
	t.Parallel()
	for tool, want := range map[string]bool{
		"mcp__my_gmail__send":  true,
		"mcp__my_x__a__b":      true,
		"mcp__my_":             true, // prefix alone fails closed
		"mcp__my_x__read":      true,
		"mcp__my__read":        false, // a server named "my" is not personal
		"mcp__my":              false,
		"mcp__my__my_x":        false, // my_ in the tool half of server "my"
		"mcp__monarch__list":   false,
		"mcp__mymail__send":    false, // not the my_ prefix
		"mcp__huddle_mail__x":  false,
		"my_gmail":             false, // not an MCP tool name
		"Bash":                 false,
		"":                     false,
		"mcp__x__my_tool_name": false, // my_ in the tool half only
	} {
		if got := isPersonalMCPTool(tool); got != want {
			t.Errorf("isPersonalMCPTool(%q) = %v, want %v", tool, got, want)
		}
	}
}

// An always-allow rule for a personal tool is stored like any MCP tool's.
// Kills: a my_ guard left in validateMCPToolRule (assertions), and in
// ruleFromCall's offer (assertion).
func TestAlwaysAllowRuleForAPersonalTool(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"mcp__my_gmail__send", "mcp__my_x__a"} {
		if err := validateAlwaysAllow(tool, ""); err != nil {
			t.Errorf("%q: err = %v, want accepted", tool, err)
		}
	}
	// Huddle Mail still always asks.
	if err := validateAlwaysAllow("mcp__huddle_mail__send_email", ""); err == nil {
		t.Error("a Huddle Mail rule was accepted")
	}
	p := state.PermissionRequest{ToolName: "mcp__my_gmail__send", InputJSON: `{}`}
	if opts := alwaysAllowOptions(p, nil); len(opts) != 1 || opts[0].ToolName != p.ToolName {
		t.Errorf("options = %+v, want the exact tool", opts)
	}
	if tool, _, ok := ruleFromCall(p.ToolName, `{}`, false); !ok || tool != p.ToolName {
		t.Errorf("ruleFromCall = %q %v, want the exact tool", tool, ok)
	}
}

// A project rule for a my_ tool is handed to the harness like any other.
// Kills: the old drop of personal tools in effectiveRulesWire (assertion).
func TestProjectRulesWireKeepsPersonalTools(t *testing.T) {
	t.Parallel()
	db := newMemConvDB()
	pid, _ := newUUID()
	db.rules = map[pgtype.UUID][]sqlc.ProjectPermissionRule{pid: {
		{ToolName: "mcp__my_gmail__send"}, {ToolName: "mcp__docs__read"}, {ToolName: "Read"},
	}}
	got, err := newSessionRunner(db, zap.NewNop()).effectiveRulesWire(t.Context(), pid)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].GetToolName() != "mcp__my_gmail__send" {
		t.Fatalf("wire rules = %v, want all three", got)
	}
}

// asOtherStarter makes session id one that other started, with the rig's
// user a joined participant.
func (rig *convAPIRig) asOtherStarter(t *testing.T, id, other string) {
	t.Helper()
	sid := mustUUID(t, id)
	rig.db.mu.Lock()
	c := rig.db.convs[sid]
	c.CreatedBy = other
	rig.db.convs[sid] = c
	rig.db.mu.Unlock()
	rig.db.setParticipant(sqlc.SessionParticipant{SessionID: sid, UserID: testSub, Role: ParticipantRoleMember, State: ParticipantJoined})
}

// withOwnPersonal has the rig's sessions launch with testSub's personal
// my_gmail and the project's docs.
func withOwnPersonal(rig *convAPIRig) {
	rig.api.WithMCPServers(func(context.Context, pgtype.UUID) ([]string, error) { return []string{"docs"}, nil })
	rig.api.WithPersonalMCPServers(func(_ context.Context, owner string) ([]string, error) {
		if owner == testSub {
			return []string{"my_gmail"}, nil
		}
		return nil, nil
	})
	rig.api.runner.mcp = &mcpProxy{servers: &fakeMCPServers{servers: map[string]MCPServerConfig{
		"my_gmail": {URL: "https://gmail.example/mcp", Enabled: true, Tier: MCPTierPersonal, ID: "00000000-0000-4000-8000-0000000000b5"},
		"docs":     {URL: "https://docs.example/mcp", Enabled: true, Tier: MCPTierProject},
	}}, client: &fakeMCPClient{}}
}

// On the owner's turn a personal tool's prompt is an ordinary one: it is left
// pending, anyone who may answer prompts answers it, its suggestion ids reach
// the harness, and Always allow is offered and stored.
// Kills: an owner-only check left in AnswerPermission (assertion: the
// participant's answer is 403), the suggestion ids dropped (assertion), the
// always-allow refusal left in (assertion), refusing the owner's own prompt in
// the sweep (assertion: it is not pending).
func TestPersonalToolPromptOnTheOwnersTurn(t *testing.T) {
	t.Parallel()
	t.Run("another participant may answer, with the suggestion ids", func(t *testing.T) {
		t.Parallel()
		var wl *watchedLauncher
		rig := newPermissionRigWith(t, nil, func(l LabLauncher) LabLauncher {
			wl = &watchedLauncher{LabLauncher: l}
			return wl
		})
		withOwnPersonal(rig)
		c := rig.create(t, "mcp mcp__my_gmail__send")
		req := rig.waitPending(t, c.ID)
		if r := rig.api.runner.activeSession(c.ID); r == nil || r.mcpOwnerNow() != testSub {
			t.Fatal("the launch did not attach the owner's server")
		}
		rig.asOtherStarter(t, c.ID, carol)
		body := map[string]any{"allow": true, "suggestion_ids": []string{"s0"}}
		if code := rig.answer(t, c.ID, req.RequestID, body); code != http.StatusOK {
			t.Fatalf("answer = %d, want 200", code)
		}
		ds := wl.session(0).decisionsTaken()
		if len(ds) != 1 || !ds[0].GetAllow() || !slices.Equal(ds[0].GetSuggestionIds(), []string{"s0"}) {
			t.Fatalf("decisions = %v, want one allow with suggestion id s0", ds)
		}
	})
	t.Run("always allow is offered and stored", func(t *testing.T) {
		t.Parallel()
		rig := newModeRig(t)
		withOwnPersonal(rig)
		c := rig.create(t, "mcp mcp__my_gmail__send")
		req := rig.waitPending(t, c.ID)
		if len(req.AlwaysAllow) == 0 {
			t.Fatal("no always-allow rule on offer")
		}
		if res := rig.alwaysAllow(t, c.ID, req.RequestID, req.AlwaysAllow[0].SuggestionID); res.Code != http.StatusOK {
			t.Fatalf("always allow = %d: %s, want 200", res.Code, res.Body)
		}
		rules := rig.rules(t)
		if len(rules) != 1 || rules[0].ToolName != "mcp__my_gmail__send" {
			t.Fatalf("rules = %+v, want the personal tool's", rules)
		}
	})
}

// heldSession is a LabSession holding fixed permission requests, recording the
// decisions sent to it.
type heldSession struct {
	LabSession
	view state.View

	mu        sync.Mutex
	decisions []*harnessv1.PermissionDecision
}

func (s *heldSession) View() state.View { return s.view }

func (s *heldSession) RespondPermission(_ context.Context, d *harnessv1.PermissionDecision) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.decisions = append(s.decisions, d)
	return nil
}

func (s *heldSession) taken() []*harnessv1.PermissionDecision {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.decisions)
}

// On a turn its owner did not start, a held prompt for a personal tool is
// denied at once with the refusal, and never waits for anyone; the owner's own
// turn and a project tool are left as prompts.
// Kills: dropping refusePersonalPending from the sweep (assertion: no
// decision), judging the prompt by anything but the turn (assertions on the
// owner's row and the brief rows), refusing a project tool (assertion).
func TestPersonalToolPromptRefusedOffTheOwnersTurn(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name    string
		prompts []labPrompt
		brief   bool
		refused bool
	}{
		{name: "the owner's turn", prompts: []labPrompt{turnPrompt(1, alice, true, true, false)}},
		{name: "another participant's turn", prompts: []labPrompt{turnPrompt(1, bob, true, true, false)}, refused: true},
		{name: "a sub-agent's result after the owner's turn", prompts: []labPrompt{turnPrompt(1, alice, true, true, true), turnPrompt(2, subagentSubjectPrefix+"c1", true, true, false)}, refused: true},
		{name: "a turn the harness began itself", prompts: []labPrompt{turnPrompt(1, alice, true, true, true)}, refused: true},
		{name: "a sub-agent's or workflow step's brief by the owner", prompts: []labPrompt{turnPrompt(1, alice, true, true, false)}, brief: true, refused: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			_, r := requesterRig(t, nil)
			hs := &heldSession{view: state.View{Roots: []*state.Node{{PermissionRequests: []state.PermissionRequest{
				{RequestID: "personal", ToolName: "mcp__my_gmail__send"},
				{RequestID: "project", ToolName: "mcp__docs__read"},
			}}}}}
			r.mu.Lock()
			hs.LabSession = r.session
			r.session = hs
			if c.brief {
				r.mcpRequester = briefRequester()
			}
			r.mu.Unlock()
			setTurn(r, true, c.prompts...)
			r.autoAllowPending(t.Context())
			ds := hs.taken()
			if !c.refused {
				if len(ds) != 0 {
					t.Fatalf("decisions = %v, want the prompts left pending", ds)
				}
				return
			}
			if len(ds) != 1 {
				t.Fatalf("decisions = %v, want one denial", ds)
			}
			d := ds[0]
			if d.GetRequestId() != "personal" || d.GetAllow() || d.GetMessage() != aliceOnly || d.GetAnsweredBy() != harnessv1.PermissionAnswerer_PERMISSION_ANSWERER_RULE {
				t.Errorf("decision = %v, want a rule's denial of the personal prompt with %q", d, aliceOnly)
			}
			if strings.Contains(d.GetMessage(), "Ask") {
				t.Errorf("refusal %q asks for a prompt", d.GetMessage())
			}
		})
	}
}
