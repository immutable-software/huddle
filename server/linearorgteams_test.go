package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"

	"github.com/andrewmyhre/huddle/db"
	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/integrations"
	"github.com/andrewmyhre/huddle/integrations/linear"
	"github.com/andrewmyhre/huddle/roles"
	"github.com/andrewmyhre/huddle/secretbox"
)

// The organization's Linear team routes (IMM-3382) over the in-memory link
// store, a Linker that offers teams, and the real role table.

func (m *memLinkStore) ListOrganizationProjectNames(_ context.Context, org pgtype.UUID) ([]sqlc.ListOrganizationProjectNamesRow, error) {
	var out []sqlc.ListOrganizationProjectNamesRow
	for _, p := range m.projects {
		if p.OrganizationID == org {
			out = append(out, sqlc.ListOrganizationProjectNamesRow{ID: p.ID, Slug: p.Slug, Name: p.Name})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (m *memLinkStore) ListOrganizationLinearTeamLinks(_ context.Context, org pgtype.UUID) ([]sqlc.ListOrganizationLinearTeamLinksRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []sqlc.ListOrganizationLinearTeamLinksRow
	for _, l := range m.links {
		if m.projects[l.ProjectID].OrganizationID == org && m.kindOf(l.IntegrationID) == integrations.KindLinear && l.ResourceKind == linear.ResourceTeam {
			out = append(out, sqlc.ListOrganizationLinearTeamLinksRow{ID: l.ID, ProjectID: l.ProjectID, ResourceID: l.ResourceID, ResourceLabel: l.ResourceLabel, ResourceExternalID: l.ResourceExternalID})
		}
	}
	return out, nil
}

func (m *memLinkStore) CountOrganizationSessionIssuePrefixes(context.Context, pgtype.UUID) ([]sqlc.CountOrganizationSessionIssuePrefixesRow, error) {
	m.prefixCalls++
	return m.prefixes, nil
}

type teamLinker struct {
	*fakeIntegration
	teams   []integrations.Resource
	err     error
	allowed int
	denied  map[string]bool
}

func (l *teamLinker) Candidates(context.Context, integrations.Host, integrations.Config, string) ([]integrations.Resource, error) {
	if l.err != nil {
		return nil, l.err
	}
	return l.teams, nil
}

func (l *teamLinker) Allowed(_ context.Context, _ integrations.Host, _ integrations.Config, r integrations.Resource) error {
	l.allowed++
	if l.denied[r.ID] {
		return errors.New("denied")
	}
	return nil
}

func team(id, key, name string) integrations.Resource {
	return integrations.Resource{Kind: linear.ResourceTeam, ID: id, Label: key + " " + name, ExternalID: key, Attrs: map[string]string{"key": key, "name": name}}
}

type teamsRig struct {
	store  *memLinkStore
	api    *ProjectIntegrationsAPI
	e      *db.Enforcer
	h      http.Handler
	linker *teamLinker
	org    pgtype.UUID
	other  pgtype.UUID
	p1, p2 string // in org
	pOther string // in another organization
}

func newTeamsRig(t *testing.T) *teamsRig {
	t.Helper()
	box, err := secretbox.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	linker := &teamLinker{fakeIntegration: &fakeIntegration{kind: integrations.KindLinear},
		teams: []integrations.Resource{team("t-imm", "IMM", "Immutable"), team("t-ops", "OPS", "Ops")}, denied: map[string]bool{}}
	reg := integrations.NewRegistry()
	if err := reg.Register(linker); err != nil {
		t.Fatal(err)
	}
	rig := &teamsRig{store: &memLinkStore{projects: map[pgtype.UUID]sqlc.Project{}, integs: map[string]sqlc.OrganizationIntegration{}}, linker: linker}
	rig.org, _ = newUUID()
	rig.other, _ = newUUID()
	for _, p := range []struct {
		dst  *string
		org  pgtype.UUID
		name string
	}{{&rig.p1, rig.org, "Alpha"}, {&rig.p2, rig.org, "Beta"}, {&rig.pOther, rig.other, "Gamma"}} {
		id, _ := newUUID()
		rig.store.projects[id] = sqlc.Project{ID: id, OrganizationID: p.org, Name: p.name, Slug: strings.ToLower(p.name)}
		*p.dst = uuidString(id)
	}
	id, _ := newUUID()
	secrets, _ := json.Marshal(map[string]string{"bot_token": fakeToken})
	ct, err := box.Seal(secrets, integrationAAD(id, integrationColSecrets))
	if err != nil {
		t.Fatal(err)
	}
	rig.store.integs[integKey(rig.org, integrations.KindLinear)] = sqlc.OrganizationIntegration{ID: id, OrganizationID: rig.org, Kind: integrations.KindLinear, Enabled: true,
		Config: []byte(`{}`), SecretsCiphertext: ct, SecretsVersion: 1, UpdatedBy: "u"}
	log := zap.New(zapcore.NewCore(zapcore.NewJSONEncoder(zap.NewProductionEncoderConfig()), zapcore.AddSync(&lockedLog{}), zapcore.DebugLevel))
	rig.e, err = db.NewMemoryEnforcer()
	if err != nil {
		t.Fatal(err)
	}
	authz := CasbinAuthorizer{Enforcer: rig.e, Personal: db.NoPersonalDomains{}}
	rig.api = (&ProjectIntegrationsAPI{store: rig.store, box: box, reg: reg, log: log}).WithAuthorizer(authz)
	r := NewRouter("t", "0").WithAuth(newMemStore(), authz).WithLog(log)
	read := InOrganization(Permission{Resource: OrganizationIntegrations, Verb: Read})
	for _, err := range []error{
		Register(r, op(http.MethodGet, OrganizationLinearTeamsPath, read), rig.api.LinearTeams),
		Register(r, op(http.MethodGet, OrganizationLinearProjectsPath, read), rig.api.LinearProjects),
		Register(r, op(http.MethodPut, OrganizationLinearProjectsPath, read), rig.api.LinearLinkProjects),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	rig.h = mustBuild(t, r, log)
	return rig
}

// bind makes the test user hold role in a domain, in addition to earlier bindings.
func (rig *teamsRig) bind(t *testing.T, role, domain string) {
	t.Helper()
	if _, err := rig.e.AddGroupingPolicy(testSub, role, domain); err != nil {
		t.Fatal(err)
	}
}

// denyProjects answers as inner except that ProjectIntegrations is refused in
// the listed projects: the real role table gives an Organization Admin every
// project's permissions, so a caller who may read the organization but not
// link in a project is made here.
type denyProjects struct {
	inner Authorizer
	deny  map[string]bool
}

func (d denyProjects) Authorize(sub string, scope db.Scope, object, action string) (bool, error) {
	if object == string(ProjectIntegrations) && d.deny[scope.Project] {
		return false, nil
	}
	return d.inner.Authorize(sub, scope, object, action)
}

// asAdmin: an Organization Admin of the organization who may not link in p2.
func (rig *teamsRig) asAdmin(t *testing.T) {
	t.Helper()
	rig.bind(t, db.OrganizationAdminRole, db.OrganizationDomain(rig.org))
	rig.api.WithAuthorizer(denyProjects{inner: CasbinAuthorizer{Enforcer: rig.e, Personal: db.NoPersonalDomains{}}, deny: map[string]bool{rig.p2: true}})
}

func (rig *teamsRig) do(method, path, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	path = strings.Replace(path, "{"+OrganizationIDParam+"}", uuidString(rig.org), 1)
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.AddCookie(&http.Cookie{Name: SessionCookie, Value: testSessionID})
	rig.h.ServeHTTP(rec, req)
	return rec
}

func (rig *teamsRig) projects(t *testing.T) map[string]LinearOrgProject {
	t.Helper()
	rec := rig.do(http.MethodGet, OrganizationLinearProjectsPath, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("projects = %d: %s", rec.Code, rec.Body)
	}
	var out struct{ Projects []LinearOrgProject }
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	m := map[string]LinearOrgProject{}
	for _, p := range out.Projects {
		m[p.ProjectID] = p
	}
	return m
}

func (rig *teamsRig) bulk(t *testing.T, body map[string][]string) (int, map[string]LinearBulkLinkResult) {
	t.Helper()
	b, _ := json.Marshal(body)
	rec := rig.do(http.MethodPut, OrganizationLinearProjectsPath, string(b))
	var out struct{ Results []LinearBulkLinkResult }
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
	}
	m := map[string]LinearBulkLinkResult{}
	for _, r := range out.Results {
		m[r.ProjectID] = r
	}
	return rec.Code, m
}

func TestLinearTeamsLists(t *testing.T) {
	t.Parallel()
	rig := newTeamsRig(t)
	rig.asAdmin(t)
	rec := rig.do(http.MethodGet, OrganizationLinearTeamsPath, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("teams = %d: %s", rec.Code, rec.Body)
	}
	var out struct{ Teams []LinearTeam }
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if len(out.Teams) != 2 || out.Teams[0] != (LinearTeam{ID: "t-imm", Key: "IMM", Name: "Immutable"}) {
		t.Fatalf("teams = %+v", out.Teams)
	}
}

func TestLinearRoutesNeedOrganizationRead(t *testing.T) {
	t.Parallel()
	rig := newTeamsRig(t)
	// A project manager only, no organization role.
	rig.bind(t, roles.ProjectManager, rig.p1)
	for _, c := range []struct{ method, path, body string }{
		{http.MethodGet, OrganizationLinearTeamsPath, ""},
		{http.MethodGet, OrganizationLinearProjectsPath, ""},
		{http.MethodPut, OrganizationLinearProjectsPath, `{"` + rig.p1 + `":["t-imm"]}`},
	} {
		if rec := rig.do(c.method, c.path, c.body); rec.Code != http.StatusForbidden {
			t.Errorf("%s %s = %d, want 403: %s", c.method, c.path, rec.Code, rec.Body)
		}
	}
	if len(rig.store.links) != 0 {
		t.Error("a refused request linked something")
	}
}

func TestLinearRoutesRefusals(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		prep func(*teamsRig)
		code int
		want string
	}{
		"not connected": {func(r *teamsRig) {
			r.linker.err = integrations.Refusal("Linear is not connected to a workspace yet; an organization admin must connect Linear first")
		}, http.StatusUnprocessableEntity, "not connected"},
		"needs_reconnect": {func(r *teamsRig) {
			r.linker.err = integrations.Refusal("Linear refused the stored grant; an organization admin must connect Linear again before teams can be linked")
		}, http.StatusUnprocessableEntity, "connect Linear again"},
		"not installed": {func(r *teamsRig) { delete(r.store.integs, integKey(r.org, integrations.KindLinear)) }, http.StatusNotFound, "not installed"},
		"turned off": {func(r *teamsRig) {
			k := integKey(r.org, integrations.KindLinear)
			row := r.store.integs[k]
			row.Enabled = false
			r.store.integs[k] = row
		}, http.StatusUnprocessableEntity, "turned off"},
		"linear down": {func(r *teamsRig) { r.linker.err = errors.New("boom") }, http.StatusBadGateway, "could not list"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rig := newTeamsRig(t)
			rig.asAdmin(t)
			c.prep(rig)
			for _, req := range []struct{ method, path, body string }{
				{http.MethodGet, OrganizationLinearTeamsPath, ""},
				{http.MethodGet, OrganizationLinearProjectsPath, ""},
				{http.MethodPut, OrganizationLinearProjectsPath, `{"` + rig.p1 + `":["t-imm"]}`},
			} {
				rec := rig.do(req.method, req.path, req.body)
				if rec.Code != c.code || !strings.Contains(rec.Body.String(), c.want) {
					t.Errorf("%s %s = %d %s, want %d containing %q", req.method, req.path, rec.Code, rec.Body, c.code, c.want)
				}
			}
			if len(rig.store.links) != 0 || len(rig.store.audit) != 0 {
				t.Error("a refused request wrote something")
			}
		})
	}
}

func TestLinearProjectsSuggestAndCanLink(t *testing.T) {
	t.Parallel()
	rig := newTeamsRig(t)
	rig.asAdmin(t)
	id := func(s string) pgtype.UUID { u, _ := parseUUID(s); return u }
	rig.store.prefixes = []sqlc.CountOrganizationSessionIssuePrefixesRow{
		{ProjectID: id(rig.p1), Prefix: "IMM", Sessions: 5},
		{ProjectID: id(rig.p1), Prefix: "OPS", Sessions: 2},
		{ProjectID: id(rig.p1), Prefix: "XYZ", Sessions: 9}, // no such team: skipped
		{ProjectID: id(rig.p2), Prefix: "OPS", Sessions: 3},
		{ProjectID: id(rig.p2), Prefix: "IMM", Sessions: 3}, // a tie: by key
	}
	got := rig.projects(t)
	if rig.store.prefixCalls != 1 {
		t.Errorf("prefix count asked %d times, want 1 for the whole organization", rig.store.prefixCalls)
	}
	if len(got) != 2 {
		t.Fatalf("projects = %+v, want the organization's two", got)
	}
	if s := got[rig.p1].SuggestedTeam; s == nil || s.TeamID != "t-imm" || s.Key != "IMM" || s.Sessions != 5 {
		t.Errorf("p1 suggestion = %+v, want IMM with 5", s)
	}
	if s := got[rig.p2].SuggestedTeam; s == nil || s.Key != "IMM" {
		t.Errorf("p2 suggestion = %+v, want IMM (tie broken by key)", s)
	}
	if !got[rig.p1].CanLink || got[rig.p2].CanLink {
		t.Errorf("can_link p1=%v p2=%v, want true and false (the authorizer refuses p2)", got[rig.p1].CanLink, got[rig.p2].CanLink)
	}
	// Once IMM is linked it is no longer suggested; the next team is.
	if code, res := rig.bulk(t, map[string][]string{rig.p1: {"t-imm"}}); code != http.StatusOK || res[rig.p1].Status != "linked" {
		t.Fatalf("link = %d %+v", code, res)
	}
	got = rig.projects(t)
	if l := got[rig.p1].Links; len(l) != 1 || l[0].TeamID != "t-imm" || l[0].Key != "IMM" {
		t.Errorf("links = %+v", l)
	}
	if s := got[rig.p1].SuggestedTeam; s == nil || s.Key != "OPS" {
		t.Errorf("p1 suggestion after linking = %+v, want OPS", s)
	}
}

func TestLinearBulkLinkPartialResultsAndAudit(t *testing.T) {
	t.Parallel()
	rig := newTeamsRig(t)
	rig.asAdmin(t)
	rig.linker.denied["t-ops"] = true
	rig.api.WithAuthorizer(CasbinAuthorizer{Enforcer: rig.e, Personal: db.NoPersonalDomains{}})
	other := "not-a-uuid"
	code, res := rig.bulk(t, map[string][]string{
		rig.p1:     {"t-imm", "t-imm"},
		rig.p2:     {"t-imm", "t-ops"}, // t-ops is refused by Allowed: nothing of p2 is linked
		rig.pOther: {"t-imm"},          // another organization's project
		other:      {"t-imm"},
	})
	if code != http.StatusOK {
		t.Fatalf("bulk = %d", code)
	}
	if r := res[rig.p1]; r.Status != "linked" || len(r.Linked) != 1 || r.Linked[0] != "t-imm" {
		t.Errorf("p1 = %+v", r)
	}
	if r := res[rig.p2]; r.Status != "refused" || r.Code != http.StatusUnprocessableEntity || len(r.Linked) != 0 {
		t.Errorf("p2 = %+v, want refused and unchanged", r)
	}
	if r := res[rig.pOther]; r.Status != "refused" || r.Code != http.StatusNotFound {
		t.Errorf("another organization's project = %+v, want 404", r)
	}
	if r := res[other]; r.Status != "refused" || r.Code != http.StatusNotFound {
		t.Errorf("bad id = %+v, want 404", r)
	}
	if len(rig.store.links) != 1 || uuidString(rig.store.links[0].ProjectID) != rig.p1 || rig.store.links[0].ResourceExternalID != "IMM" {
		t.Fatalf("links = %+v, want only p1's IMM", rig.store.links)
	}
	// One audit row per new link, like the single route writes.
	if a := rig.store.audit; len(a) != 1 || a[0].Kind != "integration" || a[0].Action != "set" || a[0].Actor != testSub || a[0].Subject != "linear link team:t-imm" {
		t.Fatalf("audit = %+v", a)
	}
	// Again: already linked is unchanged, not an error, and writes nothing.
	_, res = rig.bulk(t, map[string][]string{rig.p1: {"t-imm"}})
	if r := res[rig.p1]; r.Status != "unchanged" || len(r.Already) != 1 {
		t.Errorf("repeat = %+v", r)
	}
	if len(rig.store.audit) != 1 {
		t.Error("an unchanged project wrote an audit row")
	}
}

func TestLinearBulkLinkRefusesWithoutProjectPermission(t *testing.T) {
	t.Parallel()
	rig := newTeamsRig(t)
	rig.asAdmin(t) // organization read, manager of p1 only
	_, res := rig.bulk(t, map[string][]string{rig.p1: {"t-imm"}, rig.p2: {"t-imm"}})
	if r := res[rig.p2]; r.Status != "refused" || r.Code != http.StatusForbidden {
		t.Errorf("p2 = %+v, want 403", r)
	}
	if r := res[rig.p1]; r.Status != "linked" {
		t.Errorf("p1 = %+v", r)
	}
	for _, l := range rig.store.links {
		if uuidString(l.ProjectID) == rig.p2 {
			t.Error("linked a project the caller may not link in")
		}
	}
}

func TestLinearBulkLinkAuditFailureRollsBackTheProject(t *testing.T) {
	t.Parallel()
	rig := newTeamsRig(t)
	rig.asAdmin(t)
	rig.store.failAudit = true
	_, res := rig.bulk(t, map[string][]string{rig.p1: {"t-imm", "t-ops"}})
	if r := res[rig.p1]; r.Status != "failed" || r.Code != http.StatusInternalServerError || len(r.Linked) != 0 {
		t.Errorf("p1 = %+v, want failed", r)
	}
	if len(rig.store.links) != 0 {
		t.Errorf("links = %+v, want none: all or nothing", rig.store.links)
	}
}

func TestLinearBulkLinkConfirmsEachTeamOncePerRequest(t *testing.T) {
	t.Parallel()
	rig := newTeamsRig(t)
	rig.asAdmin(t)
	rig.api.WithAuthorizer(CasbinAuthorizer{Enforcer: rig.e, Personal: db.NoPersonalDomains{}})
	rig.bulk(t, map[string][]string{rig.p1: {"t-imm"}, rig.p2: {"t-imm"}})
	if rig.linker.allowed != 1 || len(rig.store.links) != 2 {
		t.Errorf("Allowed asked %d times, links %d; want 1 and 2", rig.linker.allowed, len(rig.store.links))
	}
}

func TestLinearBulkLinkBodyLimits(t *testing.T) {
	t.Parallel()
	rig := newTeamsRig(t)
	rig.asAdmin(t)
	if rec := rig.do(http.MethodPut, OrganizationLinearProjectsPath, `{}`); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("empty body = %d, want 422", rec.Code)
	}
}
