package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/harness/runtime"
)

// IMM-3355: Change model of a conversation on a Claude subscription. Its owner
// alone may move it between the subscription's models or onto any provider
// the project allows; the share row survives a move off and applies again on
// the way back.

// changeAnswer decodes a 200 of PUT .../model.
func changeAnswer(t *testing.T, rec *httptest.ResponseRecorder) Conversation {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("change = %d: %s", rec.Code, rec.Body)
	}
	var out ConversationOutput
	if err := json.Unmarshal(rec.Body.Bytes(), &out.Body); err != nil {
		t.Fatal(err)
	}
	return out.Body.Conversation
}

// TestSubscriptionOwnerChangesWithinTheSubscription: a running conversation
// on a subscription is restarted onto another of the subscription's models
// (model alone, then subscription_id with model), keeps its subscription and
// its SDK session, and is audited and noticed. A repeat writes nothing.
func TestSubscriptionOwnerChangesWithinTheSubscription(t *testing.T) {
	t.Parallel()
	rig, _ := newSubRig(t)
	_, c := rig.createOnSubscription(t, subMine, "sonnet")
	rig.waitTurns(t, c.ID, 1)
	first := rig.launcher.all()[0]
	if rig.api.runner.activeSession(c.ID) == nil {
		t.Fatal("the conversation has no run: the restart path is not exercised")
	}

	got := changeAnswer(t, rig.switchBody(t, c.ID, map[string]string{"model": "opus"}))
	if got.SubscriptionID == nil || *got.SubscriptionID != subMine || got.ProviderID != nil || got.Model != "opus" {
		t.Fatalf("answered %+v, want the subscription on opus", got)
	}
	first.mu.Lock()
	stops := first.stops
	first.mu.Unlock()
	if stops == 0 {
		t.Error("the running harness was not stopped")
	}
	row := rig.storedRow(c.ID)
	if !isSubscriptionSession(row) || row.Model != "opus" || keepsPermissionMode(row.Summary) != SessionEndRestart {
		t.Fatalf("stored %+v, want the subscription on opus with end_reason restart", row)
	}
	if rec := rig.send(t, c.ID, "and now?"); rec.Code != http.StatusAccepted {
		t.Fatalf("send = %d: %s", rec.Code, rec.Body)
	}
	rig.waitTurns(t, c.ID, 2)
	spec := rig.launcher.all()[1].spec
	if spec.SubscriptionID != subMine || spec.Env["HUDDLE_MODEL"] != "opus" || spec.Env["HUDDLE_PROVIDER"] != "subscription" {
		t.Errorf("relaunch sub %q model %q provider %q", spec.SubscriptionID, spec.Env["HUDDLE_MODEL"], spec.Env["HUDDLE_PROVIDER"])
	}
	if a, b := first.spec.Env[SessionIDEnv], spec.Env[SessionIDEnv]; a == "" || a != b {
		t.Errorf("SDK session id %q then %q", a, b)
	}

	// subscription_id with model names the subscription explicitly.
	got = changeAnswer(t, rig.switchToSubscription(t, c.ID, subMine, "haiku"))
	if got.Model != "haiku" || got.SubscriptionID == nil || *got.SubscriptionID != subMine {
		t.Fatalf("answered %+v, want haiku on the subscription", got)
	}
	audits := rig.modelAuditSubjects()
	want := SubscriptionProviderName + "/sonnet to " + SubscriptionProviderName + "/opus"
	if len(audits) != 2 || !strings.HasPrefix(audits[0], testSub+"|session_model|set|") || !strings.HasSuffix(audits[0], want) ||
		!strings.HasSuffix(audits[1], SubscriptionProviderName+"/opus to "+SubscriptionProviderName+"/haiku") {
		t.Fatalf("audits = %v", audits)
	}
	var notices []string
	waitUntil(t, "both notices stored", func() bool {
		notices = rig.modelNotices(t, c.ID)
		return len(notices) == 2
	})
	if notices[0] != "Model changed from "+want {
		t.Errorf("notice = %q", notices[0])
	}

	// A repeat changes nothing.
	changeAnswer(t, rig.switchBody(t, c.ID, map[string]string{"model": "haiku"}))
	if n := len(rig.modelAuditSubjects()); n != 2 {
		t.Errorf("%d audits after a repeat, want 2", n)
	}

	// Refusals of the choice.
	for name, tc := range map[string]struct {
		body map[string]string
		code int
	}{
		"a model off the list":     {map[string]string{"model": "claude-test"}, http.StatusUnprocessableEntity},
		"another user's":           {map[string]string{"subscription_id": subOther, "model": "opus"}, http.StatusNotFound},
		"a provider with no model": {map[string]string{"provider_id": rig.provider}, http.StatusUnprocessableEntity},
		"nothing":                  {map[string]string{}, http.StatusUnprocessableEntity},
	} {
		if rec := rig.switchBody(t, c.ID, tc.body); rec.Code != tc.code {
			t.Errorf("%s = %d %s, want %d", name, rec.Code, rec.Body, tc.code)
		}
	}
	if row := rig.storedRow(c.ID); row.Model != "haiku" || !isSubscriptionSession(row) {
		t.Errorf("a refused change moved the row: %+v", row)
	}
}

// TestSubscriptionOwnerMovesToAProviderAndBack: an idle conversation on a
// shared subscription moves onto a provider (stored, no launch), its row
// loses the subscription but the share row stays, the next message launches
// on the provider with the same SDK session and no subscription mount, and a
// switch back onto the subscription finds the share applying again.
func TestSubscriptionOwnerMovesToAProviderAndBack(t *testing.T) {
	t.Parallel()
	rig, _ := newSubRig(t)
	_, c := rig.createOnSubscription(t, subMine, "sonnet")
	rig.waitTurns(t, c.ID, 1)
	id := mustUUID(t, c.ID)
	first := rig.launcher.all()[0]
	if rec := rig.do(t, http.MethodPut, convPath(ConversationSubscriptionSharePath, rig.project, c.ID), ""); rec.Code != http.StatusOK {
		t.Fatalf("share = %d: %s", rec.Code, rec.Body)
	}
	rig.endIdle(t, c.ID, 0)
	shared := func() bool {
		_, err := rig.db.GetSessionSubscriptionShare(context.Background(), id)
		return err == nil
	}

	got := changeAnswer(t, rig.switchBody(t, c.ID, map[string]string{"provider_id": rig.provider, "model": "claude-test"}))
	if got.SubscriptionID != nil || got.ProviderID == nil || *got.ProviderID != rig.provider || got.Model != "claude-test" {
		t.Fatalf("answered %+v, want the rig's provider", got)
	}
	row := rig.storedRow(c.ID)
	if isSubscriptionSession(row) || uuidString(row.ProviderID) != rig.provider || row.ProviderName != "Claude" {
		t.Fatalf("stored %+v, want the provider and no subscription", row)
	}
	if !shared() {
		t.Fatal("the move off the subscription removed the share row")
	}
	if n := len(rig.launcher.all()); n != 1 {
		t.Fatalf("%d launches after a stored change, want 1", n)
	}
	if a := rig.modelAuditSubjects(); len(a) != 1 || !strings.HasSuffix(a[0], SubscriptionProviderName+"/sonnet to Claude/claude-test") {
		t.Errorf("audits = %v, want one naming the subscription and the provider", a)
	}

	// Once on a provider, a participant is not gated by the subscription.
	other := "someone-joined"
	if notSent, err := rig.api.checkSubscriptionSend(context.Background(), rig.storedRow(c.ID), other); err != nil || notSent != "" {
		t.Errorf("a participant on the provider = %q, %v", notSent, err)
	}

	if rec := rig.send(t, c.ID, "what is my name?"); rec.Code != http.StatusAccepted {
		t.Fatalf("send = %d: %s", rec.Code, rec.Body)
	}
	rig.waitTurns(t, c.ID, 2)
	spec := rig.launcher.all()[1].spec
	if spec.SubscriptionID != "" || spec.Env["CLAUDE_SECURESTORAGE_CONFIG_DIR"] == runtime.AuthMountPath || spec.Env["HUDDLE_PROVIDER"] == "subscription" {
		t.Errorf("the provider launch still carries the subscription: sub %q env %v", spec.SubscriptionID, envNames(spec.Env))
	}
	if spec.Env["HUDDLE_MODEL"] != "claude-test" {
		t.Errorf("relaunch model %q", spec.Env["HUDDLE_MODEL"])
	}
	if a, b := first.spec.Env[SessionIDEnv], spec.Env[SessionIDEnv]; a == "" || a != b {
		t.Errorf("SDK session id %q then %q: the history must come along", a, b)
	}

	// Back onto the subscription (from an Anthropic provider, as IMM-2968
	// requires): the share applies again.
	rig.endIdle(t, c.ID, 0)
	got = changeAnswer(t, rig.switchToSubscription(t, c.ID, subMine, "opus"))
	if got.SubscriptionID == nil || *got.SubscriptionID != subMine {
		t.Fatalf("answered %+v, want the subscription again", got)
	}
	if notSent, err := rig.api.checkSubscriptionSend(context.Background(), rig.storedRow(c.ID), other); err != nil || notSent != "" {
		t.Errorf("the share did not apply on the way back: %q, %v", notSent, err)
	}
}

// TestSubscriptionChangeOwnerOnly: a joined participant is 403 with the
// reason, for a model and for a provider, and a project token is refused by
// the check itself; nothing is written.
func TestSubscriptionChangeOwnerOnly(t *testing.T) {
	t.Parallel()
	rig, _ := newSubRig(t)
	_, c := rig.createOnSubscription(t, subMine, "sonnet")
	rig.waitTurns(t, c.ID, 1)
	id := mustUUID(t, c.ID)
	path := convPath(ConversationModelPath, rig.project, c.ID)

	const otherSession = "00000000000000000000000000000000000000000000000000000000000000f5"
	rig.sessions.mu.Lock()
	rig.sessions.data[otherSession] = map[string]string{sessionSub: "someone-joined", sessionName: "Other"}
	rig.sessions.ttl[otherSession] = SessionTTL
	rig.sessions.mu.Unlock()
	rig.db.setParticipant(sqlc.SessionParticipant{SessionID: id, UserID: "someone-joined", Role: "member", State: ParticipantJoined})
	for _, body := range []string{`{"model":"opus"}`, `{"provider_id":"` + rig.provider + `","model":"claude-test"}`, `{"subscription_id":"` + subMine + `","model":"opus"}`} {
		req := httptest.NewRequest(http.MethodPut, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(&http.Cookie{Name: SessionCookie, Value: otherSession})
		rec := httptest.NewRecorder()
		rig.h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "only the owner of the conversation can change its model") {
			t.Errorf("a participant's %s = %d %s, want 403 with the reason", body, rec.Code, rec.Body)
		}
	}

	project, err := rig.api.project(context.Background(), rig.project)
	if err != nil {
		t.Fatal(err)
	}
	row := rig.storedRow(c.ID)
	in := &ChangeModelInput{}
	in.Body.Model = "opus"
	if _, err := rig.api.subscriptionChangePlan(context.Background(), row, project, "token:ci", in); err == nil || !strings.Contains(err.Error(), "only the owner") {
		t.Errorf("a token's change = %v, want the owner refusal", err)
	}
	if row := rig.storedRow(c.ID); row.Model != "sonnet" || !isSubscriptionSession(row) || len(rig.modelAuditSubjects()) != 0 {
		t.Errorf("a refused change wrote the row: %+v", row)
	}
}
