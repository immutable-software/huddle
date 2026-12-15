package server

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

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/integrations"
	"github.com/andrewmyhre/huddle/integrations/linear"
)

const (
	lwSecret    = "linear-webhook-secret-0123"
	lwWorkspace = "0a1b2c3d-1111-4222-8333-444455556666"
)

// lwStore routes lwWorkspace to evOrg and every other workspace to nobody.
type lwStore struct{ *evStore }

func (lwStore) GetLinearIntegrationByWorkspace(_ context.Context, id string) (sqlc.GetLinearIntegrationByWorkspaceRow, error) {
	if id != lwWorkspace {
		return sqlc.GetLinearIntegrationByWorkspaceRow{}, pgx.ErrNoRows
	}
	var u pgtype.UUID
	_ = u.Scan(evOrg)
	return sqlc.GetLinearIntegrationByWorkspaceRow{OrganizationID: u}, nil
}

type lwQueries struct {
	mu      sync.Mutex
	upserts []sqlc.UpsertLinearIssueParams
	deletes []sqlc.DeleteLinearIssueByIDParams
}

func (q *lwQueries) UpsertLinearIssue(_ context.Context, a sqlc.UpsertLinearIssueParams) (int64, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.upserts = append(q.upserts, a)
	return 1, nil
}

func (q *lwQueries) DeleteLinearIssueByID(_ context.Context, a sqlc.DeleteLinearIssueByIDParams) (int64, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.deletes = append(q.deletes, a)
	return 1, nil
}

func lwRig(t *testing.T) (http.Handler, *lwQueries) {
	t.Helper()
	q := &lwQueries{}
	lin := linear.New().WithIssueStore(newLinearWebhookIssues(q))
	lin.SetGlobal(func() (integrations.Config, bool) {
		return integrations.Config{Secrets: map[string]string{"webhook_secret": lwSecret}}, true
	})
	reg := integrations.NewRegistry()
	if err := reg.Register(lin); err != nil {
		t.Fatal(err)
	}
	r := NewRouter("t", "0")
	api := NewIntegrationEventsAPI(reg, lwStore{&evStore{}}, nil, nil)
	if err := RegisterHandler(r, Operation{OperationID: "ev", Method: http.MethodPost, Path: IntegrationEventsPath, Permission: Public}, api.Handler()); err != nil {
		t.Fatal(err)
	}
	return mustBuild(t, r, bufferLogger(&bytes.Buffer{})), q
}

func lwPost(h http.Handler, body []byte, secret, delivery string) *httptest.ResponseRecorder {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	req := httptest.NewRequest(http.MethodPost, strings.Replace(IntegrationEventsPath, "{kind}", "linear", 1), bytes.NewReader(body))
	req.Header.Set("Linear-Signature", hex.EncodeToString(mac.Sum(nil)))
	req.Header.Set("Linear-Delivery", delivery)
	req.Header.Set("Linear-Event", "Issue")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func lwBody(action, workspace string) []byte {
	return []byte(fmt.Sprintf(`{"action":%q,"type":"Issue","organizationId":%q,"webhookTimestamp":%d,
 "url":"https://linear.app/acme/issue/IMM-12/t","data":{"id":"iss-1","identifier":"IMM-12","teamId":"team-1","stateId":"st-1",
 "state":{"id":"st-1","name":"Blocked","type":"started"},"updatedAt":"2026-12-14T11:59:00.000Z"}}`,
		action, workspace, time.Now().UnixMilli()))
}

func TestLinearWebhookRouteUpsertsAndDeletes(t *testing.T) {
	t.Parallel()
	h, q := lwRig(t)
	if rec := lwPost(h, lwBody("update", lwWorkspace), lwSecret, "d-1"); rec.Code != http.StatusOK {
		t.Fatalf("update: %d %s", rec.Code, rec.Body)
	}
	if len(q.upserts) != 1 || q.upserts[0].Identifier != "IMM-12" || q.upserts[0].StateName != "Blocked" || uuidString(q.upserts[0].OrganizationID) != evOrg {
		t.Fatalf("upserts = %+v", q.upserts)
	}
	// The same delivery id again is a replay: no second write.
	if rec := lwPost(h, lwBody("update", lwWorkspace), lwSecret, "d-1"); rec.Code != http.StatusOK || len(q.upserts) != 1 {
		t.Fatalf("replay: %d, upserts %d", rec.Code, len(q.upserts))
	}
	if rec := lwPost(h, lwBody("remove", lwWorkspace), lwSecret, "d-2"); rec.Code != http.StatusOK {
		t.Fatalf("remove: %d", rec.Code)
	}
	if len(q.deletes) != 1 || q.deletes[0].IssueID != "iss-1" {
		t.Fatalf("deletes = %+v", q.deletes)
	}
}

// A workspace no organization holds is the same 401 with the same body as a
// bad signature, and writes nothing.
func TestLinearWebhookRouteUnknownWorkspaceLooksLikeABadSignature(t *testing.T) {
	t.Parallel()
	h, q := lwRig(t)
	unknown := lwPost(h, lwBody("update", "99999999-1111-4222-8333-444455556666"), lwSecret, "d-3")
	forged := lwPost(h, lwBody("update", lwWorkspace), "not-the-secret-0123456", "d-4")
	if unknown.Code != http.StatusUnauthorized || forged.Code != http.StatusUnauthorized {
		t.Fatalf("unknown %d, forged %d", unknown.Code, forged.Code)
	}
	if unknown.Body.String() != forged.Body.String() {
		t.Fatalf("bodies differ:\n%s\n%s", unknown.Body, forged.Body)
	}
	if len(q.upserts)+len(q.deletes) != 0 {
		t.Fatal("something was written")
	}
}

func TestLinearWebhookRouteRefusesAStaleTimestamp(t *testing.T) {
	t.Parallel()
	h, q := lwRig(t)
	body := bytes.ReplaceAll(lwBody("update", lwWorkspace), []byte(fmt.Sprintf("%d", time.Now().UnixMilli()/1000)), []byte("1"))
	if rec := lwPost(h, body, lwSecret, "d-5"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", rec.Code)
	}
	if len(q.upserts) != 0 {
		t.Fatal("stale delivery was written")
	}
}
