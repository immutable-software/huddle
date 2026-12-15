package server

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/integrations"
	"github.com/andrewmyhre/huddle/integrations/github"
)

// Linking an organization to an installation of the App that already exists
// (IMM-3417, epic IMM-3413). GitHub allows one installation of an App per
// account, so a second Huddle organization can never install the App on an
// account that already has it: it links to that installation instead. The
// proof of access is the same as the install flow's: GitHub's answer to the
// person's own user token. An installation id from a URL is never trusted.
//
//  1. Start (POST .../integrations/github/link with no body): an organization
//     admin (OrganizationIntegrations: Patch) gets GitHub's OAuth authorize
//     URL with a one-time state of purpose link and no redirect_uri, so GitHub
//     uses the App's registered callback URL (the Setup URL).
//  2. Setup (the App's Setup URL, shared with the install flow): the state is
//     consumed as for an install, and its stored purpose sends it here. The
//     code is exchanged for the user's token, GET /user/installations is read
//     with it, and only this App's installations (app_id) are kept. None is
//     ?github=no_installations; no code (the person declined) is
//     ?github=link_declined. One is bound at once (bindInstallation, as the
//     install flow binds) and is ?github=linked. Several are stored on the
//     consumed state row as candidates (id, login, type) for 10 minutes, never
//     the token, and the person is sent to ?github=choose.
//  3. Choose (POST .../integrations/github/link {installation_id}): the id
//     must be one of the caller's stored candidates for this organization
//     (otherwise 403); the candidates are claimed in one statement, so only
//     one of two concurrent choices binds, then it is bound by bindInstallation. GET .../integrations/github/link lists them for the page.

// GitHubLinkCandidate is an installation a link may choose from.
type GitHubLinkCandidate struct {
	InstallationID int64  `json:"installation_id" doc:"GitHub's installation id, as GitHub listed it for the caller's own token."`
	AccountLogin   string `json:"account_login" doc:"The GitHub account the App is installed on."`
	AccountType    string `json:"account_type" doc:"User or Organization; empty when GitHub did not say."`
}

// storedCandidate is one element of integration_install_states.candidates.
type storedCandidate struct {
	ID    int64  `json:"id"`
	Login string `json:"login"`
	Type  string `json:"type"`
}

// GitHubLinkInput names the organization and, to choose, the installation.
type GitHubLinkInput struct {
	OrgID string            `path:"orgID" doc:"The organization's id or its slug."`
	Body  *GitHubLinkChoice `required:"false"`
}

// GitHubLinkChoice is the installation a link binds.
type GitHubLinkChoice struct {
	InstallationID int64 `json:"installation_id" minimum:"1" doc:"The installation to bind: one of the candidates GET .../github/link lists for the caller. Any other id is 403."`
}

// GitHubLinkOutput is the answer of Link: url and expires_at when starting,
// installation when choosing.
type GitHubLinkOutput struct {
	Body struct {
		URL          string               `json:"url,omitempty" required:"false" doc:"Starting (no body): where to send the browser, GitHub's OAuth authorize page for the Huddle App, carrying a one-time state."`
		ExpiresAt    *time.Time           `json:"expires_at,omitempty" required:"false" doc:"Starting: the state works once, until this time (10 minutes)."`
		Installation *GitHubLinkCandidate `json:"installation,omitempty" required:"false" doc:"Choosing: the installation now bound to the organization."`
	}
}

// GitHubLinkCandidatesInput names the organization.
type GitHubLinkCandidatesInput struct {
	OrgID string `path:"orgID" doc:"The organization's id or its slug."`
}

// GitHubLinkCandidatesOutput lists the caller's candidates.
type GitHubLinkCandidatesOutput struct {
	Body struct {
		Candidates []GitHubLinkCandidate `json:"candidates" doc:"The installations of the Huddle App the caller's GitHub token listed in their latest link of this organization, while they last (10 minutes). Empty when there are none."`
		ExpiresAt  *time.Time            `json:"expires_at,omitempty" required:"false" doc:"When the candidates expire; absent when there are none."`
	}
}

// Link is POST /api/v1/orgs/{orgID}/integrations/github/link: with no body it
// starts a link, with {installation_id} it binds one of the stored
// candidates.
func (a *GitHubInstallAPI) Link(ctx context.Context, in *GitHubLinkInput) (*GitHubLinkOutput, error) {
	s, ok := SessionFromContext(ctx)
	if !ok {
		return nil, huma.Error403Forbidden("only a signed-in user can link a GitHub installation")
	}
	org, err := routeOrganization(ctx, in.OrgID)
	if err != nil {
		return nil, err
	}
	app, ok := a.app.App()
	if !ok {
		return nil, huma.Error409Conflict("the GitHub App is not configured on this server; the operator must set it up first (docs/integrations.md)")
	}
	if !app.OAuthConfigured() {
		return nil, huma.Error409Conflict("the GitHub App's OAuth client_id and client_secret are not configured on this server; linking needs them (docs/integrations.md)")
	}
	if in.Body != nil {
		return a.choose(ctx, app, s.UserID, org, in.Body.InstallationID)
	}
	state, exp, err := a.newState(ctx, org, s.UserID, installPurposeLink)
	if err != nil {
		return nil, err
	}
	// No redirect_uri: GitHub then uses the App's registered callback URL,
	// which is the Setup URL (as the install flow relies on), so a public
	// address that differs from the registered host cannot cause a mismatch.
	out := &GitHubLinkOutput{}
	out.Body.URL = app.AuthorizeURL(state)
	out.Body.ExpiresAt = &exp
	return out, nil
}

// LinkCandidates is GET /api/v1/orgs/{orgID}/integrations/github/link.
func (a *GitHubInstallAPI) LinkCandidates(ctx context.Context, in *GitHubLinkCandidatesInput) (*GitHubLinkCandidatesOutput, error) {
	s, ok := SessionFromContext(ctx)
	if !ok {
		return nil, huma.Error403Forbidden("only a signed-in user can link a GitHub installation")
	}
	org, err := routeOrganization(ctx, in.OrgID)
	if err != nil {
		return nil, err
	}
	out := &GitHubLinkCandidatesOutput{}
	out.Body.Candidates = []GitHubLinkCandidate{}
	list, exp, err := a.candidates(ctx, s.UserID, org)
	if err != nil {
		return nil, err
	}
	for _, c := range list {
		out.Body.Candidates = append(out.Body.Candidates, GitHubLinkCandidate{InstallationID: c.ID, AccountLogin: c.Login, AccountType: c.Type})
	}
	if len(list) > 0 {
		out.Body.ExpiresAt = &exp
	}
	return out, nil
}

// candidates are the caller's newest unexpired link candidates in org and
// their expiry.
func (a *GitHubInstallAPI) candidates(ctx context.Context, user string, org pgtype.UUID) ([]storedCandidate, time.Time, error) {
	row, err := a.q.GetIntegrationInstallCandidates(ctx, sqlc.GetIntegrationInstallCandidatesParams{OrganizationID: org, UserID: user,
		Kind: integrations.KindGitHub, Now: pgtype.Timestamptz{Time: a.now(), Valid: true}})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, time.Time{}, nil
	} else if err != nil {
		return nil, time.Time{}, a.internal(ctx, "read link candidates", err)
	}
	var list []storedCandidate
	if err := json.Unmarshal(row.Candidates, &list); err != nil {
		return nil, time.Time{}, a.internal(ctx, "read link candidates", err)
	}
	return list, row.CandidatesExpiresAt.Time, nil
}

// choose binds id when it is one of the caller's stored candidates. The
// candidates are claimed (cleared) in one statement before the bind, so of
// two concurrent choices only one binds; an id that is not a candidate claims
// nothing. When the bind fails on GitHub's side the candidates are put back.
func (a *GitHubInstallAPI) choose(ctx context.Context, app github.AppConfig, user string, org pgtype.UUID, id int64) (*GitHubLinkOutput, error) {
	claimed, err := a.q.ClaimIntegrationInstallCandidate(ctx, sqlc.ClaimIntegrationInstallCandidateParams{OrganizationID: org, UserID: user,
		Kind: integrations.KindGitHub, Now: pgtype.Timestamptz{Time: a.now(), Valid: true}, InstallationID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		a.log.Info("github link: chosen installation is not a candidate", zap.String("organization", uuidString(org)), zap.Int64("installation", id))
		return nil, huma.Error403Forbidden("that installation is not one GitHub listed for you in this organization's link, or the list expired or was already used; start the link again from the organization's Integrations page")
	} else if err != nil {
		return nil, a.internal(ctx, "claim a link candidate", err)
	}
	var list []storedCandidate
	if err := json.Unmarshal(claimed.Candidates, &list); err != nil {
		return nil, a.internal(ctx, "read link candidates", err)
	}
	var picked *storedCandidate
	for i := range list {
		if list[i].ID == id {
			picked = &list[i]
			break
		}
	}
	if picked == nil {
		// The statement matched on this id, so this is a broken row.
		return nil, a.internal(ctx, "read link candidates", errors.New("claimed candidates do not hold the id"))
	}
	code, err := a.bindInstallation(ctx, github.NewClient(app, a.hc), user, org, id)
	if err == nil && code != GitHubInstalled {
		// Nothing was bound: the person may try again (or another one) while
		// the list lasts.
		if _, rerr := a.q.RestoreIntegrationInstallCandidates(ctx, sqlc.RestoreIntegrationInstallCandidatesParams{StateHash: claimed.StateHash,
			Candidates: claimed.Candidates, CandidatesExpiresAt: claimed.CandidatesExpiresAt}); rerr != nil {
			a.log.Warn("restore link candidates failed", zap.Error(rerr))
		}
	}
	if err != nil {
		return nil, err
	}
	switch code {
	case GitHubInstalled:
	case GitHubUnavailable:
		return nil, huma.Error502BadGateway("GitHub could not be reached; try again")
	case GitHubSuspended:
		return nil, huma.Error409Conflict("that installation is suspended on GitHub")
	default:
		return nil, huma.Error409Conflict("GitHub no longer reports that installation for the Huddle App")
	}
	out := &GitHubLinkOutput{}
	out.Body.Installation = &GitHubLinkCandidate{InstallationID: picked.ID, AccountLogin: picked.Login, AccountType: picked.Type}
	return out, nil
}

// finishLink is the Setup URL for a state of purpose link, after the state
// and the admin are known good. Only installations GitHub lists for the
// person's own token, for this App, are ever bound or stored. It returns the
// ?github= code; an error is a failure of Huddle's own store.
func (a *GitHubInstallAPI) finishLink(ctx context.Context, app github.AppConfig, user string, org pgtype.UUID, stateHash []byte, code string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, githubInstallTimeout)
	defer cancel()
	if code == "" {
		// The person declined on GitHub's authorize page (GitHub sends
		// error=access_denied and no code): nothing to check or bind.
		return GitHubLinkDeclined, nil
	}
	client := github.NewClient(app, a.hc)
	list, fail := a.userAppInstallations(cctx, client, app, code)
	if fail != "" {
		return fail, nil
	}
	switch len(list) {
	case 0:
		return GitHubNoInstallations, nil
	case 1:
		got, err := a.bindInstallation(ctx, client, user, org, list[0].ID)
		if got == GitHubInstalled {
			got = GitHubLinked
		}
		return got, err
	}
	stored := make([]storedCandidate, 0, len(list))
	for _, inst := range list {
		stored = append(stored, storedCandidate{ID: inst.ID, Login: inst.AccountLogin, Type: githubAccountType(inst.AccountType)})
	}
	raw, err := json.Marshal(stored)
	if err != nil {
		return "", a.internal(ctx, "store link candidates", err)
	}
	n, err := a.q.SetIntegrationInstallCandidates(ctx, sqlc.SetIntegrationInstallCandidatesParams{StateHash: stateHash, Candidates: raw,
		CandidatesExpiresAt: pgtype.Timestamptz{Time: a.now().Add(GitHubInstallStateTTL), Valid: true}})
	if err != nil || n != 1 {
		if err == nil {
			err = errors.New("the link's state row is gone")
		}
		return "", a.internal(ctx, "store link candidates", err)
	}
	return GitHubChoose, nil
}
