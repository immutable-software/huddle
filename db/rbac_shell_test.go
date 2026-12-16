package db

import (
	"errors"
	"testing"
)

// The session shell permission and its delegation rule (IMM-3402, epic
// IMM-3396, docs/design/session-shell.md section 4). In-memory enforcer, no
// database.

const (
	subShellPM     = "700000000000000000001" // Project Manager in project A1
	subShellUser   = "700000000000000000002" // Shell User in project A1
	subShellContr  = "700000000000000000003" // Contributor in project A1, no shell
	subShellOther  = "700000000000000000004" // Shell User in project A2 only
	subShellTarget = "700000000000000000005" // the one being bound
)

func shellFixture(t *testing.T) (*Enforcer, orgFixture) {
	t.Helper()
	f := newOrgFixture(t)
	e := memEnforcer(t)
	for _, b := range [][3]string{
		{subShellPM, "Project Manager", projA1},
		{subShellUser, ShellUserRole, projA1},
		{subShellContr, "Contributor", projA1},
		{subShellOther, ShellUserRole, projA2},
		{subOrgAdminA, OrganizationAdminRole, f.orgA},
		{subOrgMgrA, OrganizationManagerRole, f.orgA},
		{subAdmin, AdminRole, Global},
	} {
		if _, err := e.AddGroupingPolicy(b[0], b[1], b[2]); err != nil {
			t.Fatal(err)
		}
	}
	return e, f
}

// TestSessionShellHolders: only a Shell User and the roles that inherit it
// hold SessionShell: Open; a Contributor, a Secrets Manager and the global
// Admin do not.
func TestSessionShellHolders(t *testing.T) {
	t.Parallel()
	e, f := shellFixture(t)
	const secretsOnly = "700000000000000000006"
	if _, err := e.AddGroupingPolicy(secretsOnly, "Secrets Manager", projA1); err != nil {
		t.Fatal(err)
	}
	for sub, want := range map[string]bool{
		subShellPM:    true,
		subShellUser:  true,
		subOrgAdminA:  true, // Organization Admin, in every project of its organization
		subOrgMgrA:    true,
		subShellContr: false,
		secretsOnly:   false,
		subShellOther: false, // Shell User of A2 only
		subAdmin:      false, // the global Admin only if bound in the organization
	} {
		wantIn(t, e, sub, f.inA1, "SessionShell", "Open", want)
	}
	// Bound in the organization, the Admin holds whatever that role holds.
	if _, err := e.AddGroupingPolicy(subAdmin, "Project Manager", f.orgA); err != nil {
		t.Fatal(err)
	}
	wantIn(t, e, subAdmin, f.inA1, "SessionShell", "Open", true)
	wantIn(t, e, subAdmin, f.inB1, "SessionShell", "Open", false)
}

// TestNoTokenRoleHoldsSessionShell: neither project token role, nor a token's
// Custom allow-list, can carry the permission.
func TestNoTokenRoleHoldsSessionShell(t *testing.T) {
	t.Parallel()
	e := memEnforcer(t)
	for _, r := range []string{AgentClientRole, ProjectAgentClientRole, ProjectFilesWriterRole} {
		if ok, err := AuthorizeRole(e, r, "SessionShell", "Open"); err != nil || ok {
			t.Errorf("token role %s holds SessionShell: Open: %v, %v", r, ok, err)
		}
	}
	if _, err := NormalizeTokenPermissions([]string{"ProjectFiles: Read", "SessionShell: Open"}); !errors.Is(err, ErrProjectTokenPermission) {
		t.Errorf("SessionShell: Open as a token permission = %v, want ErrProjectTokenPermission", err)
	}
}

// TestCanGrantShellUser: a Project Manager, a delegated Shell User and an
// Organization Admin may grant Shell User; a Contributor without it, a Shell
// User of another project, the Admin and a token subject may not. Only
// Shell User is delegated this way.
func TestCanGrantShellUser(t *testing.T) {
	t.Parallel()
	e, f := shellFixture(t)
	for granter, want := range map[string]bool{
		subShellPM:                  true,
		subShellUser:                true, // delegation: no RoleBindings: Create needed
		subOrgAdminA:                true,
		subOrgMgrA:                  true, // holds it through Project Manager
		subShellContr:               false,
		subShellOther:               false,
		subAdmin:                    false,
		TokenSubjectPrefix + "a0b1": false,
	} {
		ok, err := CanGrant(e, granter, f.inA1, ShellUserRole)
		if err != nil || ok != want {
			t.Errorf("CanGrant(%s, A1, Shell User) = %v, %v; want %v", granter, ok, err, want)
		}
	}
	// The delegation reaches no other role.
	for _, r := range []string{"Contributor", "Secrets Manager", "Project Manager"} {
		if ok, err := CanGrant(e, subShellUser, f.inA1, r); err != nil || ok {
			t.Errorf("a Shell User may grant %s: %v, %v", r, ok, err)
		}
	}
	// Not in another organization's project.
	if ok, err := CanGrant(e, subShellUser, f.inB1, ShellUserRole); err != nil || ok {
		t.Errorf("a Shell User of A1 may grant in B1: %v, %v", ok, err)
	}
	// Never bound globally, whoever asks.
	if ok, err := CanGrant(e, subShellPM, f.glob, ShellUserRole); ok || !errors.Is(err, ErrGlobalRoleNotAdmin) {
		t.Errorf("Shell User globally = %v, %v; want ErrGlobalRoleNotAdmin", ok, err)
	}
}

// TestBindShellUser: a delegated Shell User binds Shell User in its project
// through Bind; a Contributor without it is refused and nothing is written.
func TestBindShellUser(t *testing.T) {
	t.Parallel()
	e, f := shellFixture(t)
	if added, err := Bind(e, subShellContr, f.inA1, subShellTarget, ShellUserRole); added || !errors.Is(err, ErrNotPermitted) {
		t.Errorf("a Contributor bound Shell User: %v, %v", added, err)
	}
	if bound(t, e, subShellTarget, ShellUserRole, projA1) {
		t.Fatal("a refused Bind wrote a binding")
	}
	if added, err := Bind(e, subShellUser, f.inA1, subShellTarget, ShellUserRole); err != nil || !added {
		t.Fatalf("a Shell User's Bind = %v, %v; want added", added, err)
	}
	if !bound(t, e, subShellTarget, ShellUserRole, projA1) {
		t.Error("the delegated binding was not written in the project's domain")
	}
	// Removing is delegated the same way, in a project only.
	if removed, err := Unbind(e, subShellContr, f.inA1, subShellTarget, ShellUserRole); removed || !errors.Is(err, ErrNotPermitted) {
		t.Errorf("a Contributor's Unbind = %v, %v; want ErrNotPermitted", removed, err)
	}
	if removed, err := Unbind(e, subShellOther, f.inA1, subShellTarget, ShellUserRole); removed || !errors.Is(err, ErrNotPermitted) {
		t.Errorf("a Shell User of A2's Unbind in A1 = %v, %v; want ErrNotPermitted", removed, err)
	}
	if removed, err := Unbind(e, subShellUser, f.inA1, subShellTarget, ShellUserRole); err != nil || !removed {
		t.Errorf("a Shell User's Unbind = %v, %v; want removed", removed, err)
	}
	if bound(t, e, subShellTarget, ShellUserRole, projA1) {
		t.Error("the binding is still there")
	}
}

// TestUnbindShellUserIsNarrow: the delegation removes only a Shell User
// binding in a project. Another role still needs RoleBindings: Delete, and a
// Project Manager's inherited shell is not a binding, so nothing is removed.
func TestUnbindShellUserIsNarrow(t *testing.T) {
	t.Parallel()
	e, f := shellFixture(t)
	if _, err := e.AddGroupingPolicy(subShellTarget, "Contributor", projA1); err != nil {
		t.Fatal(err)
	}
	if removed, err := Unbind(e, subShellUser, f.inA1, subShellTarget, "Contributor"); removed || !errors.Is(err, ErrNotPermitted) {
		t.Errorf("a Shell User removed a Contributor: %v, %v", removed, err)
	}
	// The Project Manager has no Shell User binding to remove.
	if removed, err := Unbind(e, subShellUser, f.inA1, subShellPM, ShellUserRole); removed || err != nil {
		t.Errorf("Unbind of an inherited shell = %v, %v; want false, nil", removed, err)
	}
	if !bound(t, e, subShellPM, "Project Manager", projA1) {
		t.Error("the Project Manager binding was touched")
	}
	// An organization-level Shell User binding still needs RoleBindings: Delete.
	if _, err := e.AddGroupingPolicy(subShellTarget, ShellUserRole, f.orgA); err != nil {
		t.Fatal(err)
	}
	if removed, err := Unbind(e, subShellUser, f.onlyA, subShellTarget, ShellUserRole); removed || !errors.Is(err, ErrNotPermitted) {
		t.Errorf("a project Shell User removed an organization binding: %v, %v", removed, err)
	}
}
