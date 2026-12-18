package server

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/db"
	"github.com/andrewmyhre/huddle/db/sqlc"
)

// IMM-3495: Workflows and WorkflowRuns on project and organization tokens,
// over the real guard, the real role definitions and the real handlers, with
// in-memory stores. No Postgres.

const (
	wfTokOrg     = "e0000000-0000-4000-8000-0000000000e0"
	wfTokProj    = "e1000000-0000-4000-8000-0000000000e1"
	wfTokOther   = "e2000000-0000-4000-8000-0000000000e2" // a project of wfTokOrg2
	wfTokOrg2    = "e3000000-0000-4000-8000-0000000000e3"
	wfTokRun     = "e4000000-0000-4000-8000-0000000000e4"
	wfTokFlow    = "e5000000-0000-4000-8000-0000000000e5"
	wfTokOtherWF = "e6000000-0000-4000-8000-0000000000e6" // a workflow of wfTokOrg2
)

// wfTokWorkflows is a workflowStore holding one workflow per organization.
type wfTokWorkflows struct {
	workflowStore
	mu    sync.Mutex
	flows map[pgtype.UUID]sqlc.Workflow
}

func (s *wfTokWorkflows) GetOrganization(_ context.Context, id pgtype.UUID) (sqlc.Organization, error) {
	if uuidString(id) != wfTokOrg && uuidString(id) != wfTokOrg2 {
		return sqlc.Organization{}, pgx.ErrNoRows
	}
	return sqlc.Organization{ID: id}, nil
}

func (s *wfTokWorkflows) Get(_ context.Context, org, id pgtype.UUID) (sqlc.Workflow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w, ok := s.flows[id]
	if !ok || w.OrganizationID != org {
		return sqlc.Workflow{}, errWorkflowNotFound
	}
	return w, nil
}

func (s *wfTokWorkflows) Sections(context.Context, pgtype.UUID, pgtype.UUID) ([]sqlc.WorkflowSection, error) {
	return nil, nil
}

func (s *wfTokWorkflows) UpdateLocked(ctx context.Context, p workflowUpdate, check workflowUpdateCheck) (sqlc.Workflow, []sqlc.WorkflowSection, error) {
	if err := check(workflowGraph{}, s.Get, &p); err != nil {
		return sqlc.Workflow{}, nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	w, ok := s.flows[p.ID]
	if !ok || w.OrganizationID != p.OrganizationID {
		return sqlc.Workflow{}, nil, errWorkflowNotFound
	}
	w.Name, w.Description, w.UpdatedBy = p.Name, p.Description, p.UpdatedBy
	s.flows[p.ID] = w
	return w, nil, nil
}

// wfTokRig is the router with the real workflow and run handlers registered
// under the permissions cmd/huddle-go declares for them.
func wfTokRig(t *testing.T) (http.Handler, *memTokens, *wfTokWorkflows) {
	t.Helper()
	e, err := db.NewMemoryEnforcer()
	if err != nil {
		t.Fatal(err)
	}
	authz := CasbinAuthorizer{Enforcer: e, Personal: db.NoPersonalDomains{}}
	tokens := newMemTokens()
	orgs := &projectOrgs{orgOf: map[string]string{wfTokProj: wfTokOrg, wfTokOther: wfTokOrg2}}
	r := NewRouter("t", "0").WithAuth(newMemStore(), authz).WithTokens(tokens, authz).WithProjectOrganizations(orgs).WithLog(zap.NewNop())

	runs := NewWorkflowRunAPI(nil, nil)
	runs.store = &pinRunStore{
		project: mustUUID(t, wfTokProj), other: mustUUID(t, wfTokOther),
		runs: map[pgtype.UUID]pgtype.UUID{mustUUID(t, wfTokRun): mustUUID(t, wfTokProj)},
		pins: map[string]map[pgtype.UUID]bool{},
	}
	flows := &wfTokWorkflows{flows: map[pgtype.UUID]sqlc.Workflow{
		mustUUID(t, wfTokFlow):    {ID: mustUUID(t, wfTokFlow), OrganizationID: mustUUID(t, wfTokOrg), Name: "deploy", CreatedBy: "u", UpdatedBy: "u"},
		mustUUID(t, wfTokOtherWF): {ID: mustUUID(t, wfTokOtherWF), OrganizationID: mustUUID(t, wfTokOrg2), Name: "theirs", CreatedBy: "u", UpdatedBy: "u"},
	}}
	defs := NewWorkflowAPI(nil, nil)
	defs.store = flows

	inProject := func(r Resource, v Verb) Permission { return InProject(Permission{Resource: r, Verb: v}) }
	inOrg := func(r Resource, v Verb) Permission { return InOrganization(Permission{Resource: r, Verb: v}) }
	for _, err := range []error{
		Register(r, op(http.MethodGet, ProjectWorkflowRunPath, inProject(WorkflowRuns, Read)), runs.Get),
		Register(r, op(http.MethodGet, ProjectWorkflowRunsPath, inProject(WorkflowRuns, Read)), runs.List),
		Register(r, op(http.MethodPut, ProjectWorkflowRunPinPath, inProject(WorkflowRuns, Read)), runs.Pin),
		Register(r, op(http.MethodGet, OrganizationWorkflowPath, inOrg(Workflows, Read)), defs.Get),
		Register(r, op(http.MethodPatch, OrganizationWorkflowPath, inOrg(Workflows, Patch)), defs.Patch),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	return mustBuild(t, r, zap.NewNop()), tokens, flows
}

func wfTokMint(t *testing.T, tokens *memTokens, target db.TokenTarget, name string, perms []string) string {
	t.Helper()
	secret, _, err := db.MintTokenWith(context.Background(), tokens, target, name, "", perms, "creator", time.Time{}, time.Now())
	if err != nil {
		t.Fatalf("mint %s: %v", name, err)
	}
	return secret
}

func wfTokCall(h http.Handler, method, path, body, secret string) (int, string) {
	rec := serveJSON(h, method, path, body, func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+secret) })
	return rec.Code, rec.Body.String()
}

func runPath(project, run string) string {
	return strings.NewReplacer("{projectID}", project, "{runID}", run).Replace(ProjectWorkflowRunPath)
}

func flowPath(org, flow string) string {
	return strings.NewReplacer("{orgID}", org, "{workflowID}", flow).Replace(OrganizationWorkflowPath)
}

// A Custom project token with WorkflowRuns: Read reads its project's runs;
// one without it is refused, and so is the same token in another project.
func TestCustomProjectTokenReadsRunsWithWorkflowRunsRead(t *testing.T) {
	t.Parallel()
	h, tokens, _ := wfTokRig(t)
	proj, other := mustUUID(t, wfTokProj), mustUUID(t, wfTokOther)
	reader := wfTokMint(t, tokens, db.ProjectTokenTarget(proj), "runs", []string{"WorkflowRuns: Read"})
	files := wfTokMint(t, tokens, db.ProjectTokenTarget(proj), "files", []string{"ProjectFiles: Read"})
	elsewhere := wfTokMint(t, tokens, db.ProjectTokenTarget(other), "runs", []string{"WorkflowRuns: Read"})
	orgReader := wfTokMint(t, tokens, db.OrganizationTokenTarget(mustUUID(t, wfTokOrg)), "runs", []string{"WorkflowRuns: Read"})
	otherOrg := wfTokMint(t, tokens, db.OrganizationTokenTarget(mustUUID(t, wfTokOrg2)), "runs", []string{"WorkflowRuns: Read"})

	if code, body := wfTokCall(h, http.MethodGet, runPath(wfTokProj, wfTokRun), "", reader); code != http.StatusOK || !strings.Contains(body, wfTokRun) {
		t.Errorf("project token with WorkflowRuns: Read reading a run = %d %s, want 200 with the run", code, body)
	}
	if code, _ := wfTokCall(h, http.MethodGet, strings.Replace(ProjectWorkflowRunsPath, "{projectID}", wfTokProj, 1), "", reader); code != http.StatusOK {
		t.Errorf("project token with WorkflowRuns: Read listing runs = %d, want 200", code)
	}
	if code, _ := wfTokCall(h, http.MethodGet, runPath(wfTokProj, wfTokRun), "", orgReader); code != http.StatusOK {
		t.Errorf("organization token with WorkflowRuns: Read reading its project's run = %d, want 200", code)
	}
	for name, c := range map[string]struct{ secret, project string }{
		"project token without WorkflowRuns: Read": {files, wfTokProj},
		"project token of another project":         {elsewhere, wfTokProj},
		"project token aimed at another project":   {reader, wfTokOther},
		"organization token of another org":        {otherOrg, wfTokProj},
	} {
		if code, body := wfTokCall(h, http.MethodGet, runPath(c.project, wfTokRun), "", c.secret); code != http.StatusForbidden || !strings.Contains(body, "does not have WorkflowRuns: Read") {
			t.Errorf("%s = %d %s, want the guard's 403", name, code, body)
		}
	}
	// A pin is a person's: the guard passes the token, the handler refuses it.
	pin := strings.NewReplacer("{projectID}", wfTokProj, "{runID}", wfTokRun).Replace(ProjectWorkflowRunPinPath)
	if code, body := wfTokCall(h, http.MethodPut, pin, "", reader); code != http.StatusForbidden || !strings.Contains(body, "cannot pin") {
		t.Errorf("project token pinning a run = %d %s, want the handler's 403", code, body)
	}
}

// A read-only Workflows organization token reads a definition and cannot
// patch it; one with Workflows: Patch patches it, recorded as its actor; a
// project token reaches no organization definition; another organization's
// token is refused.
func TestOrganizationTokenWorkflowReadAndPatch(t *testing.T) {
	t.Parallel()
	h, tokens, flows := wfTokRig(t)
	org := db.OrganizationTokenTarget(mustUUID(t, wfTokOrg))
	readOnly := wfTokMint(t, tokens, org, "wf-read", []string{"Workflows: Read"})
	editor := wfTokMint(t, tokens, org, "wf-edit", []string{"Workflows: Read", "Workflows: Patch"})
	project := wfTokMint(t, tokens, db.ProjectTokenTarget(mustUUID(t, wfTokProj)), "wf", []string{"Workflows: Read", "WorkflowRuns: Read"})
	otherOrg := wfTokMint(t, tokens, db.OrganizationTokenTarget(mustUUID(t, wfTokOrg2)), "wf", []string{"Workflows: Read", "Workflows: Patch"})
	patch := `{"name":"deploy-2"}`

	if code, body := wfTokCall(h, http.MethodGet, flowPath(wfTokOrg, wfTokFlow), "", readOnly); code != http.StatusOK || !strings.Contains(body, `"deploy"`) {
		t.Errorf("read-only token reading = %d %s, want 200", code, body)
	}
	if code, body := wfTokCall(h, http.MethodPatch, flowPath(wfTokOrg, wfTokFlow), patch, readOnly); code != http.StatusForbidden || !strings.Contains(body, "does not have Workflows: Patch") {
		t.Errorf("read-only token patching = %d %s, want the guard's 403", code, body)
	}
	if code, body := wfTokCall(h, http.MethodPatch, flowPath(wfTokOrg, wfTokFlow), patch, editor); code != http.StatusOK || !strings.Contains(body, "deploy-2") {
		t.Errorf("Workflows: Patch token patching = %d %s, want 200", code, body)
	}
	w := flows.flows[mustUUID(t, wfTokFlow)]
	if want := db.TokenActor(db.TokenScopeOrganization, wfTokOrg, "wf-edit"); w.UpdatedBy != want {
		t.Errorf("updated_by = %q, want %q", w.UpdatedBy, want)
	}
	for name, c := range map[string]struct{ method, path, secret, body string }{
		"project token reading its org's workflow": {http.MethodGet, flowPath(wfTokOrg, wfTokFlow), project, ""},
		"other org token reading":                  {http.MethodGet, flowPath(wfTokOrg, wfTokFlow), otherOrg, ""},
		"other org token patching":                 {http.MethodPatch, flowPath(wfTokOrg, wfTokFlow), otherOrg, patch},
		"editor reading another org's workflow":    {http.MethodGet, flowPath(wfTokOrg2, wfTokOtherWF), editor, ""},
		"editor patching another org's workflow":   {http.MethodPatch, flowPath(wfTokOrg2, wfTokOtherWF), editor, patch},
	} {
		if code, body := wfTokCall(h, c.method, c.path, c.body, c.secret); code != http.StatusForbidden || !strings.Contains(body, " does not have ") {
			t.Errorf("%s = %d %s, want the guard's 403", name, code, body)
		}
	}
	if w := flows.flows[mustUUID(t, wfTokOtherWF)]; w.Name != "theirs" {
		t.Errorf("another organization's workflow changed: %q", w.Name)
	}
}

// The ceiling applies to the new permissions as to every other: a Contributor
// may give a project token WorkflowRuns: Read and Workflows: Read; an
// Organization Manager may give an organization token Workflows: Read but not
// Workflows: Patch, which a Workflow Manager may.
func TestWorkflowTokenPermissionsCeiling(t *testing.T) {
	t.Parallel()
	e, err := db.NewMemoryEnforcer()
	if err != nil {
		t.Fatal(err)
	}
	authz := CasbinAuthorizer{Enforcer: e, Personal: db.NoPersonalDomains{}}
	org := mustUUID(t, wfTokOrg)
	orgDom := db.OrganizationDomain(org)
	for _, b := range [][3]string{
		{"contrib", "Contributor", wfTokProj},
		{"orgmgr", db.OrganizationManagerRole, orgDom},
		{"wfmgr", "Workflow Manager", orgDom},
	} {
		if _, err := e.AddGroupingPolicy(b[0], b[1], b[2]); err != nil {
			t.Fatal(err)
		}
	}
	project, organization := db.ProjectTokenTarget(mustUUID(t, wfTokProj)), db.OrganizationTokenTarget(org)
	for _, c := range []struct {
		name    string
		who     string
		target  db.TokenTarget
		perms   []string
		missing string
	}{
		{"contributor, project token reads", "contrib", project, []string{"Workflows: Read", "WorkflowRuns: Read"}, ""},
		{"contributor, org token", "contrib", organization, []string{"Workflows: Read"}, "Workflows: Read"},
		{"org manager, reads", "orgmgr", organization, []string{"Workflows: Read", "WorkflowRuns: Read"}, ""},
		{"org manager lacks Patch", "orgmgr", organization, []string{"Workflows: Read", "Workflows: Patch"}, "Workflows: Patch"},
		{"workflow manager, Patch", "wfmgr", organization, []string{"Workflows: Read", "Workflows: Patch"}, ""},
	} {
		got, err := TokenCeilingMissing(authz, c.who, c.target, org, c.perms)
		if err != nil || got != c.missing {
			t.Errorf("%s: missing %q, %v; want %q", c.name, got, err, c.missing)
		}
	}
	// Outside the allow-list whoever asks (422, not the ceiling): a project
	// token is offered no definition write, and no token Workflows: Run.
	for _, c := range []struct {
		target db.TokenTarget
		perm   string
	}{{project, "Workflows: Patch"}, {project, "Workflows: Run"}, {organization, "Workflows: Run"}, {organization, "WorkflowSteps: Patch"}} {
		if _, err := TokenCeilingMissing(authz, "wfmgr", c.target, org, []string{c.perm}); err == nil || !strings.Contains(err.Error(), "cannot be granted") {
			t.Errorf("%s on a %s token: %v, want the allow-list's refusal", c.perm, c.target.Scope, err)
		}
	}
}
