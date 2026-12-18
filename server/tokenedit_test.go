package server

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db"
	"github.com/andrewmyhre/huddle/db/sqlc"
)

// Editing a token's role or permission set (IMM-3494, tokenedit.go). The
// project handler is called over an in-memory transaction; the organization
// and install routes run over the real router and guard. The same core serves
// all three, so each file of cases tests what its kind adds.

func editProject(api *ProjectTokenAPI, ctx context.Context, project string, id pgtype.UUID, role string, perms []string) (*ProjectTokenEditedOutput, error) {
	in := &EditProjectTokenInput{ProjectID: project, TokenID: uuidString(id)}
	in.Body.Role, in.Body.Permissions = role, perms
	return api.Edit(ctx, in)
}

func (m *memProjectTokenStore) byID(id pgtype.UUID) sqlc.ProjectToken {
	for _, r := range m.rows {
		if r.ID == id {
			return r
		}
	}
	return sqlc.ProjectToken{}
}

// An edit within the editor's ceiling changes the role or set and nothing
// else, and writes one audit row with the set before and after. Asking for
// what the token already holds changes nothing and writes no row.
func TestEditProjectToken(t *testing.T) {
	t.Parallel()
	api, store, ctx := rotProjectRig(t)
	api.authorizer = rotAuthz{"AgentConversations|Read": true, "AgentMessages|Read": true}
	old := store.seed(t, rotProjA, "ci", db.AgentClientRole, nil, rotNow.Add(-time.Hour), rotNow.Add(72*time.Hour))

	out, err := editProject(api, ctx, rotProjA, old.ID, "", []string{"AgentMessages: ReadOwn", "AgentConversations: Read", "AgentConversations: Read"})
	if err != nil {
		t.Fatal(err)
	}
	wantSet := []string{"AgentConversations: Read", "AgentMessages: ReadOwn"}
	if out.Body.Token.Role != db.CustomTokenRole || !reflect.DeepEqual(out.Body.Token.Permissions, wantSet) {
		t.Errorf("answer = %+v", out.Body.Token)
	}
	got := store.byID(old.ID)
	if got.Role != db.CustomTokenRole || !reflect.DeepEqual(got.Permissions, wantSet) {
		t.Errorf("stored = %s %v", got.Role, got.Permissions)
	}
	if got.Name != old.Name || !got.ExpiresAt.Time.Equal(old.ExpiresAt.Time) || string(got.SecretSha256) != string(old.SecretSha256) || got.CreatedBy != old.CreatedBy {
		t.Errorf("an edit changed more than the grant: %+v", got)
	}

	if _, err := editProject(api, ctx, rotProjA, old.ID, db.ProjectAgentClientRole, nil); err != nil {
		t.Fatal(err)
	}
	if got := store.byID(old.ID); got.Role != db.ProjectAgentClientRole || got.Permissions != nil {
		t.Errorf("after a role edit: %s %v", got.Role, got.Permissions)
	}
	// The same role again is not a change.
	if _, err := editProject(api, ctx, rotProjA, old.ID, db.ProjectAgentClientRole, nil); err != nil {
		t.Fatal(err)
	}
	want := []string{
		rotProjA + "|" + testSub + "|token|edit|ci: Agent Client -> Custom [AgentConversations: Read, AgentMessages: ReadOwn]",
		rotProjA + "|" + testSub + "|token|edit|ci: Custom [AgentConversations: Read, AgentMessages: ReadOwn] -> Project Agent Client",
	}
	if got := store.lines(); !reflect.DeepEqual(got, want) {
		t.Errorf("audit = %v, want %v", got, want)
	}
}

// The ceiling is the editor's, now: a set holding anything they lack is 422
// naming every permission they lack, and nothing is written.
func TestEditProjectTokenCeiling(t *testing.T) {
	t.Parallel()
	api, store, ctx := rotProjectRig(t)
	api.authorizer = rotAuthz{"AgentConversations|Read": true}
	old := store.seed(t, rotProjA, "ci", db.AgentClientRole, nil, rotNow, time.Time{})
	_, err := editProject(api, ctx, rotProjA, old.ID, "", []string{"ProjectFiles: Delete", "AgentConversations: Read", "AgentMessages: Patch"})
	if itStatus(err) != http.StatusUnprocessableEntity {
		t.Fatalf("edit above the ceiling = %v, want 422", err)
	}
	if msg := err.Error(); !strings.Contains(msg, "AgentMessages: Patch, ProjectFiles: Delete") || strings.Contains(msg, "AgentConversations: Read") {
		t.Errorf("error %q should name exactly the missing permissions", msg)
	}
	if got := store.byID(old.ID); got.Role != db.AgentClientRole || got.Permissions != nil || len(store.audit) != 0 {
		t.Errorf("a refused edit wrote: %s %v, audit %v", got.Role, got.Permissions, store.lines())
	}
	// No authorizer: the ceiling fails closed.
	api.authorizer = nil
	if _, err := editProject(api, ctx, rotProjA, old.ID, "", []string{"AgentConversations: Read"}); itStatus(err) != http.StatusForbidden {
		t.Errorf("edit with no authorizer = %v, want 403", err)
	}
}

// Requests no token may hold, or that are not one grant, are 422 before
// anything is read.
func TestEditProjectTokenInvalid(t *testing.T) {
	t.Parallel()
	api, store, ctx := rotProjectRig(t)
	api.authorizer = rotAuthz{"AgentConversations|Read": true, "Secrets|Read": true, "Projects|Patch": true}
	old := store.seed(t, rotProjA, "ci", db.AgentClientRole, nil, rotNow, time.Time{})
	for name, c := range map[string]struct {
		role  string
		perms []string
	}{
		"outside the allow-list": {"", []string{"Secrets: Read"}},
		"projects":               {"", []string{"Projects: Patch"}},
		"organization only":      {"", []string{"Projects: Create"}},
		"empty set":              {"", []string{}},
		"both":                   {db.AgentClientRole, []string{"AgentConversations: Read"}},
		"neither":                {"", nil},
		"custom as a role":       {db.CustomTokenRole, nil},
		"unknown role":           {"Admin", nil},
	} {
		if _, err := editProject(api, ctx, rotProjA, old.ID, c.role, c.perms); itStatus(err) != http.StatusUnprocessableEntity {
			t.Errorf("%s: %v, want 422", name, err)
		}
	}
	if got := store.byID(old.ID); got.Role != db.AgentClientRole || len(store.audit) != 0 {
		t.Errorf("a refused edit wrote: %+v", got)
	}
}

// A revoked or rotated token is 409; another project's token, another
// scope's and a missing one are 404, the same answer.
func TestEditProjectTokenRefusals(t *testing.T) {
	t.Parallel()
	api, store, ctx := rotProjectRig(t)
	api.authorizer = rotAuthz{"AgentConversations|Read": true}
	revoked := store.seed(t, rotProjA, "gone", db.AgentClientRole, nil, rotNow, time.Time{})
	store.rows[0].RevokedAt = pgtype.Timestamptz{Time: rotNow, Valid: true}
	rotated := store.seed(t, rotProjA, "old", db.AgentClientRole, nil, rotNow, time.Time{})
	store.rows[1].RotatedAt = pgtype.Timestamptz{Time: rotNow, Valid: true}
	theirs := store.seed(t, rotProjB, "theirs", db.AgentClientRole, nil, rotNow, time.Time{})
	_, org := seedToken(db.TokenScopeOrganization, pgtype.UUID{}, mustUUID(t, scopeOrgA), "org", db.AgentClientRole, nil, rotNow, time.Time{})
	_, inst := seedToken(db.TokenScopeInstall, pgtype.UUID{}, pgtype.UUID{}, "inst", db.CustomTokenRole, []string{"Users: Read"}, rotNow, rotNow.Add(time.Hour))
	store.rows = append(store.rows, org, inst)
	for name, c := range map[string]struct {
		id   pgtype.UUID
		want int
	}{
		"revoked":       {revoked.ID, http.StatusConflict},
		"rotated":       {rotated.ID, http.StatusConflict},
		"other project": {theirs.ID, http.StatusNotFound},
		"org token":     {org.ID, http.StatusNotFound},
		"install token": {inst.ID, http.StatusNotFound},
		"missing":       {mustUUID(t, scopeNone), http.StatusNotFound},
	} {
		if _, err := editProject(api, ctx, rotProjA, c.id, db.ProjectAgentClientRole, nil); itStatus(err) != c.want {
			t.Errorf("%s: %v, want %d", name, err, c.want)
		}
	}
	if got := store.byID(theirs.ID); got.Role != db.AgentClientRole || len(store.audit) != 0 {
		t.Errorf("a refused edit wrote: %+v", got)
	}
}

// Only a signed-in person edits: a token of any kind, a personal token
// included, is refused by the handler even if a route let it through.
func TestEditProjectTokenRefusesTokens(t *testing.T) {
	t.Parallel()
	api, store, _ := rotProjectRig(t)
	api.authorizer = rotAuthz{"AgentConversations|Read": true}
	old := store.seed(t, rotProjA, "ci", db.AgentClientRole, nil, rotNow, time.Time{})
	for name, ctx := range map[string]context.Context{
		"project token": noteRequestToken(context.Background(), &Token{ID: "t", Scope: db.TokenScopeProject, ProjectID: rotProjA, Name: "ci", Role: db.ProjectAgentClientRole}),
		"personal token": notePersonalToken(noteRequestSession(context.Background(), &Session{UserID: testSub}),
			&PersonalToken{ID: "p", Name: "me", User: testSub, Scopes: []string{db.PersonalScopeReadSessions}}),
		"anonymous": context.Background(),
	} {
		if _, err := editProject(api, ctx, rotProjA, old.ID, db.ProjectAgentClientRole, nil); itStatus(err) != http.StatusForbidden {
			t.Errorf("%s: %v, want 403", name, err)
		}
	}
	if store.byID(old.ID).Role != db.AgentClientRole {
		t.Error("a token edited a token")
	}
}

// A failed audit write rolls the edit back.
func TestEditProjectTokenAuditFailureRollsBack(t *testing.T) {
	t.Parallel()
	api, store, ctx := rotProjectRig(t)
	store.failAudit = true
	old := store.seed(t, rotProjA, "ci", db.AgentClientRole, nil, rotNow, time.Time{})
	if _, err := editProject(api, ctx, rotProjA, old.ID, db.ProjectAgentClientRole, nil); itStatus(err) != http.StatusInternalServerError {
		t.Errorf("edit with a failing audit = %v, want 500", err)
	}
	if store.byID(old.ID).Role != db.AgentClientRole {
		t.Error("the edit was kept without its audit row")
	}
}

func TestTokenEditAuditSubjectIsBounded(t *testing.T) {
	t.Parallel()
	e := &tokenEdit{OldRole: db.CustomTokenRole, OldPermissions: []string{strings.Repeat("x", 3000)}, New: sqlc.ProjectToken{Role: db.AgentClientRole}}
	if n := len([]rune(tokenEditAuditSubject("ci", e))); n != maxTokenAuditSubject {
		t.Errorf("subject is %d runes, want %d", n, maxTokenAuditSubject)
	}
}

// --- organization tokens, over the real router and guard ---

func (rig *orgTokenRig) edit(org string, id pgtype.UUID, body string) *orgEditResult {
	rec := rig.asUser(http.MethodPatch, orgTokenPath(org, uuidString(id)), body)
	return &orgEditResult{code: rec.Code, body: rec.Body.String()}
}

type orgEditResult struct {
	code int
	body string
}

func TestEditOrganizationToken(t *testing.T) {
	t.Parallel()
	rig := newOrgTokenRig(t, organizationTokensPerm)
	rig.grantIn(scopeOrgA, organizationsPatch, Permission{Resource: "AgentConversations", Verb: Read}, Permission{Resource: "Projects", Verb: Read})
	old := rig.seed("fleet", db.AgentClientRole, nil, rotNow, time.Time{})

	// Above the ceiling: every missing permission is named, nothing changes.
	r := rig.edit(scopeOrgA, old.ID, `{"permissions":["AgentConversations: Read","Projects: Create","AgentMessages: Create"]}`)
	if r.code != http.StatusUnprocessableEntity || !strings.Contains(r.body, "AgentMessages: Create, Projects: Create") {
		t.Fatalf("edit above the ceiling = %d %s", r.code, r.body)
	}
	if rig.rowByID(old.ID).Role != db.AgentClientRole || len(rig.store.audit) != 0 {
		t.Fatal("a refused edit wrote")
	}
	// Outside the allow-list: 422 whatever the editor holds.
	if r := rig.edit(scopeOrgA, old.ID, `{"permissions":["Projects: Patch"]}`); r.code != http.StatusUnprocessableEntity {
		t.Errorf("Projects: Patch = %d, want 422", r.code)
	}

	r = rig.edit(scopeOrgA, old.ID, `{"permissions":["Projects: Read","AgentConversations: Read"]}`)
	if r.code != http.StatusOK {
		t.Fatalf("edit = %d %s", r.code, r.body)
	}
	var out struct {
		Token OrganizationToken `json:"token"`
	}
	if err := json.Unmarshal([]byte(r.body), &out); err != nil {
		t.Fatal(err)
	}
	if out.Token.Role != db.CustomTokenRole || !reflect.DeepEqual(out.Token.Permissions, []string{"AgentConversations: Read", "Projects: Read"}) || strings.Contains(r.body, "secret") {
		t.Errorf("answer = %s", r.body)
	}
	if r := rig.edit(scopeOrgA, old.ID, `{"role":"Project Files Writer"}`); r.code != http.StatusOK {
		t.Errorf("role edit = %d %s", r.code, r.body)
	}
	want := []string{
		scopeOrgA + "|" + testSub + "|token|edit|fleet: Agent Client -> Custom [AgentConversations: Read, Projects: Read]",
		scopeOrgA + "|" + testSub + "|token|edit|fleet: Custom [AgentConversations: Read, Projects: Read] -> Project Files Writer",
	}
	if got := rig.auditLines(); !reflect.DeepEqual(got, want) {
		t.Errorf("audit = %v, want %v", got, want)
	}
}

func TestEditOrganizationTokenRefusals(t *testing.T) {
	t.Parallel()
	rig := newOrgTokenRig(t, organizationTokensPerm)
	mine := rig.seed("mine", db.AgentClientRole, nil, rotNow, time.Time{})
	orgB, _ := parseUUID(scopeOrgB)
	_, theirs := seedToken(db.TokenScopeOrganization, pgtype.UUID{}, orgB, "theirs", db.AgentClientRole, nil, rotNow, time.Time{})
	_, proj := seedToken(db.TokenScopeProject, mustUUID(t, rotProjA), pgtype.UUID{}, "proj", db.AgentClientRole, nil, rotNow, time.Time{})
	gone := rig.seed("gone", db.AgentClientRole, nil, rotNow, time.Time{})
	rig.store.rows = append(rig.store.rows, theirs, proj)
	for i := range rig.store.rows {
		if rig.store.rows[i].ID == gone.ID {
			rig.store.rows[i].RevokedAt = pgtype.Timestamptz{Time: rotNow, Valid: true}
		}
	}
	for name, c := range map[string]struct {
		id   pgtype.UUID
		want int
	}{
		"other organization": {theirs.ID, http.StatusNotFound},
		"project token":      {proj.ID, http.StatusNotFound},
		"revoked":            {gone.ID, http.StatusConflict},
	} {
		if r := rig.edit(scopeOrgA, c.id, `{"role":"Project Agent Client"}`); r.code != c.want {
			t.Errorf("%s: %d %s, want %d", name, r.code, r.body, c.want)
		}
	}
	// A token never edits a token: the guard refuses it before the handler.
	secret, tok := seedToken(db.TokenScopeOrganization, pgtype.UUID{}, mustUUID(t, scopeOrgA), "bot", db.ProjectAgentClientRole, nil, rotNow, time.Time{})
	rig.tokens.put(tok)
	if rec := rig.asToken(secret, http.MethodPatch, orgTokenPath(scopeOrgA, uuidString(mine.ID)), `{"role":"Project Agent Client"}`); rec.Code != http.StatusForbidden {
		t.Errorf("token caller = %d, want 403", rec.Code)
	}
	// Without Organizations: Patch the route is refused.
	rig.grantIn(scopeOrgA)
	if r := rig.edit(scopeOrgA, mine.ID, `{"role":"Project Agent Client"}`); r.code != http.StatusForbidden {
		t.Errorf("no Organizations: Patch = %d, want 403", r.code)
	}
	if rig.rowByID(mine.ID).Role != db.AgentClientRole || len(rig.store.audit) != 0 {
		t.Error("a refused edit wrote")
	}
}

// --- install tokens, over the real router, guard and role definitions ---

func (rig *itRig) edit(sub, id, body string) (int, string) {
	rec := rig.as(sub, http.MethodPatch, AdminTokensPath+"/"+id, body)
	return rec.Code, rec.Body.String()
}

// The Admin edits an install token's set, and the token's very next request
// is decided by the new set: a read it lacked now passes, and one it lost is
// refused. The audit event names the set before and after.
func TestEditInstallTokenTakesEffectOnTheNextRequest(t *testing.T) {
	t.Parallel()
	rig := newItRig(t)
	secret, old := rig.seedInstall("ops", []string{"Users: Read"}, rig.now.Add(-time.Hour), rig.now.Add(time.Hour))
	if rec := rig.bearer(secret, http.MethodGet, itProbeOrgs, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("before the edit = %d, want 403", rec.Code)
	}
	code, body := rig.edit(itAdmin, uuidString(old.ID), `{"permissions":["Organizations: Read"]}`)
	if code != http.StatusOK || strings.Contains(body, "secret") {
		t.Fatalf("edit = %d %s", code, body)
	}
	if rec := rig.bearer(secret, http.MethodGet, itProbeOrgs, ""); rec.Code != http.StatusOK {
		t.Errorf("after the edit = %d, want 200 (the same secret, the new set)", rec.Code)
	}
	if got := rig.row(old.ID); !got.ExpiresAt.Time.Equal(old.ExpiresAt.Time) || got.Name != "ops" {
		t.Errorf("an edit changed more than the set: %+v", got)
	}
	want := []InstallTokenAuditEvent{{Action: "edit", Actor: itAdmin, Name: "ops", Role: db.CustomTokenRole,
		Subject: "ops: Custom [Users: Read] -> Custom [Organizations: Read]"}}
	if !reflect.DeepEqual(rig.audit.events, want) {
		t.Errorf("audit = %+v, want %+v", rig.audit.events, want)
	}
}

func TestEditInstallTokenRefusals(t *testing.T) {
	t.Parallel()
	rig := newItRig(t)
	secret, old := rig.seedInstall("ops", itRead, rig.now.Add(-time.Hour), rig.now.Add(time.Hour))
	id := uuidString(old.ID)
	for name, sub := range map[string]string{"owner": itOwner, "org admin": itOrgAdmin, "contributor": itContrib, "no binding": itPlain} {
		if code, _ := rig.edit(sub, id, `{"permissions":["Users: Read"]}`); code != http.StatusForbidden {
			t.Errorf("%s: edit = %d, want 403", name, code)
		}
	}
	// Only within the six reads, and never a role.
	for _, body := range []string{`{"permissions":["AgentConversations: Read"]}`, `{"permissions":[]}`, `{"role":"Agent Client"}`} {
		if code, _ := rig.edit(itAdmin, id, body); code != http.StatusUnprocessableEntity {
			t.Errorf("%s = %d, want 422", body, code)
		}
	}
	// The token itself cannot edit itself (or anything).
	if rec := rig.bearer(secret, http.MethodPatch, AdminTokensPath+"/"+id, `{"permissions":["Users: Read"]}`); rec.Code != http.StatusForbidden {
		t.Errorf("token caller = %d, want 403", rec.Code)
	}
	_, proj := seedToken(db.TokenScopeProject, mustUUID(t, rotProjA), pgtype.UUID{}, "proj", db.AgentClientRole, nil, rig.now, time.Time{})
	rig.store.put(proj)
	if code, _ := rig.edit(itAdmin, uuidString(proj.ID), `{"permissions":["Users: Read"]}`); code != http.StatusNotFound {
		t.Errorf("a project token on the admin route = %d, want 404", code)
	}
	if !reflect.DeepEqual(rig.row(old.ID).Permissions, itRead) || len(rig.audit.events) != 0 {
		t.Error("a refused edit wrote")
	}
	// Revoked: 409.
	if rec := rig.as(itAdmin, http.MethodDelete, AdminTokensPath+"/"+id, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke = %d", rec.Code)
	}
	if code, _ := rig.edit(itAdmin, id, `{"permissions":["Users: Read"]}`); code != http.StatusConflict {
		t.Errorf("revoked = %d, want 409", code)
	}
}

// The ceiling for an install token is what the editing Admin holds globally
// now: a read they lack is 422 and named.
func TestEditInstallTokenCeiling(t *testing.T) {
	t.Parallel()
	rig := newItRig(t)
	_, old := rig.seedInstall("ops", itRead, rig.now.Add(-time.Hour), rig.now.Add(time.Hour))
	rig.api.authorizer = rotAuthz{"InstallTokens|Create": true, "Organizations|Read": true}
	ctx := noteRequestSession(context.Background(), &Session{UserID: itAdmin})
	in := &EditInstallTokenInput{TokenID: uuidString(old.ID)}
	in.Body.Permissions = []string{"Users: Read", "Organizations: Read", "HarnessImages: Read"}
	_, err := rig.api.Edit(ctx, in)
	if itStatus(err) != http.StatusUnprocessableEntity || !strings.Contains(err.Error(), "HarnessImages: Read, Users: Read") {
		t.Errorf("edit above the ceiling = %v, want 422 naming both", err)
	}
	if !reflect.DeepEqual(rig.row(old.ID).Permissions, itRead) {
		t.Error("a refused edit wrote")
	}
}
