package linear

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/andrewmyhre/huddle/integrations"
)

const (
	whSecret    = "a-webhook-secret-of-sixteen+"
	whWorkspace = "0a1b2c3d-1111-4222-8333-444455556666"
)

var whNow = time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

type fakeIssues struct {
	mu       sync.Mutex
	upserts  []StoredIssue
	deletes  []string
	orgsSeen []string
}

func (f *fakeIssues) UpsertIssue(_ context.Context, org string, iss StoredIssue) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.upserts = append(f.upserts, iss)
	f.orgsSeen = append(f.orgsSeen, org)
	return nil
}

func (f *fakeIssues) DeleteIssue(_ context.Context, org, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deletes = append(f.deletes, id)
	f.orgsSeen = append(f.orgsSeen, org)
	return nil
}

func webhookKind(t *testing.T) (*Linear, *fakeIssues, *observer.ObservedLogs) {
	t.Helper()
	core, logs := observer.New(zap.DebugLevel)
	store := &fakeIssues{}
	l := New().WithIssueStore(store).WithWebhookLogger(zap.New(core)).WithWebhookClock(func() time.Time { return whNow })
	l.SetGlobal(func() (integrations.Config, bool) {
		return integrations.Config{Secrets: map[string]string{"webhook_secret": whSecret, "client_secret": "client-secret-xx"},
			Public: map[string]any{"client_id": "cid"}}, true
	})
	return l, store, logs
}

func sign(secret string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(body)
	return hex.EncodeToString(m.Sum(nil))
}

func issueBody(action, updatedAt string, ts time.Time) []byte {
	return []byte(fmt.Sprintf(`{"action":%q,"type":"Issue","organizationId":%q,"webhookTimestamp":%d,
 "url":"https://linear.app/acme/issue/IMM-12/the-secret-title",
 "data":{"id":"iss-1","identifier":"IMM-12","title":"TOP SECRET TITLE","description":"private words","teamId":"team-1","stateId":"st-1",
  "state":{"id":"st-1","name":"In Review","type":"started"},"updatedAt":%q}}`, action, whWorkspace, ts.UnixMilli(), updatedAt))
}

func req(body []byte, sig string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/api/v1/integrations/linear/events", bytes.NewReader(body))
	if sig != "" {
		r.Header.Set(headerSignature, sig)
	}
	r.Header.Set(headerDelivery, "11111111-2222-4333-8444-555566667777")
	r.Header.Set(headerEvent, "Issue")
	return r
}

func TestVerifyGoodSignatureRoutesByWorkspace(t *testing.T) {
	l, _, _ := webhookKind(t)
	body := issueBody("update", "2026-12-14T11:59:00.000Z", whNow)
	ev, err := l.Verify(req(body, sign(whSecret, body)), body, integrations.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if ev.ExternalID != whWorkspace || ev.Type != "Issue" || ev.ReplayKey == "" || ev.Kind != integrations.KindLinear {
		t.Fatalf("event = %+v", ev)
	}
	// An upper-case hex signature is the same signature.
	if _, err := l.Verify(req(body, strings.ToUpper(sign(whSecret, body))), body, integrations.Config{}); err != nil {
		t.Fatalf("upper-case hex: %v", err)
	}
}

func TestVerifyRefusesBadMissingAndForeignSignatures(t *testing.T) {
	l, _, _ := webhookKind(t)
	body := issueBody("update", "2026-12-14T11:59:00.000Z", whNow)
	for name, sig := range map[string]string{
		"missing":        "",
		"wrong secret":   sign("another-secret-of-sixteen", body),
		"wrong body":     sign(whSecret, []byte("other")),
		"not hex":        strings.Repeat("z", 64),
		"short":          "abcd",
		"sha256 prefix":  "sha256=" + sign(whSecret, body),
		"empty-ish":      strings.Repeat("0", 64),
		"trailing space": sign(whSecret, body) + " ",
	} {
		if _, err := l.Verify(req(body, sig), body, integrations.Config{}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestVerifyRefusesWithoutAConfiguredSecret(t *testing.T) {
	l := New().WithWebhookClock(func() time.Time { return whNow })
	body := issueBody("update", "2026-12-14T11:59:00.000Z", whNow)
	// A signature made with the empty key must not pass for an unset secret.
	if _, err := l.Verify(req(body, sign("", body)), body, integrations.Config{}); err == nil {
		t.Fatal("accepted with no global config")
	}
	l.SetGlobal(func() (integrations.Config, bool) { return integrations.Config{}, true })
	if _, err := l.Verify(req(body, sign("", body)), body, integrations.Config{}); err == nil {
		t.Fatal("accepted with an empty webhook secret")
	}
}

// A body that is not JSON but is correctly signed is refused, and a bad
// signature is refused before any parse (the body below would not parse
// either, so the order is shown by the test of Verify not panicking on it).
func TestVerifyParsesOnlyAfterTheSignature(t *testing.T) {
	l, _, _ := webhookKind(t)
	body := []byte(`{not json`)
	if _, err := l.Verify(req(body, sign(whSecret, body)), body, integrations.Config{}); err == nil {
		t.Fatal("accepted non-JSON")
	}
	if _, err := l.Verify(req(body, "00"), body, integrations.Config{}); err == nil {
		t.Fatal("accepted bad signature")
	}
}

func TestVerifyTimestampWindow(t *testing.T) {
	l, _, _ := webhookKind(t)
	cases := map[string]struct {
		ts   time.Time
		want bool
	}{
		"now":         {whNow, true},
		"59s old":     {whNow.Add(-59 * time.Second), true},
		"59s ahead":   {whNow.Add(59 * time.Second), true},
		"61s old":     {whNow.Add(-61 * time.Second), false},
		"61s ahead":   {whNow.Add(61 * time.Second), false},
		"an hour old": {whNow.Add(-time.Hour), false},
		"epoch zero":  {time.UnixMilli(0), false},
	}
	for name, c := range cases {
		body := issueBody("update", "2026-12-14T11:59:00.000Z", c.ts)
		_, err := l.Verify(req(body, sign(whSecret, body)), body, integrations.Config{})
		if (err == nil) != c.want {
			t.Errorf("%s: err = %v, want accepted %v", name, err, c.want)
		}
	}
	// No timestamp at all.
	body := []byte(fmt.Sprintf(`{"action":"update","type":"Issue","organizationId":%q}`, whWorkspace))
	if _, err := l.Verify(req(body, sign(whSecret, body)), body, integrations.Config{}); err == nil {
		t.Error("accepted a body with no webhookTimestamp")
	}
}

func TestVerifyRefusesAnUnusableWorkspaceId(t *testing.T) {
	l, _, _ := webhookKind(t)
	for _, org := range []string{"", "not-a-uuid", "../../etc"} {
		body := []byte(fmt.Sprintf(`{"organizationId":%q,"webhookTimestamp":%d}`, org, whNow.UnixMilli()))
		if _, err := l.Verify(req(body, sign(whSecret, body)), body, integrations.Config{}); err == nil {
			t.Errorf("workspace %q accepted", org)
		}
	}
}

func handle(t *testing.T, l *Linear, typ string, body []byte) error {
	t.Helper()
	return l.Handle(context.Background(), nil, integrations.Event{Kind: integrations.KindLinear, Type: typ, Payload: body, Org: "org-1"})
}

func TestHandleIssueUpdateAndCreateUpsertWorkflowMetadataOnly(t *testing.T) {
	for _, action := range []string{"create", "update"} {
		l, store, _ := webhookKind(t)
		if err := handle(t, l, "Issue", issueBody(action, "2026-12-14T11:59:00.000Z", whNow)); err != nil {
			t.Fatal(err)
		}
		if len(store.upserts) != 1 || len(store.deletes) != 0 {
			t.Fatalf("%s: upserts %d deletes %d", action, len(store.upserts), len(store.deletes))
		}
		got := store.upserts[0]
		want := StoredIssue{IssueID: "iss-1", Identifier: "IMM-12", TeamID: "team-1", StateID: "st-1", StateName: "In Review",
			StateType: "started", URL: "https://linear.app/acme/issue/IMM-12", UpdatedAt: time.Date(2026, 12, 14, 11, 59, 0, 0, time.UTC)}
		if got != want {
			t.Fatalf("%s: stored %+v, want %+v", action, got, want)
		}
		if store.orgsSeen[0] != "org-1" {
			t.Fatalf("org = %q", store.orgsSeen[0])
		}
	}
}

func TestHandleDerivesIdentifierFromTeamKeyAndNumber(t *testing.T) {
	l, store, _ := webhookKind(t)
	body := []byte(`{"action":"create","type":"Issue","url":"https://linear.app/acme/issue/IMM-7/x","data":{"id":"i7","number":7,
 "team":{"id":"team-1","key":"imm"},"state":{"id":"s","name":"Todo","type":"unstarted"},"updatedAt":"2026-12-14T11:59:00Z"}}`)
	if err := handle(t, l, "Issue", body); err != nil {
		t.Fatal(err)
	}
	if len(store.upserts) != 1 || store.upserts[0].Identifier != "IMM-7" || store.upserts[0].TeamID != "team-1" || store.upserts[0].StateID != "s" {
		t.Fatalf("stored %+v", store.upserts)
	}
}

func TestHandleIssueRemoveDeletes(t *testing.T) {
	l, store, _ := webhookKind(t)
	body := []byte(`{"action":"remove","type":"Issue","data":{"id":"iss-1"}}`)
	if err := handle(t, l, "Issue", body); err != nil {
		t.Fatal(err)
	}
	if len(store.deletes) != 1 || store.deletes[0] != "iss-1" || len(store.upserts) != 0 {
		t.Fatalf("deletes %v upserts %v", store.deletes, store.upserts)
	}
}

func TestHandleIgnoresOtherEventTypesAndActions(t *testing.T) {
	l, store, _ := webhookKind(t)
	for _, typ := range []string{"Comment", "Project", "IssueLabel", "Reaction", ""} {
		body := bytes.ReplaceAll(issueBody("update", "2026-12-14T11:59:00.000Z", whNow), []byte(`"type":"Issue"`), []byte(`"type":"`+typ+`"`))
		if err := handle(t, l, typ, body); err != nil {
			t.Fatalf("%q: %v", typ, err)
		}
	}
	// The header says Issue but the body says another type: not trusted.
	body := bytes.ReplaceAll(issueBody("update", "2026-12-14T11:59:00.000Z", whNow), []byte(`"type":"Issue"`), []byte(`"type":"Comment"`))
	if err := handle(t, l, "Issue", body); err != nil {
		t.Fatal(err)
	}
	if err := handle(t, l, "Issue", issueBody("restore", "2026-12-14T11:59:00.000Z", whNow)); err != nil {
		t.Fatal(err)
	}
	if len(store.upserts)+len(store.deletes) != 0 {
		t.Fatalf("something was written: %+v %v", store.upserts, store.deletes)
	}
}

func TestHandleDropsIncompleteOrForeignPayloadsWithoutError(t *testing.T) {
	l, store, _ := webhookKind(t)
	good := string(issueBody("update", "2026-12-14T11:59:00.000Z", whNow))
	for name, b := range map[string]string{
		"no state":        strings.Replace(good, `"state":{"id":"st-1","name":"In Review","type":"started"},`, "", 1),
		"bad state type":  strings.Replace(good, `"type":"started"`, `"type":"weird"`, 1),
		"bad updatedAt":   strings.Replace(good, `2026-12-14T11:59:00.000Z`, `yesterday`, 1),
		"foreign url":     strings.Replace(good, `https://linear.app/acme`, `https://evil.example/acme`, 1),
		"url other issue": strings.Replace(good, `issue/IMM-12/`, `issue/IMM-99/`, 1),
		"bad identifier":  strings.Replace(good, `"identifier":"IMM-12"`, `"identifier":"x'; drop"`, 1),
		"not json":        `{`,
	} {
		if err := handle(t, l, "Issue", []byte(b)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(store.upserts) != 0 {
		t.Fatalf("stored %+v", store.upserts)
	}
}

func TestHandleWithoutAStoreAcknowledges(t *testing.T) {
	l := New()
	if err := handle(t, l, "Issue", issueBody("update", "2026-12-14T11:59:00.000Z", whNow)); err != nil {
		t.Fatal(err)
	}
}

// Nothing the webhook logs carries the secret, the signature or any body text.
func TestWebhookNeverLogsSecretOrBody(t *testing.T) {
	l, _, logs := webhookKind(t)
	body := issueBody("update", "2026-12-14T11:59:00.000Z", whNow)
	good := sign(whSecret, body)
	_, _ = l.Verify(req(body, good), body, integrations.Config{})
	_, _ = l.Verify(req(body, "deadbeef"), body, integrations.Config{})
	_ = handle(t, l, "Issue", body)
	_ = handle(t, l, "Comment", body)
	_ = handle(t, l, "Issue", bytes.Replace(body, []byte(`"state":{"id":"st-1","name":"In Review","type":"started"},`), nil, 1))
	_ = handle(t, l, "Issue", []byte(`{ "private": "TOP SECRET TITLE"`))
	for _, e := range logs.All() {
		line := fmt.Sprintf("%s %v", e.Message, e.ContextMap())
		for _, bad := range []string{whSecret, good, "TOP SECRET TITLE", "private words", "In Review", "IMM-12", whWorkspace, "iss-1"} {
			if strings.Contains(line, bad) {
				t.Fatalf("log line %q contains %q", line, bad)
			}
		}
	}
}
