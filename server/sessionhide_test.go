package server

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// Hide and Archive on sessions (IMM-3326) through the real router and the
// session rig's in-memory store. The SQL itself is exercised against Postgres
// in TestHideArchiveOverPostgres (hide_archive_db_test.go). Who may archive is
// the route's permission (AgentConversations: Delete), tested in
// cmd/huddle-go over the real policy.

func (m *memConvDB) HideSession(_ context.Context, a sqlc.HideSessionParams) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.hides == nil {
		m.hides = map[string]map[pgtype.UUID]bool{}
	}
	if m.hides[a.UserID] == nil {
		m.hides[a.UserID] = map[pgtype.UUID]bool{}
	}
	m.hides[a.UserID][a.SessionID] = true
	return nil
}

func (m *memConvDB) UnhideSession(_ context.Context, a sqlc.UnhideSessionParams) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.hides[a.UserID], a.SessionID)
	return nil
}

func (m *memConvDB) ListHiddenSessionIDs(_ context.Context, a sqlc.ListHiddenSessionIDsParams) ([]pgtype.UUID, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []pgtype.UUID
	for _, id := range a.Ids {
		if m.hides[a.UserID][id] {
			out = append(out, id)
		}
	}
	return out, nil
}

func (m *memConvDB) ArchiveSession(_ context.Context, a sqlc.ArchiveSessionParams) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.archives == nil {
		m.archives = map[pgtype.UUID]string{}
	}
	if _, ok := m.archives[a.SessionID]; !ok {
		m.archives[a.SessionID] = a.ArchivedBy
	}
	return nil
}

func (m *memConvDB) UnarchiveSession(_ context.Context, id pgtype.UUID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.archives, id)
	return nil
}

func (m *memConvDB) ListArchivedSessionIDs(_ context.Context, ids []pgtype.UUID) ([]pgtype.UUID, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []pgtype.UUID
	for _, id := range ids {
		if _, ok := m.archives[id]; ok {
			out = append(out, id)
		}
	}
	return out, nil
}

// archivedLocked and hiddenLocked are the SQL's session_archives and
// session_hidden predicates. m.mu is held.
func (m *memConvDB) archivedLocked(id pgtype.UUID) bool {
	_, ok := m.archives[id]
	return ok
}

func (m *memConvDB) hiddenLocked(user string, id pgtype.UUID) bool {
	return m.hides[user][id]
}

func flagRequest(do func(method, path, body string) (int, string), method, path string) (int, map[string]bool) {
	code, body := do(method, path, "")
	out := map[string]bool{}
	_ = json.Unmarshal([]byte(body), &out)
	return code, out
}

func TestSessionHideIsPerPersonAndReversible(t *testing.T) {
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
	listed := func(do func(string, string, string) (int, string), query string) map[string]bool {
		t.Helper()
		code, body := do(http.MethodGet, convPath(ConversationsPath, rig.project, "")+query, "")
		if code != http.StatusOK {
			t.Fatalf("list = %d: %s", code, body)
		}
		var out ListConversationsOutput
		if err := json.Unmarshal([]byte(body), &out.Body); err != nil {
			t.Fatal(err)
		}
		got := map[string]bool{}
		for _, c := range out.Body.Sessions {
			got[c.ID] = c.Hidden
		}
		return got
	}
	activity := func(do func(string, string, string) (int, string), query string) map[string]bool {
		t.Helper()
		code, body := do(http.MethodGet, ActivityPath+"?project_id="+rig.project+query, "")
		if code != http.StatusOK {
			t.Fatalf("activity = %d: %s", code, body)
		}
		var out ListActivityOutput
		if err := json.Unmarshal([]byte(body), &out.Body); err != nil {
			t.Fatal(err)
		}
		got := map[string]bool{}
		for _, s := range out.Body.Sessions {
			got[s.ID] = s.Hidden
		}
		return got
	}
	hidePath := convPath(ConversationHidePath, rig.project, a)
	// Hide twice: both 200 and hidden.
	for i := 0; i < 2; i++ {
		if code, out := flagRequest(self, http.MethodPut, hidePath); code != http.StatusOK || !out["hidden"] {
			t.Fatalf("hide #%d = %d %v", i, code, out)
		}
	}
	// The hider's lists leave it out; another person's keep it.
	if got := listed(self, ""); len(got) != 1 || got[b] {
		t.Errorf("the hider's list = %v, want only b", got)
	}
	if got := activity(self, ""); len(got) != 1 {
		t.Errorf("the hider's activity = %v, want only b", got)
	}
	if got := listed(them, ""); len(got) != 2 {
		t.Errorf("another person's list = %v, want both", got)
	}
	// hidden=true brings it back, flagged; the other person's flag is false.
	if got := listed(self, "?hidden=true"); len(got) != 2 || !got[a] || got[b] {
		t.Errorf("with hidden=true: %v", got)
	}
	if got := activity(self, "&hidden=true"); len(got) != 2 || !got[a] {
		t.Errorf("activity with hidden=true: %v", got)
	}
	if got := listed(them, "?hidden=true"); got[a] {
		t.Errorf("another person sees a flag they did not set: %v", got)
	}
	// A read of a hidden session still works and says so.
	code, body := self(http.MethodGet, convPath(ConversationPath, rig.project, a), "")
	var read ConversationOutput
	if err := json.Unmarshal([]byte(body), &read.Body); err != nil || code != http.StatusOK || !read.Body.Conversation.Hidden {
		t.Errorf("read of a hidden session = %d hidden %v: %s", code, read.Body.Conversation.Hidden, body)
	}
	// The other person's unhide does not unhide it for the first.
	if code, _ := flagRequest(them, http.MethodDelete, hidePath); code != http.StatusOK {
		t.Fatalf("other unhide = %d", code)
	}
	if got := listed(self, ""); got[a] {
		t.Error("another person's unhide brought the session back")
	}
	// Unhide twice: both 200 and not hidden; the list has it again.
	for i := 0; i < 2; i++ {
		if code, out := flagRequest(self, http.MethodDelete, hidePath); code != http.StatusOK || out["hidden"] {
			t.Fatalf("unhide #%d = %d %v", i, code, out)
		}
	}
	if got := listed(self, ""); len(got) != 2 {
		t.Errorf("after unhide: %v", got)
	}
}

func TestSessionHideRefusesWhatTheCallerCannotSee(t *testing.T) {
	rig := newActivityRig(t, nil)
	self := func(method, path, body string) (int, string) {
		rec := rig.do(t, method, path, body)
		return rec.Code, rec.Body.String()
	}
	elsewhere := rig.stored(t, rig.other, SessionIdle, "m", activityT0)
	for _, m := range []string{http.MethodPut, http.MethodDelete} {
		if code, _ := flagRequest(self, m, convPath(ConversationHidePath, rig.project, elsewhere)); code != http.StatusNotFound {
			t.Errorf("%s of another project's session = %d, want 404", m, code)
		}
		if code, _ := flagRequest(self, m, convPath(ConversationArchivePath, rig.project, elsewhere)); code != http.StatusNotFound {
			t.Errorf("archive %s of another project's session = %d, want 404", m, code)
		}
	}
	if n := len(rig.db.hides[testSub]) + len(rig.db.archives); n != 0 {
		t.Errorf("a refused call stored %d", n)
	}
}

func TestSessionArchiveHidesFromEveryoneAndStillReads(t *testing.T) {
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
	a := rig.stored(t, rig.project, SessionRunning, "m", activityT0)
	b := rig.stored(t, rig.project, SessionIdle, "m", activityT0.Add(1))
	ids := func(do func(string, string, string) (int, string), path string) map[string]bool {
		t.Helper()
		code, body := do(http.MethodGet, path, "")
		if code != http.StatusOK {
			t.Fatalf("%s = %d: %s", path, code, body)
		}
		var out struct {
			Conversations []Conversation    `json:"conversations"`
			Sessions      []ActivitySession `json:"sessions"`
		}
		if err := json.Unmarshal([]byte(body), &out); err != nil {
			t.Fatal(err)
		}
		got := map[string]bool{}
		for _, c := range out.Conversations {
			got[c.ID] = c.Archived
		}
		for _, c := range out.Sessions {
			got[c.ID] = c.Archived
		}
		return got
	}
	archive := convPath(ConversationArchivePath, rig.project, a)
	for i := 0; i < 2; i++ {
		if code, out := flagRequest(self, http.MethodPut, archive); code != http.StatusOK || !out["archived"] {
			t.Fatalf("archive #%d = %d %v", i, code, out)
		}
	}
	if who := rig.db.archives[mustUUID(t, a)]; who != testSub {
		t.Errorf("archived_by = %q, want %q", who, testSub)
	}
	list := convPath(ConversationsPath, rig.project, "")
	for name, do := range map[string]func(string, string, string) (int, string){"archiver": self, "other": them} {
		if got := ids(do, list); len(got) != 1 || got[a] {
			t.Errorf("%s: the project list = %v, want only b", name, got)
		}
		if got := ids(do, list+"?archived=true"); len(got) != 2 || !got[a] || got[b] {
			t.Errorf("%s: with archived=true = %v", name, got)
		}
	}
	// The Activity listing (the caller reads it everywhere) leaves it out too, and counts it out.
	if got := ids(self, ActivityPath+"?project_id="+rig.project); len(got) != 1 || got[a] {
		t.Errorf("activity = %v, want only b", got)
	}
	if got := ids(self, ActivityPath+"?project_id="+rig.project+"&archived=true"); len(got) != 2 || !got[a] {
		t.Errorf("activity with archived=true = %v", got)
	}
	if c := rig.listWithCounts(t, "&project_id="+rig.project); c.Body.Counts == nil || c.Body.Counts.Running != 0 || c.Body.Counts.Idle != 1 {
		t.Errorf("counts include the archived session: %+v", c.Body.Counts)
	}
	// A single archived session is still read, flagged, and keeps running.
	code, body := self(http.MethodGet, convPath(ConversationPath, rig.project, a), "")
	var read ConversationOutput
	if err := json.Unmarshal([]byte(body), &read.Body); err != nil || code != http.StatusOK || !read.Body.Conversation.Archived {
		t.Errorf("read of an archived session = %d archived %v: %s", code, read.Body.Conversation.Archived, body)
	}
	if st := rig.db.convs[mustUUID(t, a)].Status; st != SessionRunning {
		t.Errorf("archiving changed the status to %s", st)
	}
	// Unarchive, twice: back in every list.
	for i := 0; i < 2; i++ {
		if code, out := flagRequest(self, http.MethodDelete, archive); code != http.StatusOK || out["archived"] {
			t.Fatalf("unarchive #%d = %d %v", i, code, out)
		}
	}
	if got := ids(them, list); len(got) != 2 {
		t.Errorf("after unarchive: %v", got)
	}
}
