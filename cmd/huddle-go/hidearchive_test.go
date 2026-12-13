package main

import (
	"testing"

	"github.com/andrewmyhre/go-web-base/core/app"
	"github.com/andrewmyhre/huddle/db"
	"github.com/andrewmyhre/huddle/roles"
	"github.com/andrewmyhre/huddle/server"
)

// TestSessionHideArchiveRoutePermissions pins who may hide and archive a
// session (IMM-3326): every member of the project may hide one for themselves
// (the permission that reads it), and only a Project Manager and above, who
// hold AgentConversations: Delete, may archive or unarchive one for everybody.
// Delete itself stays. The /sessions twins carry the same permissions.
func TestSessionHideArchiveRoutePermissions(t *testing.T) {
	const proj = "a1000000-0000-4000-8000-0000000000a1"
	e, err := db.NewMemoryEnforcer()
	if err != nil {
		t.Fatal(err)
	}
	authz := server.CasbinAuthorizer{Enforcer: e, Personal: db.NoPersonalDomains{}}
	for _, b := range []struct{ sub, role string }{{"contributor", roles.Contributor}, {"pm", roles.ProjectManager}} {
		if _, err := e.AddGroupingPolicy(b.sub, b.role, proj); err != nil {
			t.Fatal(err)
		}
	}
	router, err := newRouter(specDeps(app.Deps{Sessions: specOnlyStore{}}))
	if err != nil {
		t.Fatal(err)
	}
	routes := map[string]server.RouteInfo{}
	for _, r := range router.Routes() {
		routes[r.OperationID] = r
	}
	// operation id -> the verb of AgentConversations it needs, and who holds it.
	want := map[string]struct {
		verb        server.Verb
		contributor bool
	}{
		"hide-conversation": {server.Read, true}, "unhide-conversation": {server.Read, true},
		"hide-session": {server.Read, true}, "unhide-session": {server.Read, true},
		"archive-conversation": {server.Delete, false}, "unarchive-conversation": {server.Delete, false},
		"archive-session": {server.Delete, false}, "unarchive-session": {server.Delete, false},
		"delete-conversation": {server.Delete, false}, "delete-session": {server.Delete, false},
	}
	for id, w := range want {
		r, ok := routes[id]
		if !ok {
			t.Errorf("no route %s", id)
			continue
		}
		if r.Permission.Resource != server.AgentConversations || r.Permission.Verb != w.verb {
			t.Errorf("%s needs %s: %s, want AgentConversations: %s", id, r.Permission.Resource, r.Permission.Verb, w.verb)
		}
		for sub, may := range map[string]bool{"contributor": w.contributor, "pm": true} {
			got, err := authz.Authorize(sub, db.Scope{Project: proj}, string(r.Permission.Resource), string(r.Permission.Verb))
			if err != nil {
				t.Fatal(err)
			}
			if got != may {
				t.Errorf("%s may call %s = %v, want %v", sub, id, got, may)
			}
		}
	}
}
