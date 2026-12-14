package main

import (
	"net/http"

	"github.com/andrewmyhre/huddle/server"
)

// registerLinearInstall registers the two routes of the Linear OAuth install
// (IMM-3368, docs/design/linear-integration.md). Start needs
// OrganizationIntegrations: Patch in the organization, as the GitHub install.
// The callback is the OAuth app's redirect URI: Linear sends the admin's
// browser to it, so it only needs a signed-in session (Authenticated); the
// handler then requires the one-time state it issued to that same user and
// re-checks the admin permission before it stores anything.
func registerLinearInstall(router *server.Router, a *server.LinearInstallAPI) error {
	if err := server.Register(router, server.Operation{
		OperationID: "start-linear-install", Method: http.MethodPost, Path: server.LinearInstallPath,
		Summary:     "Start connecting an organization to its Linear workspace",
		Description: "Returns Linear's authorize URL for the deployment's OAuth app (actor=app, scope read) carrying a one-time state bound to this organization and caller (10 minutes, single use). 409 while the operator has not configured the Linear OAuth app or the deployment has no https public address. Needs OrganizationIntegrations: Patch in the organization (an Organization Admin or Owner). Every token (project, organization and install) is refused.",
		Permission:  organizationIntegrationsPatch, Tags: []string{"organization-integrations"},
	}, a.Start); err != nil {
		return err
	}
	return server.Register(router, server.Operation{
		OperationID: "linear-install-callback", Method: http.MethodGet, Path: server.LinearCallbackPath,
		Summary:     "Finish connecting Linear (the OAuth app's redirect URI)",
		Description: "Linear sends the admin's browser here with code and the state Start issued. The state must be unused, unexpired and issued to the signed-in caller (otherwise 400), and the caller must still hold OrganizationIntegrations: Patch in that organization (otherwise 403). The code is exchanged at Linear's fixed token endpoint, the workspace is read with one GraphQL call, the grant is sealed into the organization's linear row and the workspace id, URL key and name are written; a workspace another organization holds is refused. Answers 303 to the organization's Integrations page with ?linear=<code> (installed, denied, linear_refused, linear_unavailable, workspace_invalid, workspace_claimed).",
		Permission:  server.Authenticated, Tags: []string{"organization-integrations"},
	}, a.Callback)
}
