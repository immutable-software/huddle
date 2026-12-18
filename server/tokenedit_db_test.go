package server

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/andrewmyhre/huddle/db"
	"github.com/andrewmyhre/huddle/db/sqlc"
)

// Editing a project token (IMM-3494) against the real test Postgres and the
// real enforcer: the UpdateTokenGrant query and the table's role/permissions
// CHECK, the audit row (migration 000150 lets its subject carry a whole set
// before and after), and the token's next request decided by what it holds
// now, looked up in the database as every replica does.

const tokenEditProbePath = "/api/v1/projects/{" + ProjectIDParam + "}/token-edit-probe"

func TestProjectTokenEditOverPostgres(t *testing.T) {
	t.Parallel()
	rig := newTokenRig(t)
	created := rig.create(t, subManagerA, tokProjectA, `{"name":"importer"}`)
	id, secret := created.Body.Token.ID, created.Body.Secret
	probe := strings.Replace(tokenEditProbePath, "{"+ProjectIDParam+"}", tokProjectA, 1)
	if rec := rig.do(t, "Bearer "+secret, http.MethodGet, probe, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("Agent Client on a ProjectFiles: Read route = %d, want 403", rec.Code)
	}

	// Every grantable permission: the audit subject runs past 200 characters.
	all := db.GrantableTokenPermissions()
	body, _ := json.Marshal(map[string]any{"permissions": all})
	rec := rig.do(t, subManagerA, http.MethodPatch, tokenURL(tokProjectA, id), string(body))
	if rec.Code != http.StatusOK {
		t.Fatalf("edit = %d: %s", rec.Code, rec.Body)
	}
	if rec := rig.do(t, "Bearer "+secret, http.MethodGet, probe, ""); rec.Code != http.StatusOK {
		t.Errorf("the token's next request after the edit = %d, want 200: %s", rec.Code, rec.Body)
	}
	row, err := rig.q.GetProjectTokenBySecret(context.Background(), db.HashProjectToken(secret))
	if err != nil {
		t.Fatal(err)
	}
	if want, _ := db.NormalizeTokenPermissions(all); row.Role != db.CustomTokenRole || !reflect.DeepEqual(row.Permissions, want) || row.Name != "importer" {
		t.Errorf("stored = %s %v %s", row.Role, row.Permissions, row.Name)
	}

	// Back to a preset: the set is cleared (the CHECK holds) and the token
	// loses the read on its next request.
	if rec := rig.do(t, subManagerA, http.MethodPatch, tokenURL(tokProjectA, id), `{"role":"Agent Client"}`); rec.Code != http.StatusOK {
		t.Fatalf("role edit = %d: %s", rec.Code, rec.Body)
	}
	if rec := rig.do(t, "Bearer "+secret, http.MethodGet, probe, ""); rec.Code != http.StatusForbidden {
		t.Errorf("after narrowing = %d, want 403", rec.Code)
	}

	// Refused: a Contributor, the token itself, another project's route.
	if rec := rig.do(t, subReaderA, http.MethodPatch, tokenURL(tokProjectA, id), `{"role":"Project Agent Client"}`); rec.Code != http.StatusForbidden {
		t.Errorf("Contributor edit = %d, want 403", rec.Code)
	}
	if rec := rig.do(t, "Bearer "+secret, http.MethodPatch, tokenURL(tokProjectA, id), `{"role":"Project Agent Client"}`); rec.Code != http.StatusForbidden {
		t.Errorf("token edit = %d, want 403", rec.Code)
	}
	if rec := rig.do(t, subAdmin, http.MethodPatch, tokenURL(tokProjectB, id), `{"role":"Project Agent Client"}`); rec.Code != http.StatusNotFound {
		t.Errorf("edit through another project = %d, want 404", rec.Code)
	}
	// Revoked: 409.
	if rec := rig.do(t, subManagerA, http.MethodDelete, tokenURL(tokProjectA, id), ""); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke = %d", rec.Code)
	}
	if rec := rig.do(t, subManagerA, http.MethodPatch, tokenURL(tokProjectA, id), `{"role":"Project Agent Client"}`); rec.Code != http.StatusConflict {
		t.Errorf("revoked edit = %d, want 409", rec.Code)
	}

	events, err := rig.q.ListProjectAuditEvents(context.Background(), sqlc.ListProjectAuditEventsParams{ProjectID: mustUUID(t, tokProjectA), Kind: "token", RowLimit: 10})
	if err != nil {
		t.Fatal(err)
	}
	var edits []string
	for _, e := range events {
		if e.Action == "edit" {
			edits = append(edits, e.Actor+"|"+e.Subject)
		}
	}
	set := strings.Join(row.Permissions, ", ")
	want := []string{
		subManagerA + "|importer: Custom [" + set + "] -> Agent Client",
		subManagerA + "|importer: Agent Client -> Custom [" + set + "]",
	}
	if !reflect.DeepEqual(edits, want) {
		t.Errorf("edit audit rows = %v, want %v", edits, want)
	}
	if len(want[1]) <= 200 {
		t.Errorf("the subject is %d characters; the test means to pass the old 200 limit", len(want[1]))
	}
	rig.assertSecretHidden(t, secret, 1)
}
