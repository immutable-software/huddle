package main

import (
	"net/http"
	"testing"

	"github.com/andrewmyhre/huddle/server"
)

// TestMCPTestRoutesPermissions (IMM-3636): the Test routes are authorised like
// create (a server being added) and patch (a stored one being edited) at each
// tier, and the personal ones need only a sign-in.
func TestMCPTestRoutesPermissions(t *testing.T) {
	router, err := newRouter(deps{sessions: sessionsOf{}, authorizer: grantsOnly{}, mcpTest: server.NewMCPTestAPI(nil, nil)})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]server.RouteInfo{}
	for _, r := range router.Routes() {
		got[r.OperationID] = r
	}
	proj := func(v server.Verb) server.Permission {
		return server.InProject(server.Permission{Resource: server.ProjectMCPServers, Verb: v})
	}
	org := func(v server.Verb) server.Permission {
		return server.InOrganization(server.Permission{Resource: server.OrganizationMCPServers, Verb: v})
	}
	inst := func(v server.Verb) server.Permission {
		return server.Permission{Resource: server.InstallMCPServers, Verb: v}
	}
	for _, w := range []struct {
		path, id string
		perm     server.Permission
	}{
		{"/api/v1/projects/{projectID}/mcp-servers/test", "test-project-mcp-server", proj(server.Create)},
		{"/api/v1/projects/{projectID}/mcp-servers/{serverID}/test", "test-stored-project-mcp-server", proj(server.Patch)},
		{"/api/v1/orgs/{orgID}/mcp-servers/test", "test-organization-mcp-server", org(server.Create)},
		{"/api/v1/orgs/{orgID}/mcp-servers/{serverID}/test", "test-stored-organization-mcp-server", org(server.Patch)},
		{"/api/v1/admin/mcp-servers/test", "test-install-mcp-server", inst(server.Create)},
		{"/api/v1/admin/mcp-servers/{serverID}/test", "test-stored-install-mcp-server", inst(server.Patch)},
		{"/api/v1/me/mcp-servers/test", "test-my-mcp-server", server.Authenticated},
		{"/api/v1/me/mcp-servers/{serverID}/test", "test-stored-my-mcp-server", server.Authenticated},
	} {
		r, ok := got[w.id]
		if !ok {
			t.Errorf("route %s is not registered", w.id)
			continue
		}
		if r.Method != http.MethodPost || r.Path != w.path || r.Permission != w.perm {
			t.Errorf("route %s = %+v, want POST %s %v", w.id, r, w.path, w.perm)
		}
	}
}

// TestMCPToolsStatusRoutesPermissions (IMM-3684): the stored-server tools
// listings behind a row's status are authorised like read at their tier.
func TestMCPToolsStatusRoutesPermissions(t *testing.T) {
	router, err := newRouter(deps{sessions: sessionsOf{}, authorizer: grantsOnly{}, mcpTest: server.NewMCPTestAPI(nil, nil)})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]server.RouteInfo{}
	for _, r := range router.Routes() {
		got[r.OperationID] = r
	}
	for _, w := range []struct {
		path, id string
		perm     server.Permission
	}{
		{"/api/v1/orgs/{orgID}/mcp-servers/{serverID}/tools", "list-organization-mcp-server-tools", server.InOrganization(server.Permission{Resource: server.OrganizationMCPServers, Verb: server.Read})},
		{"/api/v1/admin/mcp-servers/{serverID}/tools", "list-install-mcp-server-tools", server.Permission{Resource: server.InstallMCPServers, Verb: server.Read}},
		{"/api/v1/me/mcp-servers/{serverID}/tools", "list-my-mcp-server-tools", server.Authenticated},
	} {
		r, ok := got[w.id]
		if !ok {
			t.Errorf("route %s is not registered", w.id)
			continue
		}
		if r.Method != http.MethodGet || r.Path != w.path || r.Permission != w.perm {
			t.Errorf("route %s = %+v, want GET %s %v", w.id, r, w.path, w.perm)
		}
	}
}
