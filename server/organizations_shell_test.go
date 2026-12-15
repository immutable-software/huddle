package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/andrewmyhre/huddle/db"
)

// TestShellUserDelegatesShellUserBindings (IMM-3402): a Shell User in a
// project, who holds no RoleBindings: Create / Delete, may bind and unbind
// Shell User in that project through the bindings routes, and nothing else:
// not another role, not the organization, not another project. A Contributor
// without SessionShell: Open is refused, and so is a project token.
func TestShellUserDelegatesShellUserBindings(t *testing.T) {
	t.Parallel()
	rig := newOrgRig(t)
	delegate := orgSubUser
	if _, err := rig.e.AddGroupingPolicy(delegate, db.ShellUserRole, rigProjA); err != nil {
		t.Fatal(err)
	}
	target := orgSubStranger
	post := func(as, role, project string) int {
		return rig.do(t, as, http.MethodPost, bindingsPath("acme"), bindBody(target, role, project)).Code
	}
	del := func(as, role, project string) int {
		return rig.do(t, as, http.MethodDelete, unbindPath("acme", target, role, project), "").Code
	}

	// Refused: another role, organization scope, another project, a
	// Contributor without the permission, a stranger.
	for name, c := range map[string]struct {
		as, role, project string
	}{
		"another role":       {delegate, "Contributor", rigProjA},
		"project manager":    {delegate, "Project Manager", rigProjA},
		"organization scope": {delegate, db.ShellUserRole, ""},
		"another project":    {delegate, db.ShellUserRole, rigProjC},
		"contributor":        {orgSubReaderA, db.ShellUserRole, rigProjA},
		"no binding":         {orgSubNobody, db.ShellUserRole, rigProjA},
	} {
		if got := post(c.as, c.role, c.project); got != http.StatusForbidden {
			t.Errorf("POST %s = %d, want 403", name, got)
		}
		if rig.bound(t, target, c.role, rigProjA) || rig.bound(t, target, c.role, rigProjC) {
			t.Errorf("POST %s bound the target", name)
		}
	}

	// Allowed: Shell User in the project, by id and by slug.
	if got := post(delegate, db.ShellUserRole, rigProjA); got != http.StatusCreated {
		t.Fatalf("delegated POST = %d, want 201", got)
	}
	if !rig.bound(t, target, db.ShellUserRole, rigProjA) {
		t.Fatal("the binding was not made")
	}

	// Removal: the same narrow rule.
	for name, c := range map[string]struct {
		as, role, project string
	}{
		"contributor":        {orgSubReaderA, db.ShellUserRole, rigProjA},
		"organization scope": {delegate, db.ShellUserRole, ""},
		"another project":    {delegate, db.ShellUserRole, rigProjC},
		"another role":       {delegate, "Contributor", rigProjA},
	} {
		if got := del(c.as, c.role, c.project); got != http.StatusForbidden {
			t.Errorf("DELETE %s = %d, want 403", name, got)
		}
	}
	if !rig.bound(t, target, db.ShellUserRole, rigProjA) {
		t.Fatal("a refused DELETE removed the binding")
	}
	if got := del(delegate, db.ShellUserRole, rigProjA); got != http.StatusNoContent {
		t.Fatalf("delegated DELETE = %d, want 204", got)
	}
	if rig.bound(t, target, db.ShellUserRole, rigProjA) {
		t.Fatal("the binding is still there")
	}
	if got := del(delegate, db.ShellUserRole, rigProjA); got != http.StatusNotFound {
		t.Errorf("DELETE of a missing binding = %d, want 404", got)
	}

	// A project the delegate cannot name is refused alike, whether or not it
	// exists: no existence leak.
	if got := post(delegate, db.ShellUserRole, "no-such-project"); got != http.StatusForbidden {
		t.Errorf("POST to an unknown project = %d, want 403", got)
	}

	// A Project Manager's permission is inherited, not a binding: removing a
	// Shell User binding never reaches it.
	if _, err := rig.e.AddGroupingPolicy(orgSubManagerC, "Project Manager", rigProjA); err != nil {
		t.Fatal(err)
	}
	if got := del(delegate, db.ShellUserRole, rigProjA); got != http.StatusNotFound {
		t.Errorf("DELETE of a Project Manager's inherited shell = %d, want 404", got)
	}
	if !rig.bound(t, orgSubManagerC, "Project Manager", rigProjA) {
		t.Error("the Project Manager binding was touched")
	}

	// Organization Admin keeps RoleBindings: Create and is unaffected.
	if got := post(orgSubAdminA, "Contributor", rigProjA); got != http.StatusCreated {
		t.Errorf("Organization Admin POST = %d, want 201", got)
	}
}

// TestShellUserDelegationRefusesTokens: a project token holds no
// RoleBindings and no SessionShell, so both routes refuse it.
func TestShellUserDelegationRefusesTokens(t *testing.T) {
	t.Parallel()
	rig := newOrgRig(t)
	secret, _, err := db.MintProjectToken(t.Context(), rig.tokens, mustUUID(t, rigProjA), "ci", "", orgSubAdmin, time.Time{}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ method, path, body string }{
		{http.MethodPost, bindingsPath("acme"), bindBody(orgSubStranger, db.ShellUserRole, rigProjA)},
		{http.MethodDelete, unbindPath("acme", orgSubStranger, db.ShellUserRole, rigProjA), ""},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(c.method, c.path, nil)
		if c.body != "" {
			req = httptest.NewRequest(c.method, c.path, strings.NewReader(c.body))
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("Authorization", "Bearer "+secret)
		rig.h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s with a token = %d, want 403", c.method, rec.Code)
		}
	}
}
