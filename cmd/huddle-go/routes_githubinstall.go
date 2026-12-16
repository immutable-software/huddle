package main

import (
	"net/http"

	"github.com/andrewmyhre/huddle/server"
)

// registerGitHubInstall registers the routes of the GitHub App install flow
// (IMM-2981, ADR 0004 section 8.1) and of the link to an existing
// installation (IMM-3417), which comes back through the same Setup URL. Start needs OrganizationIntegrations:
// Patch in the organization, the permission that installs an integration.
// Setup is the App's Setup URL: GitHub sends the admin's browser to it, so it
// only needs a signed-in session (Authenticated); the handler then requires
// the one-time state it issued to that same user and re-checks the admin
// permission before it binds anything.
func registerGitHubInstall(router *server.Router, a *server.GitHubInstallAPI) error {
	if err := server.Register(router, server.Operation{
		OperationID: "start-github-install", Method: http.MethodPost, Path: server.GitHubInstallPath,
		Summary:     "Start installing the Huddle GitHub App for an organization",
		Description: "Returns the App's install URL on github.com carrying a one-time state bound to this organization and caller (10 minutes, single use). 409 while the operator has not configured the App. Needs OrganizationIntegrations: Patch in the organization (an Organization Admin or Owner). Every token (project, organization and install) is refused.",
		Permission:  organizationIntegrationsPatch, Tags: []string{"organization-integrations"},
	}, a.Start); err != nil {
		return err
	}
	if err := server.Register(router, server.Operation{
		OperationID: "github-link", Method: http.MethodPost, Path: server.GitHubLinkPath,
		Summary:     "Link the organization to an existing installation of the Huddle GitHub App",
		Description: "With no body, starts a link (IMM-3417): returns GitHub's OAuth authorize URL for the App, carrying a one-time state bound to this organization and caller (10 minutes, single use) and no redirect_uri (GitHub uses the App's registered callback URL, the Setup URL). GitHub sends the browser back to the Setup URL, which lists the caller's installations of the App with their own GitHub token: one is bound at once (?github=linked), several are kept for 10 minutes as candidates (?github=choose), none is ?github=no_installations, and declining on GitHub (no code) is ?github=link_declined. With {installation_id}, claims the caller's stored candidates in one statement (so of two concurrent choices only one binds) and binds that one beside any installations the organization already holds; a choice GitHub then refuses puts the candidates back; an id that is not a candidate is 403, an installation GitHub no longer reports or that is suspended is 409, GitHub unreachable is 502. 409 while the operator has not configured the App or its OAuth client. Needs OrganizationIntegrations: Patch in the organization. Every token (project, organization and install) is refused.",
		Permission:  organizationIntegrationsPatch, Tags: []string{"organization-integrations"},
	}, a.Link); err != nil {
		return err
	}
	if err := server.Register(router, server.Operation{
		OperationID: "list-github-link-candidates", Method: http.MethodGet, Path: server.GitHubLinkPath,
		Summary:     "List the installations a GitHub link may choose from",
		Description: "The installations of the Huddle App that the caller's own GitHub token listed in their latest link of this organization (IMM-3417), while they last (10 minutes after GitHub sent them back with ?github=choose). Only the caller's own candidates; empty when there are none. Needs OrganizationIntegrations: Patch in the organization.",
		Permission:  organizationIntegrationsPatch, Tags: []string{"organization-integrations"},
	}, a.LinkCandidates); err != nil {
		return err
	}
	return server.Register(router, server.Operation{
		OperationID: "github-install-setup", Method: http.MethodGet, Path: server.GitHubSetupPath,
		Summary:     "Finish installing the Huddle GitHub App (the App's Setup URL)",
		Description: "GitHub sends the admin's browser here after the install, with installation_id, setup_action and the state Start issued. The state must be unused, unexpired and issued to the signed-in caller (otherwise 400), and the caller must still hold OrganizationIntegrations: Patch in that organization (otherwise 403). The installation id is never trusted: the caller's own GitHub token (from the OAuth code) must list it among their installations for this App, then it is looked up with the App's own credentials and bound to the organization beside any installations it already holds (an organization may hold several, and several organizations may hold one). A state issued by a link (POST .../github/link) never reads installation_id: the caller's installations of the App are listed with their own token instead (see github-link). Answers 303 to the organization's Integrations page with ?github=<code> (installed, linked, choose, no_installations, link_declined, pending_approval, installation_not_found, installation_suspended, installation_invalid, installation_not_yours, github_unavailable).",
		Permission:  server.Authenticated, Tags: []string{"organization-integrations"},
	}, a.Setup)
}
