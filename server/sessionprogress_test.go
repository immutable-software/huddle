package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

type fakeProgressStore struct {
	set     []sqlc.SetSessionProgressParams
	cleared int
	rows    int64
	err     error
}

func (f *fakeProgressStore) SetSessionProgress(_ context.Context, a sqlc.SetSessionProgressParams) (sqlc.SessionProgress, error) {
	if f.err != nil {
		return sqlc.SessionProgress{}, f.err
	}
	f.set = append(f.set, a)
	return sqlc.SessionProgress{SessionID: a.SessionID, Title: a.Title, Done: a.Done, Total: a.Total, Percent: a.Percent}, nil
}

func (f *fakeProgressStore) ClearSessionProgress(context.Context, pgtype.UUID) (int64, error) {
	f.cleared++
	return f.rows, f.err
}

func progressCall(h *HuddleProgress, tool, args string) BuiltinMCPResult {
	return h.Call(context.Background(), BuiltinMCPCall{Tool: tool, Args: args})
}

func TestProgressSetValidation(t *testing.T) {
	long := strings.Repeat("x", 101)
	cases := []struct {
		name, args, want string // want: refusal text fragment, "" for accepted
	}{
		{"discrete", `{"title":"IMM-1 Epic","done":9,"total":17}`, ""},
		{"zero done", `{"title":"t","done":0,"total":5}`, ""},
		{"all done", `{"title":"t","done":5,"total":5}`, ""},
		{"percent", `{"title":"t","percent":53}`, ""},
		{"percent 0 and 100", `{"title":"t","percent":100}`, ""},
		{"title at limit", `{"title":"` + strings.Repeat("x", 100) + `","percent":1}`, ""},
		{"no title", `{"percent":1}`, "title is required"},
		{"blank title", `{"title":"  ","percent":1}`, "title must not be empty"},
		{"long title", `{"title":"` + long + `","percent":1}`, "at most 100"},
		{"control in title", `{"title":"a\nb","percent":1}`, "control character"},
		{"done over total", `{"title":"t","done":6,"total":5}`, "from 0 to total"},
		{"negative done", `{"title":"t","done":-1,"total":5}`, "from 0 to total"},
		{"zero total", `{"title":"t","done":0,"total":0}`, "total must be from 1"},
		{"fractional", `{"title":"t","done":1.5,"total":5}`, "whole number"},
		{"done alone", `{"title":"t","done":1}`, "together"},
		{"both shapes", `{"title":"t","done":1,"total":2,"percent":50}`, "not both"},
		{"percent over", `{"title":"t","percent":101}`, "0 to 100"},
		{"percent negative", `{"title":"t","percent":-1}`, "0 to 100"},
		{"no value", `{"title":"t"}`, "give done and total, or percent"},
		{"unknown field", `{"title":"t","percent":1,"x":1}`, "not valid"},
		{"not an object", `[1]`, "not valid"},
	}
	for _, c := range cases {
		st := &fakeProgressStore{}
		res := progressCall(NewHuddleProgress(st, nil), HuddleProgressToolSet, c.args)
		if c.want == "" {
			if res.IsError || len(st.set) != 1 || res.NoticeCode != NoticeProgressChanged {
				t.Errorf("%s: res %+v stored %d, want accepted with a notice", c.name, res, len(st.set))
			}
			continue
		}
		if !res.IsError || !strings.Contains(res.Text, c.want) || len(st.set) != 0 {
			t.Errorf("%s: res %+v stored %d, want a refusal containing %q and nothing stored", c.name, res, len(st.set), c.want)
		}
	}
}

func TestProgressSetStoresAndWords(t *testing.T) {
	st := &fakeProgressStore{}
	h := NewHuddleProgress(st, nil)
	res := progressCall(h, HuddleProgressToolSet, `{"title":" IMM-3188 Editor ","done":9,"total":17}`)
	if res.IsError || !strings.Contains(res.Notice, "IMM-3188 Editor, 9 of 17") {
		t.Fatalf("res = %+v", res)
	}
	p := st.set[0]
	if p.Title != "IMM-3188 Editor" || p.Done.Int32 != 9 || p.Total.Int32 != 17 || p.Percent.Valid {
		t.Errorf("stored %+v", p)
	}
	res = progressCall(h, HuddleProgressToolSet, `{"title":"G","percent":53}`)
	if !strings.Contains(res.Notice, "53%") || st.set[1].Done.Valid {
		t.Errorf("percent: %+v %+v", res, st.set[1])
	}
}

func TestProgressFromRow(t *testing.T) {
	d := progressFromRow(sqlc.SessionProgress{Title: "t", Done: pgtype.Int4{Int32: 9, Valid: true}, Total: pgtype.Int4{Int32: 17, Valid: true}})
	if *d.Done != 9 || *d.Total != 17 || d.Percent != 52 || d.Label != "9 of 17" {
		t.Errorf("discrete: %+v", d)
	}
	p := progressFromRow(sqlc.SessionProgress{Title: "t", Percent: pgtype.Int4{Int32: 53, Valid: true}})
	if p.Done != nil || p.Total != nil || p.Percent != 53 || p.Label != "53%" {
		t.Errorf("percent: %+v", p)
	}
}

func TestProgressClearAndStoreFailure(t *testing.T) {
	st := &fakeProgressStore{rows: 1}
	h := NewHuddleProgress(st, nil)
	if res := progressCall(h, HuddleProgressToolClear, `{}`); res.IsError || res.NoticeCode != NoticeProgressChanged {
		t.Errorf("clear: %+v", res)
	}
	st.rows = 0
	if res := progressCall(h, HuddleProgressToolClear, `{}`); res.IsError || res.Notice != "" {
		t.Errorf("clear of none stores no notice: %+v", res)
	}
	st.err = errors.New("db down")
	if res := progressCall(h, HuddleProgressToolSet, `{"title":"t","percent":1}`); !res.IsError || strings.Contains(res.Text, "db down") {
		t.Errorf("a store failure is a plain refusal: %+v", res)
	}
	if res := progressCall(h, "nope", `{}`); !res.IsError {
		t.Errorf("unknown tool: %+v", res)
	}
}

func TestProgressServerListsItsTools(t *testing.T) {
	h := NewHuddleProgress(&fakeProgressStore{}, nil)
	if on, err := h.Enabled(context.Background(), pgtype.UUID{}); !on || err != nil {
		t.Fatalf("Enabled = %v %v", on, err)
	}
	raw, err := h.List(context.Background(), pgtype.UUID{})
	if err != nil {
		t.Fatal(err)
	}
	infos, why := parseMCPToolInfos([]byte(raw))
	if why != "" || len(infos) != 2 || infos[0].Name != "progress_set" || infos[1].Name != "progress_clear" {
		t.Errorf("tools = %+v %q", infos, why)
	}
	if !isBuiltinMCPName(HuddleProgressServer) {
		t.Error("huddle_progress is not reserved")
	}
}

func (m *memConvDB) GetSessionProgress(_ context.Context, id pgtype.UUID) (sqlc.SessionProgress, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p, ok := m.progress[id]; ok {
		return p, nil
	}
	return sqlc.SessionProgress{}, pgx.ErrNoRows
}

func (m *memConvDB) putProgress(p sqlc.SessionProgress) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.progress == nil {
		m.progress = map[pgtype.UUID]sqlc.SessionProgress{}
	}
	m.progress[p.SessionID] = p
}

// TestGetProgressReadsTheStoredGauge: GET answers null for a session with none,
// then the stored gauge (the state a reload reads), and a non-participant is
// refused.
func TestGetProgressReadsTheStoredGauge(t *testing.T) {
	t.Parallel()
	rig, c := goalRig(t)
	get := func() (int, *SessionProgress) {
		rec := rig.do(t, http.MethodGet, convPath(ConversationProgressPath, rig.project, c.ID), "")
		var out SessionProgressOutput
		_ = json.Unmarshal(rec.Body.Bytes(), &out.Body)
		return rec.Code, out.Body.Progress
	}
	if code, p := get(); code != http.StatusOK || p != nil {
		t.Fatalf("no gauge: %d %+v", code, p)
	}
	var sid pgtype.UUID
	if err := sid.Scan(c.ID); err != nil {
		t.Fatal(err)
	}
	rig.db.putProgress(sqlc.SessionProgress{SessionID: sid, Title: "IMM-3188 Editor", Done: pgtype.Int4{Int32: 9, Valid: true}, Total: pgtype.Int4{Int32: 17, Valid: true}})
	code, p := get()
	if code != http.StatusOK || p == nil || p.Title != "IMM-3188 Editor" || p.Label != "9 of 17" || p.Percent != 52 {
		t.Errorf("stored gauge: %d %+v", code, p)
	}
	rig.authz.set(grantsIn(rig.project))
	if code, _ := get(); code != http.StatusForbidden {
		t.Errorf("without AgentMessages: Read = %d, want 403", code)
	}
}
