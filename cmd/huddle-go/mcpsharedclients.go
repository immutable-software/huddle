package main

import (
	"net/http"

	"github.com/andrewmyhre/huddle/server"
)

// registerMCPSharedClients registers the install's shared OAuth clients for
// MCP servers (IMM-3671): the global Admin's, under /admin beside the
// install's MCP servers, with the same permissions (InstallMCPServers).
func registerMCPSharedClients(router *server.Router, a *server.MCPOAuthAPI) error {
	tags := []string{"admin", "install-mcp-servers"}
	const secret = " The client secret is sealed and write-only: no route returns it and nothing logs it; it is used only by the server, in a user's sign-in and token refresh."
	for _, err := range []error{
		server.Register(router, server.Operation{
			OperationID: "list-my-mcp-catalogue", Method: http.MethodGet, Path: server.MeMCPCataloguePath,
			Summary:     "List the MCP servers a user can add with a shared sign-in app",
			Description: "The installation's shared sign-in apps as servers to add: id, name and url only, never the app's client id, secret, issuer or scope. A user adds one as their own my_<name> server at that url and connects it with their own account. Any signed-in user; every token (project, organization and install) is refused.",
			Tags:        []string{"personal-mcp-servers"}, Permission: personalMCPOwn,
		}, a.Catalogue),
		server.Register(router, server.Operation{
			OperationID: "list-mcp-shared-oauth-clients", Method: http.MethodGet, Path: server.AdminMCPOAuthClientsPath,
			Summary:     "List the installation's shared MCP sign-in apps",
			Description: "The OAuth clients the global Admin registered once for an MCP server url (for example Google's, for the Gmail MCP server), through which every user's own server at that url signs in with the user's own account. client_secret_set says whether a secret is stored." + secret + " Global Admin only (InstallMCPServers: Read), and an install token holding it.",
			Tags:        tags, Permission: installMCPRead,
		}, a.ListSharedClients),
		server.Register(router, server.Operation{
			OperationID: "create-mcp-shared-oauth-client", Method: http.MethodPost, Path: server.AdminMCPOAuthClientsPath,
			Summary:     "Register a shared MCP sign-in app",
			Description: "Stores a client id and secret registered by hand with an authorization server, for one MCP server url. A user's own server (personal tier only) at that url then connects through it: the user signs in with their own account and stores only their own tokens, never the client. issuer, when set, pins the authorization server: a sign-in whose discovery finds another is refused (422) before the secret is used. scope is asked for when the user names none. For Google, set issuer https://accounts.google.com; offline access and the consent prompt are always asked for, and while the Google app is in Testing only its listed test users (up to 100) can sign in. 422 for a field the rules refuse, 409 for a name or url already used, 503 without a credentials key for a secret." + secret + " Global Admin only (InstallMCPServers: Create).",
			Tags:        tags, Permission: installMCPCreate, DefaultStatus: http.StatusCreated,
		}, a.CreateSharedClient),
		server.Register(router, server.Operation{
			OperationID: "patch-mcp-shared-oauth-client", Method: http.MethodPatch, Path: server.AdminMCPOAuthClientPath,
			Summary:     "Change a shared MCP sign-in app",
			Description: "Absent fields stay. Rotating only the secret or the scope keeps every user's connection: the client id is the same, so their refresh tokens stay valid. A new client_id, server_url or issuer signs every connection made through the app out (their tokens were issued to the old client): those servers become needs_auth with a notice to connect again, and signed_out counts them." + secret + " Global Admin only (InstallMCPServers: Patch).",
			Tags:        tags, Permission: installMCPPatch,
		}, a.PatchSharedClient),
		server.Register(router, server.Operation{
			OperationID: "delete-mcp-shared-oauth-client", Method: http.MethodDelete, Path: server.AdminMCPOAuthClientPath,
			Summary:     "Remove a shared MCP sign-in app",
			Description: "Removes the app and every connection made through it: those servers become needs_auth with a notice, and signed_out counts them. Their tokens are dropped, not revoked at the provider. Global Admin only (InstallMCPServers: Delete).",
			Tags:        tags, Permission: installMCPDelete,
		}, a.DeleteSharedClient),
	} {
		if err != nil {
			return err
		}
	}
	return nil
}
