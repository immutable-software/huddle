package server

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// Session pins (IMM-3299) through the real router and the session rig's
// in-memory store. The SQL itself is exercised against Postgres in
// TestPinsOverPostgres (pin_db_test.go).

func (m *memConvDB) PinSession(_ context.Context, a sqlc.PinSessionParams) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pins == nil {
		m.pins = map[string]map[pgtype.UUID]bool{}
	}
	if m.pins[a.UserID] == nil {
		m.pins[a.UserID] = map[pgtype.UUID]bool{}
	}
	m.pins[a.UserID][a.SessionID] = true
	return nil
}

func (m *memConvDB) UnpinSession(_ context.Context, a sqlc.UnpinSessionParams) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.pins[a.UserID], a.SessionID)
	return nil
}

func (m *memConvDB) ListPinnedSessionIDs(_ context.Context, a sqlc.ListPinnedSessionIDsParams) ([]pgtype.UUID, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []pgtype.UUID
	for _, id := range a.Ids {
		if m.pins[a.UserID][id] {
			out = append(out, id)
		}
	}
	return out, nil
}

// ListPinnedWorkflowRunIDs: the session rig has no workflow runs, so none is pinned (IMM-3300, the Activity listing's run pins).
func (m *memConvDB) ListPinnedWorkflowRunIDs(_ context.Context, _ sqlc.ListPinnedWorkflowRunIDsParams) ([]pgtype.UUID, error) {
	return nil, nil
}

func pinRequest(do func(method, path, body string) (int, string), method, project, id string) (int, bool) {
	code, body := do(method, convPath(ConversationPinPath, project, id), "")
	var out struct {
		Pinned bool `json:"pinned"`
	}
	_ = json.Unmarshal([]byte(body), &out)
	return code, out.Pinned
}

func TestSessionPinsArePerPerson(t *testing.T) {
	rig := newActivityRig(t, nil)
	other := rig.asOther(t)
	self := func(method, path, body string) (int, string) {
		rec := rig.do(t, method, path, body)
		return rec.Code, rec.Body.String()
	}
	them := func(method, path, body string) (int, string) {
		rec := other(method, path, body)
		return rec.Code, rec.Body.String()
	}
	a := rig.stored(t, rig.project, SessionIdle, "m", activityT0)
	b := rig.stored(t, rig.project, SessionIdle, "m", activityT0.Add(1))
	pinnedOf := func(do func(string, string, string) (int, string), id string) bool {
		t.Helper()
		code, body := do(http.MethodGet, convPath(ConversationPath, rig.project, id), "")
		if code != http.StatusOK {
			t.Fatalf("get %s = %d: %s", id, code, body)
		}
		var out ConversationOutput
		if err := json.Unmarshal([]byte(body), &out.Body); err != nil {
			t.Fatal(err)
		}
		return out.Body.Conversation.Pinned
	}
	listed := func(do func(string, string, string) (int, string)) map[string]bool {
		t.Helper()
		code, body := do(http.MethodGet, convPath(ConversationsPath, rig.project, ""), "")
		if code != http.StatusOK {
			t.Fatalf("list = %d: %s", code, body)
		}
		var out ListConversationsOutput
		if err := json.Unmarshal([]byte(body), &out.Body); err != nil {
			t.Fatal(err)
		}
		got := map[string]bool{}
		for _, c := range out.Body.Sessions {
			got[c.ID] = c.Pinned
		}
		return got
	}

	if got := listed(self); len(got) != 2 || got[a] || got[b] {
		t.Fatalf("before pinning: %v", got)
	}
	// Pin, and pin again: both 200 and pinned.
	for i := 0; i < 2; i++ {
		if code, pinned := pinRequest(self, http.MethodPut, rig.project, a); code != http.StatusOK || !pinned {
			t.Fatalf("pin #%d = %d pinned %v", i, code, pinned)
		}
	}
	if got := listed(self); !got[a] || got[b] {
		t.Errorf("the pinner's list: %v, want only a pinned", got)
	}
	if !pinnedOf(self, a) || pinnedOf(self, b) {
		t.Error("the read does not agree with the list")
	}
	// Another person sees none of it, and their own pin is theirs.
	if got := listed(them); got[a] || got[b] {
		t.Errorf("another person's list shows the pin: %v", got)
	}
	if code, pinned := pinRequest(them, http.MethodPut, rig.project, b); code != http.StatusOK || !pinned {
		t.Fatalf("other pin = %d %v", code, pinned)
	}
	if got := listed(self); !got[a] || got[b] {
		t.Errorf("the other person's pin leaked: %v", got)
	}
	if got := listed(them); got[a] || !got[b] {
		t.Errorf("the other person's list: %v, want only b", got)
	}
	// Unpin by the other person does not touch the first person's pin.
	if code, pinned := pinRequest(them, http.MethodDelete, rig.project, a); code != http.StatusOK || pinned {
		t.Fatalf("other unpin of a = %d %v", code, pinned)
	}
	if !pinnedOf(self, a) {
		t.Error("another person's unpin removed the pin")
	}
	// Unpin twice: both 200 and unpinned.
	for i := 0; i < 2; i++ {
		if code, pinned := pinRequest(self, http.MethodDelete, rig.project, a); code != http.StatusOK || pinned {
			t.Fatalf("unpin #%d = %d pinned %v", i, code, pinned)
		}
	}
	if pinnedOf(self, a) {
		t.Error("still pinned after unpin")
	}
	// Unpinning something never pinned is fine too.
	if code, _ := pinRequest(self, http.MethodDelete, rig.project, b); code != http.StatusOK {
		t.Errorf("unpin of an unpinned = %d", code)
	}
}

func TestSessionPinRefusesWhatTheCallerCannotSee(t *testing.T) {
	rig := newActivityRig(t, nil)
	self := func(method, path, body string) (int, string) {
		rec := rig.do(t, method, path, body)
		return rec.Code, rec.Body.String()
	}
	elsewhere := rig.stored(t, rig.other, SessionIdle, "m", activityT0)
	here := rig.stored(t, rig.project, SessionIdle, "m", activityT0)
	// A session of another project through this project's route: 404, no pin.
	for _, m := range []string{http.MethodPut, http.MethodDelete} {
		if code, _ := pinRequest(self, m, rig.project, elsewhere); code != http.StatusNotFound {
			t.Errorf("%s of another project's session = %d, want 404", m, code)
		}
	}
	if n := len(rig.db.pins[testSub]); n != 0 {
		t.Errorf("a refused pin was stored: %d", n)
	}
	// An unknown id: 404.
	if code, _ := pinRequest(self, http.MethodPut, rig.project, "00000000-0000-4000-8000-000000000001"); code != http.StatusNotFound {
		t.Errorf("unknown session = %d, want 404", code)
	}
	// A caller without the read permission in the project is refused.
	rig.authz.set(grantsIn(rig.other, convRead))
	if code, _ := pinRequest(self, http.MethodPut, rig.project, here); code != http.StatusForbidden && code != http.StatusNotFound {
		t.Errorf("without read = %d, want 403 or 404", code)
	}
	if n := len(rig.db.pins[testSub]); n != 0 {
		t.Errorf("a refused pin was stored: %d", n)
	}
}
