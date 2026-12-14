package linear

import (
	"context"
	"errors"

	"github.com/andrewmyhre/huddle/integrations"
)

// Team association (IMM-3369, docs/design/linear-integration.md section 2). The
// Linear kind is a Linker: the resources a project may link are the teams of
// the workspace the organization connected, listed with the organization's own
// access token. A link is a project_integration_links row (resource_kind
// "team"). The resource id is the team id, the label is "KEY Name", and the
// team key travels as Resource.ExternalID so the link holds both. Only teams a
// project has linked are matched by issue key (owner decision, IMM-3362).

// ResourceTeam is the resource kind of a linked team.
const ResourceTeam = "team"

var _ integrations.Linker = (*Linear)(nil)

// Errors a TokenSource answers.
var (
	// ErrNotConnected: the organization has no usable Linear grant.
	ErrNotConnected = errors.New("linear is not connected for this organization")
	// ErrReconnect: Linear refused the stored grant; an admin must connect
	// Linear again.
	ErrReconnect = errors.New("linear refused the stored grant; connect Linear again")
)

// TokenSource hands out an organization's current access token, refreshing it
// when needed (server.LinearTokens, IMM-3368). The organization is the text id
// the server put in integrations.Config.OrganizationID.
type TokenSource interface {
	AccessToken(ctx context.Context, org string) (string, error)
	MarkNeedsReconnect(ctx context.Context, org string) error
}

// SetTokens gives the kind its token source. Without one every link call is
// refused as not connected.
func (l *Linear) SetTokens(ts TokenSource) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.tokens = ts
}

// teamsFor lists the connected workspace's teams. It refuses, with a reason a
// manager can read, an organization that is not connected or needs to
// reconnect, and one whose token belongs to a different workspace than the one
// stored (the workspace id is bound by the OAuth callback).
func (l *Linear) teamsFor(ctx context.Context, h integrations.Host, cfg integrations.Config) ([]Team, error) {
	if re, _ := cfg.Public["needs_reconnect"].(bool); re {
		return nil, integrations.Refusal("Linear refused the stored grant; an organization admin must connect Linear again before teams can be linked")
	}
	want, _ := cfg.Public["workspace_id"].(string)
	if want == "" {
		return nil, integrations.Refusal("Linear is not connected to a workspace yet; an organization admin must connect Linear first")
	}
	l.mu.RLock()
	ts := l.tokens
	l.mu.RUnlock()
	app, ok := l.App()
	if ts == nil || !ok || cfg.OrganizationID == "" {
		return nil, integrations.Refusal("Linear is not configured for this deployment")
	}
	tok, err := ts.AccessToken(ctx, cfg.OrganizationID)
	switch {
	case errors.Is(err, ErrReconnect):
		return nil, integrations.Refusal("Linear refused the stored grant; an organization admin must connect Linear again before teams can be linked")
	case errors.Is(err, ErrNotConnected):
		return nil, integrations.Refusal("Linear is not connected to a workspace yet; an organization admin must connect Linear first")
	case err != nil:
		return nil, errors.New("linear: could not get an access token")
	}
	ws, teams, err := NewClient(app, h.HTTP()).Teams(ctx, tok)
	if errors.Is(err, ErrRefused) {
		_ = ts.MarkNeedsReconnect(ctx, cfg.OrganizationID)
		return nil, integrations.Refusal("Linear refused the stored grant; an organization admin must connect Linear again before teams can be linked")
	}
	if err != nil {
		return nil, err
	}
	if ws != want {
		return nil, integrations.Refusal("the Linear grant is for a different workspace than the one connected; connect Linear again")
	}
	return teams, nil
}

// Candidates lists the connected workspace's teams. The user is not consulted:
// the grant, not the person, is what Linear gives, and the route already
// requires the project manager's permission.
func (l *Linear) Candidates(ctx context.Context, h integrations.Host, cfg integrations.Config, _ string) ([]integrations.Resource, error) {
	teams, err := l.teamsFor(ctx, h, cfg)
	if err != nil {
		return nil, err
	}
	out := make([]integrations.Resource, 0, len(teams))
	for _, t := range teams {
		out = append(out, teamResource(t))
	}
	return out, nil
}

func teamResource(t Team) integrations.Resource {
	return integrations.Resource{
		Kind: ResourceTeam, ID: t.ID, Label: t.Key + " " + t.Name, ExternalID: t.Key,
		Attrs: map[string]string{"key": t.Key, "name": t.Name},
	}
}

// Allowed re-verifies, at link time and against Linear, that the offered team
// is a team of the organization's connected workspace, and that the key
// matches the id, so a client's list is never trusted.
func (l *Linear) Allowed(ctx context.Context, h integrations.Host, cfg integrations.Config, r integrations.Resource) error {
	if r.Kind != ResourceTeam {
		return errors.New("linear: only teams can be linked")
	}
	if !teamIDRe.MatchString(r.ID) || !teamKeyRe.MatchString(r.ExternalID) {
		return errors.New("linear: not a team")
	}
	teams, err := l.teamsFor(ctx, h, cfg)
	if err != nil {
		return err
	}
	for _, t := range teams {
		if t.ID == r.ID {
			if t.Key != r.ExternalID {
				return errors.New("linear: the team is not the one that was listed")
			}
			return nil
		}
	}
	return errors.New("linear: the team is not in the connected workspace")
}
