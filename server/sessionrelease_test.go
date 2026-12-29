package server

import (
	"encoding/json"
	"net/http"
	"testing"
)

// IMM-3640: an idle session that holds a harness reads harness_live, Release gives the pod back and leaves the
// session idle and resumable, and a session that holds none is asleep.

func (rig *convAPIRig) releaseConv(t *testing.T, id string) (int, Conversation) {
	t.Helper()
	rec := rig.do(t, http.MethodPost, convPath(ConversationReleasePath, rig.project, id), "")
	var out ConversationOutput
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &out.Body); err != nil {
			t.Fatal(err)
		}
	}
	return rec.Code, out.Body.Conversation
}

func TestReleasePodFreesTheHarnessAndLeavesTheSessionResumable(t *testing.T) {
	t.Parallel()
	rig := newConvAPIRig(t, nil)
	c := rig.create(t, "hi")
	rig.waitTurns(t, c.ID, 1)
	if got := rig.get(t, c.ID).Body.Conversation; got.Status != SessionIdle || !got.HarnessLive {
		t.Fatalf("idle session after a turn: status %q harness_live %v, want idle and live", got.Status, got.HarnessLive)
	}
	code, got := rig.releaseConv(t, c.ID)
	if code != http.StatusOK || got.Status != SessionIdle || got.HarnessLive {
		t.Fatalf("release = %d status %q harness_live %v, want 200, idle, not live", code, got.Status, got.HarnessLive)
	}
	if rig.api.runner.activeSession(c.ID) != nil {
		t.Error("a run is still active after the release")
	}
	if got := rig.get(t, c.ID).Body.Conversation; got.HarnessLive {
		t.Error("the read still says the pod is live")
	}
	// Resumable: the next message starts a new harness.
	if rec := rig.send(t, c.ID, "again"); rec.Code != http.StatusAccepted {
		t.Fatalf("send after release = %d: %s", rec.Code, rec.Body)
	}
	rig.waitTurns(t, c.ID, 2)
	if n := len(rig.launcher.all()); n != 2 {
		t.Errorf("%d harnesses launched, want 2 (the second for the message after the release)", n)
	}
	// Released again once idle: an asleep session is answered as it is.
	rig.releaseConv(t, c.ID)
	if code, got := rig.releaseConv(t, c.ID); code != http.StatusOK || got.Status != SessionIdle {
		t.Errorf("release of a session with no pod = %d %q, want 200 idle", code, got.Status)
	}
}

func TestReleaseRefusesASessionThatIsNotIdle(t *testing.T) {
	t.Parallel()
	rig := newModeRig(t)
	c := rig.create(t, "run ls")
	rig.waitPending(t, c.ID)
	if code, _ := rig.releaseConv(t, c.ID); code != http.StatusConflict {
		t.Fatalf("release of a running session = %d, want 409", code)
	}
	if rig.api.runner.activeSession(c.ID) == nil {
		t.Error("a refused release ended the run")
	}
}

func TestListCarriesHarnessLive(t *testing.T) {
	t.Parallel()
	rig := newConvAPIRig(t, nil)
	c := rig.create(t, "hi")
	rig.waitTurns(t, c.ID, 1)
	live := func() bool {
		rec := rig.do(t, http.MethodGet, convPath(ConversationsPath, rig.project, ""), "")
		var out ListConversationsOutput
		if err := json.Unmarshal(rec.Body.Bytes(), &out.Body); err != nil {
			t.Fatal(err)
		}
		for _, s := range out.Body.Sessions {
			if s.ID == c.ID {
				return s.HarnessLive
			}
		}
		t.Fatal("session missing from the list")
		return false
	}
	if !live() {
		t.Fatal("the list says an idle session with a harness is not live")
	}
	rig.releaseConv(t, c.ID)
	waitUntil(t, "list flips to asleep", func() bool { return !live() })
}
