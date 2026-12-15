package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/integrations"
)

// The shared inbound webhook route (IMM-2997), over a fake receiver that
// signs like GitHub: HMAC-SHA256 of the body in X-Hub-Signature-256, the
// delivery id in X-GitHub-Delivery, the installation id in the JSON.

const (
	evSecret = "install-level-secret"
	evOrg    = "11111111-1111-1111-1111-111111111111"
)

// evReceiver is a fake integration of kind github. parsed counts bodies it
// JSON-decoded, which it does only after the HMAC passes.
type evReceiver struct {
	mu      sync.Mutex
	parsed  int
	handled []integrations.Event
	failure error
	// failOrg fails only the deliveries to this organization.
	failOrg string
}

func (e *evReceiver) Kind() string                              { return integrations.KindGitHub }
func (e *evReceiver) Display() integrations.Display             { return integrations.Display{} }
func (e *evReceiver) Levels() []integrations.Level              { return nil }
func (e *evReceiver) Schema(integrations.Level) json.RawMessage { return nil }
func (e *evReceiver) Requires() []integrations.Kind             { return nil }
func (e *evReceiver) Validate(context.Context, integrations.Level, integrations.Config) error {
	return nil
}
func (e *evReceiver) Test(context.Context, integrations.Host, integrations.Config) (integrations.TestResult, error) {
	return integrations.TestResult{}, nil
}
func (e *evReceiver) AuthModel() integrations.AuthModel { return integrations.AuthAppInstall }

func (e *evReceiver) Verify(r *http.Request, body []byte, _ integrations.Config) (integrations.Event, error) {
	mac := hmac.New(sha256.New, []byte(evSecret))
	mac.Write(body)
	want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(want), []byte(r.Header.Get("X-Hub-Signature-256"))) {
		// A populated event beside the error: only the refusal keeps it out.
		return integrations.Event{ReplayKey: r.Header.Get("X-GitHub-Delivery"), ExternalID: "42"}, errors.New("bad signature")
	}
	e.mu.Lock()
	e.parsed++
	e.mu.Unlock()
	var p struct {
		Installation struct {
			ID json.Number `json:"id"`
		} `json:"installation"`
	}
	if err := json.Unmarshal(body, &p); err != nil {
		return integrations.Event{}, err
	}
	return integrations.Event{ReplayKey: r.Header.Get("X-GitHub-Delivery"), ExternalID: p.Installation.ID.String(), Payload: body}, nil
}

func (e *evReceiver) Handle(_ context.Context, _ integrations.Host, ev integrations.Event) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.failure != nil {
		return e.failure
	}
	if e.failOrg != "" && ev.Org == e.failOrg {
		return errors.New("boom in " + ev.Org)
	}
	e.handled = append(e.handled, ev)
	return nil
}

// evClaim is one row of the fake integration_event_seen.
type evClaim struct{ done, stale bool }

// evStore is an in-memory IntegrationEventStore: installation "42" is bound
// to evOrg, "43" to evOrg2, and "45" to both.
type evStore struct {
	mu       sync.Mutex
	seen     map[string]*evClaim
	lookups  int
	expired  float64
	expireOK int64
	staleArg float64
}

const evOrg2 = "44444444-4444-4444-4444-444444444444"

func evKey(kind string, org pgtype.UUID, key string) string {
	return kind + "/" + uuidString(org) + "/" + key
}

func (s *evStore) ListGitHubIntegrationsByInstallation(_ context.Context, id int64) ([]sqlc.ListGitHubIntegrationsByInstallationRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lookups++
	var rows []sqlc.ListGitHubIntegrationsByInstallationRow
	for _, org := range map[int64][]string{42: {evOrg}, 43: {evOrg2}, 45: {evOrg, evOrg2}}[id] {
		var u pgtype.UUID
		_ = u.Scan(org)
		rows = append(rows, sqlc.ListGitHubIntegrationsByInstallationRow{OrganizationID: u})
	}
	return rows, nil
}

// ListGitHubInstallationHolders adds evOrgOff, which holds "45" with GitHub
// turned off, to the enabled holders.
func (s *evStore) ListGitHubInstallationHolders(ctx context.Context, id int64) ([]sqlc.ListGitHubInstallationHoldersRow, error) {
	rows, _ := s.ListGitHubIntegrationsByInstallation(ctx, id)
	var out []sqlc.ListGitHubInstallationHoldersRow
	for _, r := range rows {
		out = append(out, sqlc.ListGitHubInstallationHoldersRow(r))
	}
	if id == 45 {
		out = append(out, sqlc.ListGitHubInstallationHoldersRow{OrganizationID: evUUID(evOrgOff)})
	}
	return out, nil
}

const evOrgOff = "55555555-5555-5555-5555-5555555555ff"

func (s *evStore) GetSlackIntegrationByTeam(context.Context, string) (sqlc.GetSlackIntegrationByTeamRow, error) {
	return sqlc.GetSlackIntegrationByTeamRow{}, pgx.ErrNoRows
}
func (s *evStore) GetLinearIntegrationByWorkspace(context.Context, string) (sqlc.GetLinearIntegrationByWorkspaceRow, error) {
	return sqlc.GetLinearIntegrationByWorkspaceRow{}, pgx.ErrNoRows
}
func (s *evStore) ClaimIntegrationEvent(_ context.Context, a sqlc.ClaimIntegrationEventParams) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seen == nil {
		s.seen = map[string]*evClaim{}
	}
	k := evKey(a.Kind, a.OrganizationID, a.DeliveryKey)
	if s.seen[k] != nil {
		return 0, nil
	}
	s.seen[k] = &evClaim{}
	return 1, nil
}
func (s *evStore) ReclaimIntegrationEvent(_ context.Context, a sqlc.ReclaimIntegrationEventParams) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.staleArg = a.StaleSeconds
	c := s.seen[evKey(a.Kind, a.OrganizationID, a.DeliveryKey)]
	if c == nil || c.done || !c.stale {
		return 0, nil
	}
	c.stale = false
	return 1, nil
}
func (s *evStore) CompleteIntegrationEvent(_ context.Context, a sqlc.CompleteIntegrationEventParams) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.seen[evKey(a.Kind, a.OrganizationID, a.DeliveryKey)]; c != nil {
		c.done = true
	}
	return nil
}
func (s *evStore) ForgetIntegrationEvent(_ context.Context, a sqlc.ForgetIntegrationEventParams) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.seen, evKey(a.Kind, a.OrganizationID, a.DeliveryKey))
	return nil
}
func (s *evStore) ExpireIntegrationEventsSeen(_ context.Context, secs float64) (int64, error) {
	s.expired = secs
	return s.expireOK, nil
}

// plant puts a claim for the github delivery key in org, as a handler that
// started and never finished would have left it.
func (s *evStore) plant(org, key string, c evClaim) {
	var u pgtype.UUID
	_ = u.Scan(org)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seen == nil {
		s.seen = map[string]*evClaim{}
	}
	s.seen[evKey("github", u, key)] = &c
}

type evRig struct {
	h     http.Handler
	recv  *evReceiver
	store IntegrationEventStore
}

func newEvRig(t *testing.T, store IntegrationEventStore) *evRig {
	t.Helper()
	reg := integrations.NewRegistry()
	recv := &evReceiver{}
	if err := reg.Register(recv); err != nil {
		t.Fatal(err)
	}
	r := NewRouter("t", "0")
	api := NewIntegrationEventsAPI(reg, store, nil, nil)
	if err := RegisterHandler(r, Operation{OperationID: "ev", Method: http.MethodPost, Path: IntegrationEventsPath, Permission: Public}, api.Handler()); err != nil {
		t.Fatal(err)
	}
	return &evRig{h: mustBuild(t, r, bufferLogger(&bytes.Buffer{})), recv: recv, store: store}
}

func sign(body []byte) string {
	mac := hmac.New(sha256.New, []byte(evSecret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func (g *evRig) post(kind string, body []byte, sig, delivery string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, strings.Replace(IntegrationEventsPath, "{kind}", kind, 1), bytes.NewReader(body))
	if sig != "" {
		req.Header.Set("X-Hub-Signature-256", sig)
	}
	req.Header.Set("X-GitHub-Delivery", delivery)
	rec := httptest.NewRecorder()
	g.h.ServeHTTP(rec, req)
	return rec
}

func evBody(install string) []byte { return []byte(`{"installation":{"id":` + install + `}}`) }

func TestIntegrationEventsAcceptsAVerifiedDelivery(t *testing.T) {
	t.Parallel()
	g := newEvRig(t, &evStore{})
	b := evBody("42")
	rec := g.post("github", b, sign(b), "d-1")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	if len(g.recv.handled) != 1 || g.recv.handled[0].Org != evOrg || g.recv.handled[0].Kind != "github" {
		t.Fatalf("handled = %+v, want one event routed to %s", g.recv.handled, evOrg)
	}
}

// A bad or missing signature returns before the body is parsed or any lookup
// runs: the body is not even JSON, and the receiver never decodes it.
func TestIntegrationEventsSignatureComesFirst(t *testing.T) {
	t.Parallel()
	st := &evStore{}
	g := newEvRig(t, st)
	for name, sig := range map[string]string{"missing": "", "wrong": "sha256=" + strings.Repeat("0", 64)} {
		rec := g.post("github", []byte("{not json"), sig, "d-x")
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s signature: status = %d, want 401", name, rec.Code)
		}
	}
	if g.recv.parsed != 0 || st.lookups != 0 || len(st.seen) != 0 || len(g.recv.handled) != 0 {
		t.Errorf("parsed=%d lookups=%d seen=%d handled=%d, want all 0", g.recv.parsed, st.lookups, len(st.seen), len(g.recv.handled))
	}
}

// An installation nobody bound and a forged signature give the same answer
// byte for byte, so the route is no probe for which installations exist.
func TestIntegrationEventsUnknownInstallationLooksLikeABadSignature(t *testing.T) {
	t.Parallel()
	g := newEvRig(t, &evStore{})
	b := evBody("999")
	unknown := g.post("github", b, sign(b), "d-1")
	forged := g.post("github", b, "sha256="+strings.Repeat("0", 64), "d-2")
	if unknown.Code != http.StatusUnauthorized || forged.Code != unknown.Code || forged.Body.String() != unknown.Body.String() || !reflect.DeepEqual(evHeaders(forged), evHeaders(unknown)) {
		t.Fatalf("unknown = %d %q, forged = %d %q, want identical 401s (headers %v vs %v)", unknown.Code, unknown.Body, forged.Code, forged.Body, evHeaders(unknown), evHeaders(forged))
	}
	if len(g.recv.handled) != 0 {
		t.Error("an event for an unbound installation was handled")
	}
}

func TestIntegrationEventsRefusesAnOversizedBody(t *testing.T) {
	t.Parallel()
	g := newEvRig(t, &evStore{})
	big := append(evBody("42")[:len(evBody("42"))-1:len(evBody("42"))-1], bytes.Repeat([]byte(" "), IntegrationEventMaxBytes)...)
	// Declared length.
	rec := g.post("github", big, sign(big), "d-big")
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("declared length: status = %d, want 413", rec.Code)
	}
	// Undeclared length (chunked): the reader's own bound must stop it.
	req := httptest.NewRequest(http.MethodPost, strings.Replace(IntegrationEventsPath, "{kind}", "github", 1), noLen(big))
	req.ContentLength = -1
	req.Header.Set("X-Hub-Signature-256", sign(big))
	rec2 := httptest.NewRecorder()
	g.h.ServeHTTP(rec2, req)
	if rec2.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("undeclared length: status = %d, want 413", rec2.Code)
	}
	if g.recv.parsed != 0 {
		t.Error("an oversized body reached the receiver")
	}
	// A body at exactly the bound is read.
	ok := append(evBody("42")[:len(evBody("42"))-1:len(evBody("42"))-1], bytes.Repeat([]byte(" "), IntegrationEventMaxBytes-len(evBody("42"))+1)...)
	ok = append(ok[:IntegrationEventMaxBytes-1], '}')
	if len(ok) != IntegrationEventMaxBytes {
		t.Fatalf("fixture is %d bytes", len(ok))
	}
	if rec := g.post("github", ok, sign(ok), "d-edge"); rec.Code != http.StatusOK {
		t.Errorf("body of exactly the bound: status = %d, want 200", rec.Code)
	}
}

// noLen hides the length of b from httptest.NewRequest.
func noLen(b []byte) *noLenReader { return &noLenReader{r: bytes.NewReader(b)} }

type noLenReader struct{ r *bytes.Reader }

func (n *noLenReader) Read(p []byte) (int, error) { return n.r.Read(p) }

func TestIntegrationEventsDropsAReplay(t *testing.T) {
	t.Parallel()
	g := newEvRig(t, &evStore{})
	b := evBody("42")
	for i, want := range []int{200, 200} {
		if rec := g.post("github", b, sign(b), "d-same"); rec.Code != want {
			t.Fatalf("delivery %d: status = %d, want %d", i, rec.Code, want)
		}
	}
	if len(g.recv.handled) != 1 {
		t.Fatalf("handled %d times, want 1", len(g.recv.handled))
	}
	if rec := g.post("github", b, sign(b), "d-other"); rec.Code != 200 || len(g.recv.handled) != 2 {
		t.Errorf("a new delivery id must be handled: status %d, handled %d", rec.Code, len(g.recv.handled))
	}
}

// A handler that fails frees the delivery id, so the provider's redelivery
// runs again and is not swallowed as a replay.
func TestIntegrationEventsFailedHandlerIsRetriable(t *testing.T) {
	t.Parallel()
	g := newEvRig(t, &evStore{})
	b := evBody("42")
	g.recv.failure = errors.New("boom")
	if rec := g.post("github", b, sign(b), "d-1"); rec.Code != http.StatusInternalServerError {
		t.Fatalf("failing handler: status = %d, want 500", rec.Code)
	}
	g.recv.failure = nil
	if rec := g.post("github", b, sign(b), "d-1"); rec.Code != 200 || len(g.recv.handled) != 1 {
		t.Errorf("redelivery: status %d, handled %d, want 200 and 1", rec.Code, len(g.recv.handled))
	}
}

func TestIntegrationEventsUnknownKindIs404(t *testing.T) {
	t.Parallel()
	g := newEvRig(t, &evStore{})
	b := evBody("42")
	for _, k := range []string{"slack", "nonsense"} {
		if rec := g.post(k, b, sign(b), "d"); rec.Code != http.StatusNotFound {
			t.Errorf("kind %q: status = %d, want 404", k, rec.Code)
		}
	}
}

func TestIntegrationEventsSweepUsesTheRetention(t *testing.T) {
	t.Parallel()
	st := &evStore{expireOK: 3}
	NewIntegrationEventsAPI(nil, st, nil, nil).sweepOnce(context.Background())
	if st.expired != 7*24*3600 {
		t.Errorf("retention = %v seconds, want 7 days", st.expired)
	}
}

// A claim whose handler never finished is taken over once stale; one that is
// still fresh is in flight and is not handled twice; a finished one is a replay.
func TestIntegrationEventsClaimStates(t *testing.T) {
	t.Parallel()
	b := evBody("42")
	for _, tc := range []struct {
		name        string
		claim       evClaim
		wantHandled int
	}{
		{"stale unfinished claim is re-handled", evClaim{stale: true}, 1},
		{"fresh in-flight claim is not handled", evClaim{}, 0},
		{"done row is a replay", evClaim{done: true, stale: true}, 0},
	} {
		st := &evStore{}
		st.plant(evOrg, "d-claim", tc.claim)
		g := newEvRig(t, st)
		if rec := g.post("github", b, sign(b), "d-claim"); rec.Code != http.StatusOK {
			t.Errorf("%s: status = %d, want 200", tc.name, rec.Code)
		}
		if len(g.recv.handled) != tc.wantHandled {
			t.Errorf("%s: handled %d, want %d", tc.name, len(g.recv.handled), tc.wantHandled)
		}
		if tc.wantHandled == 1 && !st.seen[evKey("github", evUUID(evOrg), "d-claim")].done {
			t.Errorf("%s: the re-handled claim was not marked done", tc.name)
		}
	}
	// The stale window is the constant.
	st := &evStore{}
	st.plant(evOrg, "d-claim", evClaim{})
	g := newEvRig(t, st)
	g.post("github", b, sign(b), "d-claim")
	if st.staleArg != IntegrationEventClaimStale.Seconds() {
		t.Errorf("stale window = %v, want %v", st.staleArg, IntegrationEventClaimStale.Seconds())
	}
}

// Slack Connect can send one event id to several organizations: each handles it.
func TestIntegrationEventsSameDeliveryIDInTwoOrganizations(t *testing.T) {
	t.Parallel()
	g := newEvRig(t, &evStore{})
	for _, install := range []string{"42", "43"} {
		b := evBody(install)
		if rec := g.post("github", b, sign(b), "d-shared"); rec.Code != http.StatusOK {
			t.Fatalf("installation %s: status %d", install, rec.Code)
		}
	}
	if len(g.recv.handled) != 2 || g.recv.handled[0].Org == g.recv.handled[1].Org {
		t.Fatalf("handled = %+v, want one event per organization", g.recv.handled)
	}
}

// One installation held by two organizations: a delivery is handled once for
// each, and each claim is marked done (IMM-3416).
func TestIntegrationEventsSharedInstallationReachesEveryOrganization(t *testing.T) {
	t.Parallel()
	st := &evStore{}
	g := newEvRig(t, st)
	b := evBody("45")
	if rec := g.post("github", b, sign(b), "d-fan"); rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	got := map[string]int{}
	for _, ev := range g.recv.handled {
		got[ev.Org]++
	}
	if len(g.recv.handled) != 2 || got[evOrg] != 1 || got[evOrg2] != 1 {
		t.Fatalf("handled = %+v, want one event for each of %s and %s", g.recv.handled, evOrg, evOrg2)
	}
	for _, org := range []string{evOrg, evOrg2} {
		if c := st.seen[evKey("github", evUUID(org), "d-fan")]; c == nil || !c.done {
			t.Errorf("claim of %s = %+v, want done", org, c)
		}
	}
	// A replay of the whole delivery is handled by nobody.
	if rec := g.post("github", b, sign(b), "d-fan"); rec.Code != http.StatusOK || len(g.recv.handled) != 2 {
		t.Errorf("replay: status %d, handled %d, want 200 and still 2", rec.Code, len(g.recv.handled))
	}
}

// One organization's handler fails: the others are still handled, the answer
// is a 500, and GitHub's redelivery reaches only the organization that failed.
func TestIntegrationEventsRedeliveryReachesOnlyTheFailedOrganization(t *testing.T) {
	t.Parallel()
	st := &evStore{}
	g := newEvRig(t, st)
	b := evBody("45")
	g.recv.failOrg = evOrg2
	if rec := g.post("github", b, sign(b), "d-part"); rec.Code != http.StatusInternalServerError {
		t.Fatalf("one organization failing: status = %d, want 500", rec.Code)
	}
	if len(g.recv.handled) != 1 || g.recv.handled[0].Org != evOrg {
		t.Fatalf("handled = %+v, want only %s", g.recv.handled, evOrg)
	}
	if c := st.seen[evKey("github", evUUID(evOrg2), "d-part")]; c != nil {
		t.Errorf("the failed organization's claim = %+v, want forgotten", c)
	}
	g.recv.failOrg = ""
	if rec := g.post("github", b, sign(b), "d-part"); rec.Code != http.StatusOK {
		t.Fatalf("redelivery: status = %d, want 200", rec.Code)
	}
	if len(g.recv.handled) != 2 || g.recv.handled[1].Org != evOrg2 {
		t.Errorf("handled = %+v, want the redelivery to reach only %s", g.recv.handled, evOrg2)
	}
}

func evUUID(s string) pgtype.UUID {
	var u pgtype.UUID
	_ = u.Scan(s)
	return u
}

// evHeaders is a response's header map without X-Request-Id, which is unique
// per request by design.
func evHeaders(rec *httptest.ResponseRecorder) http.Header {
	h := rec.Header().Clone()
	h.Del("X-Request-Id")
	return h
}
