package main

import (
	"net/http"

	"github.com/andrewmyhre/huddle/server"
)

// The Test button's routes (IMM-3636): list a server's tools with the form's
// values, without saving. A server being added is authorised like create, a
// stored one like patch, at its tier; the personal tier needs only a sign-in.
// Every token (project, organization and install) is refused on each.
const mcpListNote = " Loads the stored server's tools with its stored credentials (the same client as a real call) and answers the Test result: a count, up to 8 names, a reason and fixed words, never a header value, a token or the remote's own text. The answer is cached for 45 seconds per server (and renewed on an edit or a connect); a switched-off server is not dialled (reason disabled). 429 over 240 listings a minute per user. "

const mcpTestNote = " Lists the server's tools through the same client as a real call (redirects refused, deadlines), saves nothing, and never returns or logs a header value or a token. A failed test is a 200 with ok false and a reason; 422 for a value the rules refuse (a secret header with no value to use), 429 over 12 tests a minute per user. "

// registerMCPTest registers the eight test routes.
func registerMCPTest(router *server.Router, a *server.MCPTestAPI) error {
	for _, err := range []error{
		server.Register(router, server.Operation{
			OperationID: "test-project-mcp-server", Method: http.MethodPost, Path: server.ProjectMCPServersPath + "/test",
			Summary: "Test a project MCP server before saving it", Description: "Needs ProjectMCPServers: Create in the project." + mcpTestNote,
			Tags: []string{"project-mcp-servers"}, Permission: projectMCPCreate,
		}, a.TestProject),
		server.Register(router, server.Operation{
			OperationID: "test-stored-project-mcp-server", Method: http.MethodPost, Path: server.ProjectMCPServerPath + "/test",
			Summary: "Test a project MCP server with the edit form's values", Description: "404 for a server the project does not own. Needs ProjectMCPServers: Patch in the project." + mcpTestNote,
			Tags: []string{"project-mcp-servers"}, Permission: projectMCPPatch,
		}, a.TestProjectServer),
		server.Register(router, server.Operation{
			OperationID: "test-organization-mcp-server", Method: http.MethodPost, Path: server.OrganizationMCPServersPath + "/test",
			Summary: "Test an organization MCP server before saving it", Description: "Needs OrganizationMCPServers: Create in the organization." + mcpTestNote,
			Tags: []string{"organization-mcp-servers"}, Permission: organizationMCPCreate,
		}, a.TestOrganization),
		server.Register(router, server.Operation{
			OperationID: "test-stored-organization-mcp-server", Method: http.MethodPost, Path: server.OrganizationMCPServerPath + "/test",
			Summary: "Test an organization MCP server with the edit form's values", Description: "404 for a server the organization does not own. Needs OrganizationMCPServers: Patch in the organization." + mcpTestNote,
			Tags: []string{"organization-mcp-servers"}, Permission: organizationMCPPatch,
		}, a.TestOrganizationServer),
		server.Register(router, server.Operation{
			OperationID: "test-install-mcp-server", Method: http.MethodPost, Path: server.AdminMCPServersPath + "/test",
			Summary: "Test an install MCP server before saving it", Description: "Global Admin only (InstallMCPServers: Create)." + mcpTestNote,
			Tags: []string{"admin", "install-mcp-servers"}, Permission: installMCPCreate,
		}, a.TestInstall),
		server.Register(router, server.Operation{
			OperationID: "test-stored-install-mcp-server", Method: http.MethodPost, Path: server.AdminMCPServerPath + "/test",
			Summary: "Test an install MCP server with the edit form's values", Description: "404 for a server that is not the installation's. Global Admin only (InstallMCPServers: Patch)." + mcpTestNote,
			Tags: []string{"admin", "install-mcp-servers"}, Permission: installMCPPatch,
		}, a.TestInstallServer),
		server.Register(router, server.Operation{
			OperationID: "test-my-mcp-server", Method: http.MethodPost, Path: server.MeMCPServersPath + "/test",
			Summary: "Test a personal MCP server before saving it", Description: "The signed-in user's own servers only." + mcpTestNote + "An address the policy refuses is a generic 422, as on create.",
			Tags: []string{"personal-mcp-servers"}, Permission: personalMCPOwn,
		}, a.TestPersonal),
		server.Register(router, server.Operation{
			OperationID: "test-stored-my-mcp-server", Method: http.MethodPost, Path: server.MeMCPServerPath + "/test",
			Summary: "Test one of the signed-in user's own MCP servers with the edit form's values", Description: "404 for a server the user does not have." + mcpTestNote,
			Tags: []string{"personal-mcp-servers"}, Permission: personalMCPOwn,
		}, a.TestPersonalServer),
		server.Register(router, server.Operation{
			OperationID: "list-organization-mcp-server-tools", Method: http.MethodGet, Path: server.OrganizationMCPServerPath + "/tools",
			Summary: "List an organization MCP server's tools, for its status", Description: "404 for a server the organization does not own. Needs OrganizationMCPServers: Read in the organization." + mcpListNote,
			Tags: []string{"organization-mcp-servers"}, Permission: organizationMCPRead,
		}, a.ListOrganizationServerTools),
		server.Register(router, server.Operation{
			OperationID: "list-install-mcp-server-tools", Method: http.MethodGet, Path: server.AdminMCPServerPath + "/tools",
			Summary: "List an install MCP server's tools, for its status", Description: "404 for a server that is not the installation's. Global Admin only (InstallMCPServers: Read)." + mcpListNote,
			Tags: []string{"admin", "install-mcp-servers"}, Permission: installMCPRead,
		}, a.ListInstallServerTools),
		server.Register(router, server.Operation{
			OperationID: "list-my-mcp-server-tools", Method: http.MethodGet, Path: server.MeMCPServerPath + "/tools",
			Summary: "List one of the signed-in user's own MCP servers' tools, for its status", Description: "404 for a server the user does not have." + mcpListNote,
			Tags: []string{"personal-mcp-servers"}, Permission: personalMCPOwn,
		}, a.ListPersonalServerTools),
	} {
		if err != nil {
			return err
		}
	}
	return nil
}
