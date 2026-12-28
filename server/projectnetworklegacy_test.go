package server

import (
	"context"
	"net/http"
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/egress"
	"github.com/andrewmyhre/huddle/harness/runtime"
)

// TestStoredProjectNetworkRulesStillApplyAfterTheTabIsGone (IMM-3627): network
// settings left Project settings, so no organization role changes a project's
// stored rules any more, but what is stored still reaches every launch's
// policy and a running session's update, exactly as before.
func TestStoredProjectNetworkRulesStillApplyAfterTheTabIsGone(t *testing.T) {
	t.Parallel()
	rig := newEgressRig(t)
	rig.targets.set(egress.Resolution{Rules: []egress.Rule{tvRule()}}, nil)
	var project pgtype.UUID
	if err := project.Scan(rig.project); err != nil {
		t.Fatal(err)
	}
	// Rules stored while the tab existed: an allowed namespace and the internet switch.
	if rec := rig.add(t, "namespace", "media", "", 0); rec.Code != http.StatusCreated {
		t.Fatalf("seed add = %d: %s", rec.Code, rec.Body)
	}
	if code, _ := rig.internet(t, http.MethodPost); code != http.StatusOK {
		t.Fatalf("seed internet = %d", code)
	}
	id := rig.list(t)[0].ID

	// Now the caller is an Organization Admin or Owner: they hold ProjectEgress
	// Create and Delete, and every write is refused all the same.
	rig.notAdmin.Store(true)
	if rec := rig.add(t, "namespace", "monitoring", "", 0); rec.Code != http.StatusForbidden {
		t.Errorf("add by a non-global-Admin = %d, want 403", rec.Code)
	}
	if rec := rig.do(t, http.MethodDelete, egressEntryPath(rig.project, id), ""); rec.Code != http.StatusForbidden {
		t.Errorf("delete by a non-global-Admin = %d, want 403", rec.Code)
	}
	if code, _ := rig.internet(t, http.MethodDelete); code != http.StatusForbidden {
		t.Errorf("internet off by a non-global-Admin = %d, want 403", code)
	}
	if code, _ := rig.internet(t, http.MethodPost); code != http.StatusForbidden {
		t.Errorf("internet on by a non-global-Admin = %d, want 403", code)
	}
	// Reads stay open to members, read-only.
	if got := rig.list(t); len(got) != 1 || got[0].ID != id {
		t.Errorf("list = %+v, want the stored entry", got)
	}
	if code, got := rig.internet(t, http.MethodGet); code != http.StatusOK || !got.Enabled {
		t.Errorf("internet read = %d %+v, want on", code, got)
	}
	if n := rig.rowCount(); n != 1 {
		t.Errorf("refused writes changed the store: %d rows", n)
	}

	// The launch policy inputs are unchanged: the stored rule resolves to its
	// endpoints and the internet switch reads on.
	ctx := context.Background()
	rules, _, err := rig.api.LaunchServiceEgress(ctx, project)
	if err != nil {
		t.Fatal(err)
	}
	want := []runtime.ServiceEndpoint{{Namespace: "media", Selector: map[string]string{"app.kubernetes.io/name": "tv"}, Port: 8989}}
	if !reflect.DeepEqual(rules, want) {
		t.Errorf("launch rules = %+v, want %+v", rules, want)
	}
	if on, err := rig.api.LaunchInternetEgress(ctx, project); err != nil || !on {
		t.Errorf("launch internet = %v %v, want on", on, err)
	}
	if got := rig.changed.Load(); got != 2 {
		t.Errorf("running sessions were told %d times, want only the 2 seed writes", got)
	}

	// The global Admin still can.
	rig.notAdmin.Store(false)
	if rec := rig.add(t, "namespace", "monitoring", "", 0); rec.Code != http.StatusCreated {
		t.Errorf("add by the global Admin = %d: %s", rec.Code, rec.Body)
	}
}
