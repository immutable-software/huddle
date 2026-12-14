package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// Messages the agent never receives (IMM-3353).

const notSentPeer = "someone-joined"

// notSentRig is a subscription rig with a conversation on the owner's
// (testSub's) subscription whose first turn completed, and notSentPeer a
// joined participant; ctx is notSentPeer's.
func notSentRig(t *testing.T) (*convAPIRig, Conversation, context.Context) {
	t.Helper()
	rig, _ := newSubRig(t)
	res, c := rig.createOnSubscription(t, subMine, "sonnet")
	if res.code != http.StatusCreated {
		t.Fatalf("create = %d: %s", res.code, res.body)
	}
	rig.waitTurns(t, c.ID, 1)
	rig.db.setParticipant(sqlc.SessionParticipant{SessionID: mustUUID(t, c.ID), UserID: notSentPeer, Role: ParticipantRoleMember, State: ParticipantJoined})
	return rig, c, noteRequestSession(context.Background(), &Session{UserID: notSentPeer})
}

func peerSend(ctx context.Context, rig *convAPIRig, id, text, key string) (*SendConversationMessageOutput, error) {
	in := &SendConversationMessageInput{ProjectID: rig.project, SessionID: id}
	in.Body.Message = text
	in.Body.IdempotencyKey = key
	return rig.api.sendMessage(ctx, in)
}

// harnessPrompts is every prompt every launch of the rig was sent.
func harnessPrompts(rig *convAPIRig) []string {
	var out []string
	for _, s := range rig.launcher.all() {
		out = append(out, s.promptList()...)
	}
	return out
}

func checkNotSent(t *testing.T, m ConversationMessage, n int) {
	t.Helper()
	if m.N != n || m.AgentDelivery != AgentDeliveryNotSent || m.AgentDeliveryReason != NotSentSubscriptionOwnerOnly ||
		m.Queued || m.TurnID != "" || m.CompletedAt == nil || m.CreatedBy != notSentPeer {
		t.Fatalf("message = %+v, want n %d not sent to the agent, settled, by the participant", m, n)
	}
}

func storedMessage(rig *convAPIRig, id pgtype.UUID, n int32) (sqlc.SessionMessage, bool) {
	rig.db.mu.Lock()
	defer rig.db.mu.Unlock()
	for _, m := range rig.db.messages[id] {
		if m.N == n {
			return m, true
		}
	}
	return sqlc.SessionMessage{}, false
}

// TestNotSentWhileLive: with the run in flight, a participant who may not run
// the model gets 201 and a message marked not sent; the run stores it under the
// next n and shows it in order, never sends it, and the owner's next message
// numbers after it and is the only one the harness gets.
func TestNotSentWhileLive(t *testing.T) {
	t.Parallel()
	rig, c, ctx := notSentRig(t)
	id := mustUUID(t, c.ID)
	if rig.api.runner.activeSession(c.ID) == nil {
		t.Fatal("the run is not live")
	}
	out, err := peerSend(ctx, rig, c.ID, "can I use this?", "")
	if err != nil {
		t.Fatalf("participant send = %v, want posted", err)
	}
	if out.Status != http.StatusCreated {
		t.Errorf("status = %d, want 201", out.Status)
	}
	checkNotSent(t, out.Body.Message, 2)
	waitUntil(t, "the message stored", func() bool { _, ok := storedMessage(rig, id, 2); return ok })
	if m, _ := storedMessage(rig, id, 2); m.Queued || m.AgentDelivery != AgentDeliveryNotSent || !m.CompletedAt.Valid {
		t.Errorf("stored = %+v, want settled and not sent", m)
	}
	got := rig.get(t, c.ID).Body.Messages
	if len(got) != 2 || got[1].N != 2 || got[1].AgentDelivery != AgentDeliveryNotSent {
		t.Fatalf("messages = %+v, want the participant's second, not sent", got)
	}

	// The owner's next message is n 3, and the harness gets only it.
	if rec := rig.send(t, c.ID, "go on"); rec.Code != http.StatusAccepted {
		t.Fatalf("owner send = %d %s", rec.Code, rec.Body)
	}
	rig.waitTurns(t, c.ID, 3) // two turns and the settled message
	ps := harnessPrompts(rig)
	if len(ps) != 2 || !strings.Contains(ps[1], "-3|") {
		t.Fatalf("harness prompts = %q, want the first and the owner's n 3", ps)
	}
	for _, p := range ps {
		if strings.Contains(p, "can I use this?") {
			t.Fatalf("the harness got the message not sent to the agent: %q", ps)
		}
	}
	got = rig.get(t, c.ID).Body.Messages
	for i, m := range got {
		if m.N != i+1 {
			t.Fatalf("messages out of order: %+v", got)
		}
	}
}

// TestNotSentWhileIdleNeverDelivered: on an idle session with no run, the
// message is stored without a launch; the server's own resume of queued
// messages finds nothing to send, and the owner's resume sends only the
// owner's message, never the stored one. A repeat with the idempotency key
// replays it.
func TestNotSentWhileIdleNeverDelivered(t *testing.T) {
	t.Parallel()
	rig, c, ctx := notSentRig(t)
	id := mustUUID(t, c.ID)
	rig.endIdle(t, c.ID, 0)
	launches := len(rig.launcher.all())

	out, err := peerSend(ctx, rig, c.ID, "chat only", "k-1")
	if err != nil {
		t.Fatalf("participant send = %v", err)
	}
	if out.Status != http.StatusCreated {
		t.Errorf("status = %d, want 201", out.Status)
	}
	checkNotSent(t, out.Body.Message, 2)
	if n := len(rig.launcher.all()); n != launches {
		t.Fatalf("%d launches after a message not sent to the agent, want %d", n, launches)
	}
	if st := rig.get(t, c.ID).Body.Conversation.Status; st != SessionIdle {
		t.Errorf("status = %q, want idle", st)
	}
	if m, ok := storedMessage(rig, id, 2); !ok || m.Queued || m.AgentDelivery != AgentDeliveryNotSent || m.AgentDeliveryReason != NotSentSubscriptionOwnerOnly {
		t.Fatalf("stored = %+v (%v)", m, ok)
	}
	// The repeat replays and stores nothing new.
	again, err := peerSend(ctx, rig, c.ID, "chat only", "k-1")
	if err != nil || !again.Body.Replayed || again.Body.Message.N != 2 {
		t.Fatalf("repeat = %+v, %v, want the same message replayed", again, err)
	}
	rig.db.mu.Lock()
	stored := len(rig.db.messages[id])
	rig.db.mu.Unlock()
	if stored != 2 {
		t.Fatalf("%d stored messages, want 2", stored)
	}

	// The server's automatic resume (by "", text "") has nothing to send.
	row := rig.db.convs[id]
	if _, _, err := rig.api.resume(context.Background(), row, "", "", nil, nil, false, keyedSend{}); !errors.Is(err, errNothingQueued) {
		t.Fatalf("automatic resume = %v, want nothing queued", err)
	}
	if n := len(rig.launcher.all()); n != launches {
		t.Fatalf("%d launches after the automatic resume, want %d", n, launches)
	}

	// The owner resumes: the harness gets the owner's message, n 3, only.
	if rec := rig.send(t, c.ID, "carry on"); rec.Code != http.StatusAccepted {
		t.Fatalf("owner resume = %d %s", rec.Code, rec.Body)
	}
	waitUntil(t, "relaunched", func() bool { return len(rig.launcher.all()) == launches+1 })
	rig.waitTurns(t, c.ID, 3)
	resumed := rig.launcher.all()[launches].promptList()
	if len(resumed) != 1 || !strings.Contains(resumed[0], "-3|") || !strings.Contains(resumed[0], "carry on") {
		t.Fatalf("resumed launch's prompts = %q, want only the owner's n 3", resumed)
	}
	for _, p := range harnessPrompts(rig) {
		if strings.Contains(p, "chat only") {
			t.Fatalf("the harness got the message not sent to the agent: %q", p)
		}
	}
	r := rig.api.runner.activeSession(c.ID)
	if r == nil {
		t.Fatal("no run after the resume")
	}
	r.mu.Lock()
	for _, p := range r.prompts {
		if p.n == 2 {
			r.mu.Unlock()
			t.Fatal("the resumed run holds the message not sent to the agent as a prompt")
		}
	}
	r.mu.Unlock()
	// It cannot be moved up or sent now either.
	if _, err := r.processNext(2); !errors.Is(err, errMessageNotQueued) {
		t.Errorf("process next of it = %v, want not queued", err)
	}
}

// TestNotSentOverHTTP: the route answers 201 with agent_delivery not_sent for a
// joined participant who is not the subscription's owner.
func TestNotSentOverHTTP(t *testing.T) {
	t.Parallel()
	rig, _ := newSubRig(t)
	_, c := rig.createOnSubscription(t, subMine, "sonnet")
	rig.waitTurns(t, c.ID, 1)
	rig.asOtherStarter(t, c.ID, "the-owner")
	rec := rig.send(t, c.ID, "hello from a participant")
	if rec.Code != http.StatusCreated {
		t.Fatalf("participant send = %d %s, want 201", rec.Code, rec.Body)
	}
	var body struct {
		Message map[string]any `json:"message"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Message["agent_delivery"] != "not_sent" || body.Message["agent_delivery_reason"] != "subscription_owner_only" {
		t.Errorf("message = %v, want agent_delivery not_sent", body.Message)
	}
	if n := len(harnessPrompts(rig)); n != 1 {
		t.Errorf("%d harness prompts, want the first only", n)
	}
	// An ordinary message carries neither field.
	var first map[string]any
	msgs := rig.get(t, c.ID).Body.Messages
	b, _ := json.Marshal(msgs[0])
	_ = json.Unmarshal(b, &first)
	if _, ok := first["agent_delivery"]; ok {
		t.Errorf("an ordinary message has agent_delivery: %s", b)
	}
}

// TestNotSentRefusesAgentExtras: a message the agent never receives cannot
// carry what only the agent uses.
func TestNotSentRefusesAgentExtras(t *testing.T) {
	t.Parallel()
	rig, c, ctx := notSentRig(t)
	cases := map[string]func(in *SendConversationMessageInput){
		"fresh":         func(in *SendConversationMessageInput) { in.Body.Fresh = true },
		"output_schema": func(in *SendConversationMessageInput) { in.Body.OutputSchema = json.RawMessage(`{"type":"object"}`) },
	}
	for field, set := range cases {
		in := &SendConversationMessageInput{ProjectID: rig.project, SessionID: c.ID}
		in.Body.Message = "x"
		set(in)
		if _, err := rig.api.sendMessage(ctx, in); err == nil || !strings.Contains(err.Error(), "not to the agent") {
			t.Errorf("%s = %v, want 422", field, err)
		}
	}
	if n := len(harnessPrompts(rig)); n != 1 {
		t.Errorf("%d harness prompts, want the first only", n)
	}
}

// TestSharedAndOwnerSendsReachTheAgent: once the owner shares the
// subscription a participant's message is sent as before (202, a turn), and
// the owner's always is.
func TestSharedAndOwnerSendsReachTheAgent(t *testing.T) {
	t.Parallel()
	rig, c, ctx := notSentRig(t)
	id := mustUUID(t, c.ID)
	rig.db.mu.Lock()
	rig.db.shares = map[pgtype.UUID]sqlc.SessionSubscriptionShare{id: {SessionID: id, SharedBy: testSub}}
	rig.db.mu.Unlock()
	out, err := peerSend(ctx, rig, c.ID, "shared now", "")
	if err != nil {
		t.Fatalf("shared participant send = %v", err)
	}
	if out.Status == http.StatusCreated || out.Body.Message.AgentDelivery != "" {
		t.Errorf("shared send = %+v, want an ordinary message", out)
	}
	rig.waitTurns(t, c.ID, 2)
	if ps := harnessPrompts(rig); len(ps) != 2 || !strings.Contains(ps[1], "shared now") {
		t.Fatalf("harness prompts = %q, want the shared participant's", ps)
	}
	if rec := rig.send(t, c.ID, "owner"); rec.Code != http.StatusAccepted {
		t.Fatalf("owner send = %d %s", rec.Code, rec.Body)
	}
}

// TestReadSaysWhetherShared: the read of a conversation on a subscription says
// whether the owner shared it, so a participant's composer can warn first.
func TestReadSaysWhetherShared(t *testing.T) {
	t.Parallel()
	rig, c, _ := notSentRig(t)
	if rig.get(t, c.ID).Body.Conversation.SubscriptionShared {
		t.Fatal("subscription_shared before any share")
	}
	if rec := rig.do(t, http.MethodPut, convPath(ConversationSubscriptionSharePath, rig.project, c.ID), ""); rec.Code != http.StatusOK {
		t.Fatalf("share = %d %s", rec.Code, rec.Body)
	}
	if !rig.get(t, c.ID).Body.Conversation.SubscriptionShared {
		t.Fatal("subscription_shared false after the owner shared it")
	}
	if rec := rig.do(t, http.MethodDelete, convPath(ConversationSubscriptionSharePath, rig.project, c.ID), ""); rec.Code != http.StatusOK {
		t.Fatalf("unshare = %d %s", rec.Code, rec.Body)
	}
	if rig.get(t, c.ID).Body.Conversation.SubscriptionShared {
		t.Fatal("subscription_shared after unsharing")
	}
}
