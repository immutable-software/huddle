package main

import (
	"net/http"
	"testing"

	"github.com/andrewmyhre/huddle/server"
)

// TestOrganizationSecretRoutesPermissions: the organization secret routes
// (IMM-3572) are registered at their paths: names for OrganizationSecrets:
// Read, set for Create (the handler adds Patch for a replace) and delete for
// Delete, all in the organization. The behaviour is tested in
// server/organizationsecrets_test.go with these same permissions.
func TestOrganizationSecretRoutesPermissions(t *testing.T) {
	router, err := newRouter(deps{sessions: sessionsOf{}, authorizer: grantsOnly{}, organizationSecrets: server.NewOrganizationSecretAPI(nil, nil, nil, nil)})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]server.RouteInfo{}
	for _, r := range router.Routes() {
		got[r.OperationID] = r
	}
	in := func(v server.Verb) server.Permission {
		return server.InOrganization(server.Permission{Resource: server.OrganizationSecrets, Verb: v})
	}
	for _, w := range []struct {
		method, path, id string
		perm             server.Permission
	}{
		{http.MethodGet, server.OrganizationSecretsPath, "list-organization-secrets", in(server.Read)},
		{http.MethodPut, server.OrganizationSecretPath, "set-organization-secret", in(server.Create)},
		{http.MethodDelete, server.OrganizationSecretPath, "delete-organization-secret", in(server.Delete)},
	} {
		r, ok := got[w.id]
		if !ok {
			t.Errorf("route %s is not registered", w.id)
			continue
		}
		if r.Method != w.method || r.Path != w.path || r.Permission != w.perm {
			t.Errorf("route %s = %+v, want %s %s %v", w.id, r, w.method, w.path, w.perm)
		}
	}
	// No route returns a value: nothing but the three above, and none a GET of one name.
	for id, r := range got {
		if r.Path == server.OrganizationSecretPath && r.Method == http.MethodGet {
			t.Errorf("route %s reads one organization secret", id)
		}
	}
}
