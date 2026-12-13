package server

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// IMM-3303: last_message, linked_issue and participant_ids on the session
// lists and the session read.

// ListSessionRowData is the query's, over the fake's messages and participants:
// the last non-empty message whose author is not a sub-agent, and the joined
// participants, owner first, then by joined_at and id, at most 5.
func (m *memConvDB) ListSessionRowData(_ context.Context, ids []pgtype.UUID) ([]sqlc.ListSessionRowDataRow, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rowDataReads++
	if m.failRowData {
		return nil, errStoreDown
	}
	var out []sqlc.ListSessionRowDataRow
	for _, id := range ids {
		row := sqlc.ListSessionRowDataRow{SessionID: id, ParticipantIds: []string{}}
		var best int32
		for _, msg := range m.messages[id] {
			if !strings.HasPrefix(msg.CreatedBy, "subagent:") && msg.Prompt != "" && msg.N > best {
				best = msg.N
				row.LastMessage = string([]rune(msg.Prompt)[:min(len([]rune(msg.Prompt)), 1000)])
			}
		}
		var ps []sqlc.SessionParticipant
		for k, p := range m.participants {
			if k.id == id && p.State == ParticipantJoined {
				ps = append(ps, p)
			}
		}
		sort.Slice(ps, func(i, j int) bool {
			if (ps[i].Role == ParticipantOwner) != (ps[j].Role == ParticipantOwner) {
				return ps[i].Role == ParticipantOwner
			}
			if !ps[i].JoinedAt.Time.Equal(ps[j].JoinedAt.Time) {
				return ps[i].JoinedAt.Time.Before(ps[j].JoinedAt.Time)
			}
			return ps[i].UserID < ps[j].UserID
		})
		for i, p := range ps {
			if i == 5 {
				break
			}
			row.ParticipantIds = append(row.ParticipantIds, p.UserID)
		}
		out = append(out, row)
	}
	return out, nil
}

func TestLinkedIssueFromBranch(t *testing.T) {
	t.Parallel()
	for branch, want := range map[string]string{
		"fix/imm-1234-slug":        "IMM-1234",
		"feat/IMM-7":               "IMM-7",
		"feat/Imm-42_thing":        "IMM-42",
		"chore/ab-9.x":             "AB-9",
		"fix/imm-1234abc":          "",
		"fix/imm-x-1234":           "",
		"fix/the-imm-1234":         "",
		"imm-1234-slug":            "",
		"":                         "",
		"fix/":                     "",
		"fix/-1234":                "",
		"fix/imm1234":              "",
		"huddle/0b6f3c1e-aaaa-bbb": "",
		"fix/IMM-12/more":          "IMM-12",
		"user/andrew/imm-5-x":      "",
	} {
		got := linkedIssueFromBranch(branch)
		switch {
		case want == "" && got != nil:
			t.Errorf("%q: got %+v, want none", branch, got)
		case want != "" && (got == nil || got.Key != want || got.URL != ""):
			t.Errorf("%q: got %+v, want key %s and no url", branch, got, want)
		}
	}
}

func TestLastMessageText(t *testing.T) {
	t.Parallel()
	if got := lastMessageText("  fix the\n\nbug \t now "); got != "fix the bug now" {
		t.Errorf("whitespace: %q", got)
	}
	long := strings.Repeat("é", 250)
	got := lastMessageText(long)
	if r := []rune(got); len(r) != maxLastMessageRunes || got != strings.Repeat("é", 200) {
		t.Errorf("cut: %d runes", len(r))
	}
	// Exactly the bound is kept whole; a multi-byte rune is never split.
	if got := lastMessageText(strings.Repeat("世", 200)); len([]rune(got)) != 200 {
		t.Errorf("at the bound: %d runes", len([]rune(got)))
	}
	if lastMessageText(" \n ") != "" {
		t.Error("blank must be empty")
	}
}

func (rig *activityRig) rowDataFixture(t *testing.T) string {
	t.Helper()
	id := rig.stored(t, rig.project, SessionIdle, "claude-test", activityT0)
	u := mustUUID(t, id)
	rig.db.mu.Lock()
	defer rig.db.mu.Unlock()
	rig.db.branches = map[pgtype.UUID]string{u: "fix/imm-3303-row-data"}
	rig.db.messages = map[pgtype.UUID][]sqlc.SessionMessage{u: {
		{SessionID: u, N: 1, Prompt: "first", CreatedBy: "alice"},
		{SessionID: u, N: 2, Prompt: "the person's last\nwords " + strings.Repeat("x", 300), CreatedBy: "bob"},
		{SessionID: u, N: 3, Prompt: "sub-agent result card", CreatedBy: "subagent:" + id},
	}}
	rig.db.participants = map[readKey]sqlc.SessionParticipant{}
	join := func(user, role string, at int) {
		ts := pgtype.Timestamptz{Time: activityT0.Add(time.Duration(at) * time.Second), Valid: true}
		rig.db.participants[readKey{user, u}] = sqlc.SessionParticipant{SessionID: u, UserID: user, Role: role, State: ParticipantJoined, InvitedAt: ts, JoinedAt: ts}
	}
	// Seven joined (the owner joined first, "zed" is the owner and sorts last by id),
	// one invited and one who left: only the joined count, owner first, at most 5.
	join("zed", ParticipantOwner, 0)
	for i, user := range []string{"p6", "p5", "p4", "p3", "p2", "p1"} {
		join(user, ParticipantRoleMember, 6-i)
	}
	rig.db.participants[readKey{"pending", u}] = sqlc.SessionParticipant{SessionID: u, UserID: "pending", Role: ParticipantRoleMember, State: ParticipantInvited}
	return id
}

func wantRowData(t *testing.T, msg string, issue *SessionIssue, ids []string) {
	t.Helper()
	if want := "the person's last words " + strings.Repeat("x", 200-len("the person's last words ")); msg != want {
		t.Errorf("last_message = %q (%d runes)", msg, len([]rune(msg)))
	}
	if issue == nil || issue.Key != "IMM-3303" || issue.URL != "" {
		t.Errorf("linked_issue = %+v", issue)
	}
	// p1 joined at 1s, p2 at 2s, ... the owner first.
	if want := []string{"zed", "p1", "p2", "p3", "p4"}; !slices.Equal(ids, want) {
		t.Errorf("participant_ids = %v, want %v", ids, want)
	}
}

func TestRowDataOnActivityAndProjectListing(t *testing.T) {
	t.Parallel()
	rig := newActivityRig(t, &sessionPlan{})
	id := rig.rowDataFixture(t)
	other := rig.stored(t, rig.project, SessionIdle, "claude-test", activityT0.Add(time.Second))
	rig.db.mu.Lock()
	rig.db.rowDataReads = 0
	rig.db.mu.Unlock()

	var got *ActivitySession
	var bare *ActivitySession
	ss := rig.list(t, "?status=idle")
	for i := range ss {
		switch ss[i].ID {
		case id:
			got = &ss[i]
		case other:
			bare = &ss[i]
		}
	}
	if got == nil || bare == nil {
		t.Fatalf("sessions missing: %+v", ss)
	}
	wantRowData(t, got.LastMessage, got.LinkedIssue, got.ParticipantIDs)
	if bare.LastMessage != "" || bare.LinkedIssue != nil || len(bare.ParticipantIDs) != 0 {
		t.Errorf("a session with nothing has row data: %+v", bare)
	}
	rig.db.mu.Lock()
	reads := rig.db.rowDataReads
	rig.db.mu.Unlock()
	if reads != 1 {
		t.Errorf("Activity row data reads = %d for a page of %d, want 1", reads, len(ss))
	}

	rig.db.mu.Lock()
	rig.db.rowDataReads = 0
	rig.db.mu.Unlock()
	var found bool
	cs := rig.listProject(t)
	for _, c := range cs {
		if c.ID == id {
			found = true
			wantRowData(t, c.LastMessage, c.LinkedIssue, c.ParticipantIDs)
		}
	}
	if !found {
		t.Fatalf("project listing lacks %s: %+v", id, cs)
	}
	rig.db.mu.Lock()
	reads = rig.db.rowDataReads
	rig.db.mu.Unlock()
	if reads != 1 {
		t.Errorf("project listing row data reads = %d, want 1", reads)
	}
}

func TestRowDataOnSessionRead(t *testing.T) {
	t.Parallel()
	rig := newActivityRig(t, &sessionPlan{})
	id := rig.rowDataFixture(t)
	rec := rig.do(t, http.MethodGet, convPath(ConversationPath, rig.project, id), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("read = %d: %s", rec.Code, rec.Body)
	}
	var out ConversationOutput
	if err := json.Unmarshal(rec.Body.Bytes(), &out.Body); err != nil {
		t.Fatal(err)
	}
	c := out.Body.Conversation
	wantRowData(t, c.LastMessage, c.LinkedIssue, c.ParticipantIDs)
}

// A store that cannot read the row data fails the listing loudly.
func TestRowDataReadFailureFailsTheListing(t *testing.T) {
	t.Parallel()
	rig := newActivityRig(t, &sessionPlan{})
	rig.stored(t, rig.project, SessionIdle, "claude-test", activityT0)
	rig.db.mu.Lock()
	rig.db.failRowData = true
	rig.db.mu.Unlock()
	if rec := rig.do(t, http.MethodGet, ActivityPath+"?status=idle", ""); rec.Code != http.StatusInternalServerError {
		t.Fatalf("Activity = %d: %s", rec.Code, rec.Body)
	}
	if rec := rig.do(t, http.MethodGet, convPath(ConversationsPath, rig.project, ""), ""); rec.Code != http.StatusInternalServerError {
		t.Fatalf("list = %d: %s", rec.Code, rec.Body)
	}
}

// A session only its starter is in carries no participant_ids: created_by says
// it (and the /conversations list stays as it was, TestConversationRoutesAreUnchanged).
func TestRowParticipantsOmitsTheLoneStarter(t *testing.T) {
	t.Parallel()
	if got := rowParticipants([]string{"a"}, "a"); got != nil {
		t.Errorf("lone starter: %v", got)
	}
	if got := rowParticipants([]string{"a", "b"}, "a"); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("two people: %v", got)
	}
	if got := rowParticipants([]string{"b"}, "a"); !slices.Equal(got, []string{"b"}) {
		t.Errorf("another person alone: %v", got)
	}
	if got := rowParticipants(nil, "a"); got != nil {
		t.Errorf("none: %v", got)
	}
}
