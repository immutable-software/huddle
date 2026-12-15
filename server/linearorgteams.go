package server

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/db"
	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/integrations"
	"github.com/andrewmyhre/huddle/integrations/linear"
)

// The organization's Linear team links (IMM-3382, epic IMM-3381): the server
// side of the organization card, so teams are linked to many projects from one
// place instead of one project page at a time.
//
//   - GET .../integrations/linear/teams: the connected workspace's teams.
//   - GET .../integrations/linear/projects: every project of the organization
//     with its team links, a suggested team and whether the caller may link
//     there.
//   - PUT .../integrations/linear/projects: link teams to many projects.
//
// Reading needs OrganizationIntegrations: Read, as the organization's other
// integration reads. Linking is checked per project: the caller must hold the
// permission the single link route needs (ProjectIntegrations: Create in that
// project), so an organization reader cannot link where a project manager
// could not. The teams come from the same Linker as the single route, with the
// same refusals (not connected, needs_reconnect).

// OrganizationLinearTeamsPath and OrganizationLinearProjectsPath are the routes.
const (
	OrganizationLinearTeamsPath    = OrganizationIntegrationsPath + "/linear/teams"
	OrganizationLinearProjectsPath = OrganizationIntegrationsPath + "/linear/projects"

	// maxBulkLinkProjects and maxBulkLinkTeams bound one bulk request.
	maxBulkLinkProjects = 500
	maxBulkLinkTeams    = 100
)

// LinearOrgInput names the organization.
type LinearOrgInput struct {
	OrgID string `path:"orgID" doc:"The organization's id or its slug."`
}

// LinearTeam is a team of the connected Linear workspace.
type LinearTeam struct {
	ID   string `json:"id"`
	Key  string `json:"key" doc:"The team key, the prefix of its issue keys (IMM in IMM-12)."`
	Name string `json:"name"`
}

// LinearTeamsOutput is the answer of the teams route.
type LinearTeamsOutput struct {
	Body struct {
		Teams     []LinearTeam `json:"teams"`
		Truncated bool         `json:"truncated" doc:"True when the listing stopped at its cap, so a team Linear has may be missing."`
	}
}

// LinearProjectTeamLink is a team a project has linked.
type LinearProjectTeamLink struct {
	LinkID string `json:"link_id"`
	TeamID string `json:"team_id"`
	Key    string `json:"key"`
	Label  string `json:"label" doc:"The label stored when the link was made, KEY Name."`
}

// LinearSuggestedTeam is the team a project's sessions point at.
type LinearSuggestedTeam struct {
	TeamID   string `json:"team_id"`
	Key      string `json:"key"`
	Name     string `json:"name"`
	Sessions int64  `json:"sessions" doc:"How many of the project's sessions are on a branch naming an issue of this team."`
}

// LinearOrgProject is a project of the organization on the team links card.
type LinearOrgProject struct {
	ProjectID     string                  `json:"project_id"`
	Slug          string                  `json:"slug"`
	Name          string                  `json:"name"`
	Links         []LinearProjectTeamLink `json:"links"`
	SuggestedTeam *LinearSuggestedTeam    `json:"suggested_team,omitempty" doc:"The not yet linked team whose key is the most frequent issue key prefix among the project's sessions' branches (ties by key). Absent when no session names a team of the workspace."`
	CanLink       bool                    `json:"can_link" doc:"Whether the caller holds ProjectIntegrations: Create in this project, the permission a link needs."`
}

// LinearOrgProjectsOutput is the answer of the projects route.
type LinearOrgProjectsOutput struct {
	Body struct {
		Projects []LinearOrgProject `json:"projects"`
	}
}

// LinearBulkLinkInput is the request of the bulk route.
type LinearBulkLinkInput struct {
	OrgID string `path:"orgID" doc:"The organization's id or its slug."`
	Body  map[string][]string
}

// LinearBulkLinkResult is one project's outcome.
type LinearBulkLinkResult struct {
	ProjectID string   `json:"project_id"`
	Status    string   `json:"status" enum:"linked,unchanged,refused,failed" doc:"linked: every team is linked now. unchanged: they all were already. refused: the project was not changed (see error). failed: the store failed and the project was not changed."`
	Linked    []string `json:"linked" doc:"Team ids linked by this request."`
	Already   []string `json:"already" doc:"Team ids the project had linked before."`
	Error     string   `json:"error,omitempty"`
	Code      int      `json:"code,omitempty" doc:"The HTTP status the single link route would have answered with for the refusal."`
}

// LinearBulkLinkOutput is the answer of the bulk route.
type LinearBulkLinkOutput struct {
	Body struct {
		Results []LinearBulkLinkResult `json:"results" doc:"One per project in the request, ordered by project id."`
	}
}

// linearTarget is the organization's Linear integration and what its Linker
// offers the caller: the teams, as resources.
func (a *ProjectIntegrationsAPI) linearTarget(ctx context.Context, org pgtype.UUID, user string) (*linkTarget, []integrations.Resource, bool, error) {
	t, err := a.orgTarget(ctx, org, integrations.KindLinear)
	if err != nil {
		return nil, nil, false, err
	}
	rs, truncated, err := a.candidates(ctx, t, user)
	if err != nil {
		return nil, nil, false, err
	}
	return t, rs, truncated, nil
}

func (a *ProjectIntegrationsAPI) mayLinkIn(user string, p sqlc.Project) bool {
	if a.authz == nil {
		return false
	}
	scope := db.Scope{Project: uuidString(p.ID), Organization: db.OrganizationDomain(p.OrganizationID)}
	ok, err := a.authz.Authorize(user, scope, string(ProjectIntegrations), string(Create))
	return err == nil && ok
}

func teamOf(r integrations.Resource) LinearTeam {
	return LinearTeam{ID: r.ID, Key: r.ExternalID, Name: r.Attrs["name"]}
}

// LinearTeams is GET /api/v1/orgs/{orgID}/integrations/linear/teams.
func (a *ProjectIntegrationsAPI) LinearTeams(ctx context.Context, in *LinearOrgInput) (*LinearTeamsOutput, error) {
	s, ok := SessionFromContext(ctx)
	if !ok {
		return nil, huma.Error403Forbidden("only a signed-in user can list Linear teams")
	}
	org, err := routeOrganization(ctx, in.OrgID)
	if err != nil {
		return nil, err
	}
	_, rs, truncated, err := a.linearTarget(ctx, org, s.UserID)
	if err != nil {
		return nil, err
	}
	out := &LinearTeamsOutput{}
	out.Body.Truncated = truncated
	out.Body.Teams = make([]LinearTeam, 0, len(rs))
	for _, r := range rs {
		if r.Kind == linear.ResourceTeam {
			out.Body.Teams = append(out.Body.Teams, teamOf(r))
		}
	}
	return out, nil
}

// LinearProjects is GET /api/v1/orgs/{orgID}/integrations/linear/projects.
func (a *ProjectIntegrationsAPI) LinearProjects(ctx context.Context, in *LinearOrgInput) (*LinearOrgProjectsOutput, error) {
	s, ok := SessionFromContext(ctx)
	if !ok {
		return nil, huma.Error403Forbidden("only a signed-in user can list the projects' Linear links")
	}
	org, err := routeOrganization(ctx, in.OrgID)
	if err != nil {
		return nil, err
	}
	_, rs, _, err := a.linearTarget(ctx, org, s.UserID)
	if err != nil {
		return nil, err
	}
	projects, err := a.store.ListOrganizationProjectNames(ctx, org)
	if err != nil {
		return nil, a.internal(ctx, "list the organization's projects", err)
	}
	links, err := a.store.ListOrganizationLinearTeamLinks(ctx, org)
	if err != nil {
		return nil, a.internal(ctx, "list the organization's Linear team links", err)
	}
	counts, err := a.store.CountOrganizationSessionIssuePrefixes(ctx, org)
	if err != nil {
		return nil, a.internal(ctx, "count the sessions' issue key prefixes", err)
	}
	byKey := map[string]LinearTeam{}
	for _, r := range rs {
		if r.Kind == linear.ResourceTeam {
			byKey[strings.ToUpper(r.ExternalID)] = teamOf(r)
		}
	}
	linksOf := map[pgtype.UUID][]LinearProjectTeamLink{}
	for _, l := range links {
		linksOf[l.ProjectID] = append(linksOf[l.ProjectID], LinearProjectTeamLink{LinkID: uuidString(l.ID), TeamID: l.ResourceID, Key: l.ResourceExternalID, Label: l.ResourceLabel})
	}
	countsOf := map[pgtype.UUID][]sqlc.CountOrganizationSessionIssuePrefixesRow{}
	for _, c := range counts {
		countsOf[c.ProjectID] = append(countsOf[c.ProjectID], c)
	}
	out := &LinearOrgProjectsOutput{}
	out.Body.Projects = make([]LinearOrgProject, 0, len(projects))
	for _, p := range projects {
		lp := LinearOrgProject{ProjectID: uuidString(p.ID), Slug: p.Slug, Name: p.Name, Links: linksOf[p.ID]}
		if lp.Links == nil {
			lp.Links = []LinearProjectTeamLink{}
		}
		lp.CanLink = a.mayLinkIn(s.UserID, sqlc.Project{ID: p.ID, OrganizationID: org})
		linked := map[string]bool{}
		for _, l := range lp.Links {
			linked[l.TeamID] = true
		}
		lp.SuggestedTeam = suggestTeam(countsOf[p.ID], byKey, linked)
		out.Body.Projects = append(out.Body.Projects, lp)
	}
	return out, nil
}

// suggestTeam picks, among the key prefixes the project's sessions name that
// are keys of teams of the workspace and not yet linked, the most frequent
// (ties by key, so the answer is stable).
func suggestTeam(counts []sqlc.CountOrganizationSessionIssuePrefixesRow, byKey map[string]LinearTeam, linked map[string]bool) *LinearSuggestedTeam {
	var best *LinearSuggestedTeam
	for _, c := range counts {
		t, ok := byKey[strings.ToUpper(c.Prefix)]
		if !ok || linked[t.ID] {
			continue
		}
		if best == nil || c.Sessions > best.Sessions || (c.Sessions == best.Sessions && t.Key < best.Key) {
			best = &LinearSuggestedTeam{TeamID: t.ID, Key: t.Key, Name: t.Name, Sessions: c.Sessions}
		}
	}
	return best
}

// LinearLinkProjects is PUT /api/v1/orgs/{orgID}/integrations/linear/projects.
// The body maps a project id to the team ids to link there. Each project is
// handled as the single link route would handle each of its teams: the caller
// must hold ProjectIntegrations: Create in it, the team must be one the Linker
// offers and Allowed confirms, and each new link writes the same audit row.
// Links are only added (a team already linked is reported, not an error); the
// delete route removes one. A project is all or nothing: its teams are
// inserted in one transaction, so a refusal or failure leaves it unchanged.
// Other projects in the request are unaffected.
func (a *ProjectIntegrationsAPI) LinearLinkProjects(ctx context.Context, in *LinearBulkLinkInput) (*LinearBulkLinkOutput, error) {
	s, ok := SessionFromContext(ctx)
	if !ok {
		return nil, huma.Error403Forbidden("only a signed-in user can link a team")
	}
	org, err := routeOrganization(ctx, in.OrgID)
	if err != nil {
		return nil, err
	}
	if len(in.Body) == 0 || len(in.Body) > maxBulkLinkProjects {
		return nil, huma.Error422UnprocessableEntity("name between 1 and 500 projects")
	}
	for _, ids := range in.Body {
		if len(ids) > maxBulkLinkTeams {
			return nil, huma.Error422UnprocessableEntity("link at most 100 teams to one project")
		}
	}
	t, rs, _, err := a.linearTarget(ctx, org, s.UserID)
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(in.Body))
	for k := range in.Body {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	// Linker.Allowed is the same for every project, so each team is
	// confirmed once per request.
	type confirmed struct {
		res   *integrations.Resource
		label string
		err   error
	}
	cache := map[string]confirmed{}
	out := &LinearBulkLinkOutput{}
	for _, k := range keys {
		r := a.linkProjectTeams(ctx, s.UserID, org, t, k, in.Body[k], func(id string) (*integrations.Resource, string, error) {
			if c, ok := cache[id]; ok {
				return c.res, c.label, c.err
			}
			res, label, err := a.offered(ctx, t, rs, linear.ResourceTeam, id)
			cache[id] = confirmed{res, label, err}
			return res, label, err
		})
		out.Body.Results = append(out.Body.Results, r)
	}
	return out, nil
}

func refused(r LinearBulkLinkResult, err error) LinearBulkLinkResult {
	r.Status = "refused"
	r.Code = http.StatusUnprocessableEntity
	r.Error = err.Error()
	var se huma.StatusError
	if errors.As(err, &se) {
		r.Code = se.GetStatus()
		if r.Code >= 500 {
			r.Status, r.Error = "failed", "the project integration store failed; try again"
		}
	}
	return r
}

func (a *ProjectIntegrationsAPI) linkProjectTeams(ctx context.Context, user string, org pgtype.UUID, t *linkTarget, rawProject string, teamIDs []string,
	confirm func(string) (*integrations.Resource, string, error)) LinearBulkLinkResult {
	res := LinearBulkLinkResult{ProjectID: rawProject, Linked: []string{}, Already: []string{}}
	project, err := parseUUID(rawProject)
	if err != nil {
		return refused(res, errNoSuchProject())
	}
	res.ProjectID = uuidString(project)
	p, err := a.store.GetProject(ctx, project)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && p.OrganizationID != org) {
		// A project of another organization looks the same as none.
		return refused(res, errNoSuchProject())
	} else if err != nil {
		a.log.Warn("read project failed", zap.String("request_id", RequestIDFromContext(ctx)), zap.Error(err))
		return refused(res, huma.Error500InternalServerError("store"))
	}
	if !a.mayLinkIn(user, p) {
		return refused(res, huma.Error403Forbidden("you may not link teams in this project"))
	}
	existing, err := a.store.ListProjectIntegrationLinks(ctx, project)
	if err != nil {
		a.log.Warn("list the project integration links failed", zap.String("request_id", RequestIDFromContext(ctx)), zap.Error(err))
		return refused(res, huma.Error500InternalServerError("store"))
	}
	have := map[string]bool{}
	for _, l := range existing {
		if l.IntegrationID == t.row.ID && l.ResourceKind == linear.ResourceTeam {
			have[l.ResourceID] = true
		}
	}
	type add struct {
		res   *integrations.Resource
		label string
	}
	var adds []add
	seen := map[string]bool{}
	for _, id := range teamIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		if !validLinkField(id) {
			return refused(res, errIntegration("a team id is required, at most 200 characters, with no control character"))
		}
		if have[id] {
			res.Already = append(res.Already, id)
			continue
		}
		r, label, err := confirm(id)
		if err != nil {
			return refused(res, err)
		}
		adds = append(adds, add{r, label})
	}
	if len(adds) == 0 {
		res.Status = "unchanged"
		return res
	}
	err = a.store.inTx(ctx, func(tx projectIntegrationTx) error {
		if _, err := tx.LockOrganizationForIntegrations(ctx, org); errors.Is(err, pgx.ErrNoRows) {
			return errNoSuchOrganization()
		} else if err != nil {
			return a.internal(ctx, "lock organization", err)
		}
		cur, err := tx.GetOrganizationIntegration(ctx, sqlc.GetOrganizationIntegrationParams{OrganizationID: org, Kind: integrations.KindLinear})
		if errors.Is(err, pgx.ErrNoRows) {
			return huma.Error404NotFound("this project's organization has not installed " + quoteKind(integrations.KindLinear))
		} else if err != nil {
			return a.internal(ctx, "read the organization integration", err)
		}
		if cur.ID != t.row.ID || !cur.Enabled {
			return errIntegration(quoteKind(integrations.KindLinear) + " changed while linking; try again")
		}
		for _, ad := range adds {
			if _, err := a.insertLink(ctx, tx, t, cur.ID, project, user, ad.res, ad.label); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return refused(res, err)
	}
	for _, ad := range adds {
		res.Linked = append(res.Linked, ad.res.ID)
	}
	res.Status = "linked"
	a.log.Info("project integration linked", zap.String("request_id", RequestIDFromContext(ctx)),
		zap.String("project", uuidString(project)), zap.String("kind", integrations.KindLinear), zap.Int("teams", len(adds)), zap.String("by", user))
	return res
}
