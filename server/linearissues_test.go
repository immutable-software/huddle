package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// The Linear issue store and its background fetch (IMM-3370) without a
// database: an in-memory table, a fake token store and the fake Linear API
// (fakeLinearAPI, reached through the transport that refuses every host but
// api.linear.app). Never the real Linear API.

const (
	liTeamIMM = "11111111-aaaa-4bbb-8ccc-000000000001"
	liTeamOPS = "11111111-aaaa-4bbb-8ccc-000000000002"
)

var (
	liOrg     = pgtype.UUID{Bytes: [16]byte{1}, Valid: true}
	liProject = pgtype.UUID{Bytes: [16]byte{2}, Valid: true}
)

// memLinearIssues is linear_issues and the project's team links in memory.
type memLinearIssues struct {
	mu      sync.Mutex
	rows    map[string]sqlc.LinearIssue
	teams   []sqlc.ListProjectLinearTeamsRow
	upserts int
	now     func() time.Time
}

func (m *memLinearIssues) ListLinearIssues(_ context.Context, arg sqlc.ListLinearIssuesParams) ([]sqlc.LinearIssue, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []sqlc.LinearIssue
	for _, id := range arg.Identifiers {
		if r, ok := m.rows[id]; ok && r.OrganizationID == arg.OrganizationID {
			out = append(out, r)
		}
	}
	return out, nil
}

func (m *memLinearIssues) UpsertLinearIssue(_ context.Context, a sqlc.UpsertLinearIssueParams) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.upserts++
	if old, ok := m.rows[a.Identifier]; ok && old.LinearUpdatedAt.Time.After(a.LinearUpdatedAt.Time) {
		return 0, nil
	}
	m.rows[a.Identifier] = sqlc.LinearIssue{OrganizationID: a.OrganizationID, Identifier: a.Identifier, IssueID: a.IssueID, TeamID: a.TeamID,
		StateID: a.StateID, StateName: a.StateName, StateType: a.StateType, Url: a.Url, LinearUpdatedAt: a.LinearUpdatedAt,
		FetchedAt: pgtype.Timestamptz{Time: m.now(), Valid: true}}
	return 1, nil
}

func (m *memLinearIssues) ListProjectLinearTeams(_ context.Context, project pgtype.UUID) ([]sqlc.ListProjectLinearTeamsRow, error) {
	if project != liProject {
		return nil, nil
	}
	return m.teams, nil
}

type fakeIssueTokens struct {
	mu         sync.Mutex
	token      string
	err        error
	reconnects int
}

func (f *fakeIssueTokens) AccessToken(context.Context, pgtype.UUID) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.token, f.err
}

func (f *fakeIssueTokens) MarkNeedsReconnect(context.Context, pgtype.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reconnects++
	f.err = ErrLinearReconnect
	return nil
}

// issueQuery is one issues query the fake Linear received.
type issueQuery struct {
	Team    string
	Numbers []int
}

// liRig is a store over the in-memory table, a fake clock whose waits
// advance it, and the fake Linear.
type liRig struct {
	t       *testing.T
	l       *LinearIssues
	mem     *memLinearIssues
	tokens  *fakeIssueTokens
	lin     *fakeLinearAPI
	mu      sync.Mutex
	now     time.Time
	waits   []time.Duration
	queries []issueQuery
	// answer, when set, answers a query instead of the default (every
	// number asked for exists, in a started state).
	answer func(w http.ResponseWriter, q issueQuery) bool
}

func newLIRig(t *testing.T) *liRig {
	r := &liRig{t: t, lin: newFakeLinearAPI(t), now: time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC),
		tokens: &fakeIssueTokens{token: fakeLinearAccess + "-1"}}
	r.mem = &memLinearIssues{rows: map[string]sqlc.LinearIssue{}, now: r.clock,
		teams: []sqlc.ListProjectLinearTeamsRow{{OrganizationID: liOrg, TeamID: liTeamIMM, TeamKey: "IMM"}, {OrganizationID: liOrg, TeamID: liTeamOPS, TeamKey: "OPS"}}}
	r.lin.issues = func(w http.ResponseWriter, body []byte) {
		var req struct {
			Variables issueQuery `json:"variables"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			t.Errorf("issues query body: %v", err)
		}
		q := req.Variables
		r.mu.Lock()
		r.queries = append(r.queries, q)
		answer := r.answer
		r.mu.Unlock()
		if answer != nil && answer(w, q) {
			return
		}
		key := map[string]string{liTeamIMM: "IMM", liTeamOPS: "OPS"}[q.Team]
		var nodes []string
		for _, n := range q.Numbers {
			nodes = append(nodes, fmt.Sprintf(`{"id":"issue-%s-%d","identifier":"%s-%d","url":"https://linear.app/acme/issue/%s-%d","updatedAt":"2026-12-14T11:00:00Z","team":{"id":"%s","key":"%s"},"state":{"id":"state-1","name":"In Progress","type":"started"}}`,
				key, n, key, n, key, n, q.Team, key))
		}
		w.Header().Set("X-RateLimit-Requests-Remaining", "4000")
		_, _ = fmt.Fprintf(w, `{"data":{"issues":{"nodes":[%s]}}}`, strings.Join(nodes, ","))
	}
	r.l = newLinearIssues(r.mem, r.tokens, r.lin.client(), nil)
	r.l.now = r.clock
	r.l.wait = func(ctx context.Context, d time.Duration) error {
		r.mu.Lock()
		r.waits = append(r.waits, d)
		r.now = r.now.Add(d)
		r.mu.Unlock()
		return ctx.Err()
	}
	stop := r.l.Start(context.Background())
	t.Cleanup(stop)
	return r
}

func (r *liRig) clock() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.now
}

func (r *liRig) advance(d time.Duration) {
	r.mu.Lock()
	r.now = r.now.Add(d)
	r.mu.Unlock()
}

// lookup reads and then waits for the fetches it queued.
func (r *liRig) lookup(keys ...string) map[string]LinearIssue {
	r.t.Helper()
	got, err := r.l.Lookup(context.Background(), liOrg, liProject, keys)
	if err != nil {
		r.t.Fatal(err)
	}
	r.l.wg.Wait()
	return got
}

func (r *liRig) seen() []issueQuery {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]issueQuery(nil), r.queries...)
}

func TestLinearIssuesBatchPerTeam(t *testing.T) {
	r := newLIRig(t)
	var keys []string
	for i := 1; i <= 120; i++ {
		keys = append(keys, fmt.Sprintf("IMM-%d", i))
	}
	keys = append(keys, "ops-7", "OPS-8", "OPS-9")
	if got := r.lookup(keys...); len(got) != 0 {
		t.Fatalf("a first read answers nothing yet, got %d", len(got))
	}
	qs := r.seen()
	per := map[string][]int{}
	for _, q := range qs {
		if len(q.Numbers) > 50 {
			t.Errorf("a query named %d issues, want at most 50", len(q.Numbers))
		}
		per[q.Team] = append(per[q.Team], len(q.Numbers))
	}
	sort.Ints(per[liTeamIMM])
	if fmt.Sprint(per[liTeamIMM]) != "[20 50 50]" || fmt.Sprint(per[liTeamOPS]) != "[3]" || len(qs) != 4 {
		t.Fatalf("queries per team = %v, want IMM [20 50 50] and OPS [3]", per)
	}
	for _, h := range r.lin.hosts {
		if h != "https://api.linear.app" {
			t.Errorf("called %s", h)
		}
	}
	got := r.lookup(keys...)
	if len(got) != 123 || len(r.seen()) != 4 {
		t.Fatalf("second read: %d rows, %d queries; want 123 rows and no new query", len(got), len(r.seen()))
	}
	iss := got["OPS-7"]
	if iss.StateName != "In Progress" || iss.StateType != "started" || iss.URL != "https://linear.app/acme/issue/OPS-7" || iss.TeamID != liTeamOPS || iss.Stale {
		t.Errorf("OPS-7 = %+v", iss)
	}
}

func TestLinearIssuesDeduplicates(t *testing.T) {
	r := newLIRig(t)
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	r.answer = func(w http.ResponseWriter, q issueQuery) bool {
		started <- struct{}{}
		<-release
		return false
	}
	if _, err := r.l.Lookup(context.Background(), liOrg, liProject, []string{"IMM-1", "imm-1", " IMM-2 ", "IMM-1"}); err != nil {
		t.Fatal(err)
	}
	<-started
	// The same keys while the first query is in flight are not queued again.
	if _, err := r.l.Lookup(context.Background(), liOrg, liProject, []string{"IMM-1", "IMM-2"}); err != nil {
		t.Fatal(err)
	}
	close(release)
	r.l.wg.Wait()
	qs := r.seen()
	if len(qs) != 1 || fmt.Sprint(qs[0].Numbers) != "[1 2]" {
		t.Fatalf("queries = %+v, want one for [1 2]", qs)
	}
	// A key Linear did not answer is not asked for again on the next read.
	r.answer = func(w http.ResponseWriter, q issueQuery) bool {
		_, _ = w.Write([]byte(`{"data":{"issues":{"nodes":[]}}}`))
		return true
	}
	r.lookup("IMM-404")
	r.lookup("IMM-404")
	if n := len(r.seen()); n != 2 {
		t.Errorf("queries after two reads of a missing issue = %d, want 2 (one for it)", n)
	}
}

func TestLinearIssuesStaleness(t *testing.T) {
	r := newLIRig(t)
	r.lookup("IMM-1")
	if len(r.seen()) != 1 {
		t.Fatal("the miss was not fetched")
	}
	r.advance(LinearIssueStaleAfter - time.Minute)
	if got := r.lookup("IMM-1"); got["IMM-1"].Stale || len(r.seen()) != 1 {
		t.Fatalf("a fresh row: %+v, %d queries; want fresh and no query", got["IMM-1"], len(r.seen()))
	}
	r.advance(2 * time.Minute)
	got := r.lookup("IMM-1")
	if !got["IMM-1"].Stale || got["IMM-1"].StateName != "In Progress" {
		t.Errorf("a stale row is still answered and marked stale: %+v", got["IMM-1"])
	}
	if len(r.seen()) != 2 {
		t.Errorf("a stale row queues a fetch: %d queries, want 2", len(r.seen()))
	}
	if got := r.lookup("IMM-1"); got["IMM-1"].Stale {
		t.Errorf("after the refetch the row is fresh: %+v", got["IMM-1"])
	}
}

func TestLinearIssuesSkipsUnlinkedTeams(t *testing.T) {
	r := newLIRig(t)
	r.mem.teams = r.mem.teams[:1] // IMM only
	// A stored row of a team the project does not link is not answered.
	r.mem.rows["OPS-1"] = sqlc.LinearIssue{OrganizationID: liOrg, Identifier: "OPS-1", TeamID: liTeamOPS, StateName: "Todo", StateType: "unstarted",
		FetchedAt: pgtype.Timestamptz{Time: r.now, Valid: true}}
	// A row under a linked key whose team id is not the linked team's.
	r.mem.rows["IMM-5"] = sqlc.LinearIssue{OrganizationID: liOrg, Identifier: "IMM-5", TeamID: liTeamOPS, StateName: "Todo", StateType: "unstarted",
		FetchedAt: pgtype.Timestamptz{Time: r.now, Valid: true}}
	got := r.lookup("OPS-1", "JIRA-12", "not a key", "IMM-0")
	if len(got) != 0 || len(r.seen()) != 0 {
		t.Fatalf("unlinked keys: %v, %d queries; want nothing", got, len(r.seen()))
	}
	got = r.lookup("IMM-5")
	if _, ok := got["IMM-5"]; ok {
		t.Errorf("a row of another team was answered")
	}
	if qs := r.seen(); len(qs) != 1 || qs[0].Team != liTeamIMM {
		t.Errorf("queries = %+v, want one for the linked team", qs)
	}
	// Another organization's project links count for nothing.
	r.mem.teams = []sqlc.ListProjectLinearTeamsRow{{OrganizationID: pgtype.UUID{Bytes: [16]byte{9}, Valid: true}, TeamID: liTeamOPS, TeamKey: "OPS"}}
	if got := r.lookup("OPS-2"); len(got) != 0 || len(r.seen()) != 1 {
		t.Errorf("a link of another organization was used")
	}
}

func TestLinearIssuesRateLimitBackoff(t *testing.T) {
	r := newLIRig(t)
	calls := 0
	r.answer = func(w http.ResponseWriter, q issueQuery) bool {
		calls++
		switch calls {
		case 1:
			// Linear's rate limit: a GraphQL RATELIMITED error with the reset
			// in epoch milliseconds.
			w.Header().Set("X-RateLimit-Requests-Remaining", "0")
			w.Header().Set("X-RateLimit-Requests-Reset", fmt.Sprint(r.clock().Add(2*time.Minute).UnixMilli()))
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"errors":[{"message":"Rate limit exceeded","extensions":{"code":"RATELIMITED"}}]}`))
			return true
		case 2:
			// A 429 with no reset: the doubling backoff from 30 seconds.
			w.WriteHeader(http.StatusTooManyRequests)
			return true
		case 3:
			w.WriteHeader(http.StatusTooManyRequests)
			return true
		}
		return false
	}
	r.lookup("IMM-1", "IMM-2")
	qs := r.seen()
	if len(qs) != 4 {
		t.Fatalf("queries = %d, want 4 (three refused, then answered)", len(qs))
	}
	for _, q := range qs {
		if fmt.Sprint(q.Numbers) != "[1 2]" {
			t.Errorf("a retried query lost keys: %v", q.Numbers)
		}
	}
	want := []time.Duration{2 * time.Minute, 30 * time.Second, time.Minute}
	if fmt.Sprint(r.waits) != fmt.Sprint(want) {
		t.Errorf("waits = %v, want %v", r.waits, want)
	}
	if len(r.lookup("IMM-1", "IMM-2")) != 2 {
		t.Errorf("the issues were not stored after the backoff")
	}
	// A budget nearly spent pauses the organization until the reset before
	// the next query.
	r.answer = func(w http.ResponseWriter, q issueQuery) bool {
		w.Header().Set("X-RateLimit-Requests-Remaining", "2")
		w.Header().Set("X-RateLimit-Requests-Reset", fmt.Sprint(r.clock().Add(5*time.Minute).UnixMilli()))
		_, _ = w.Write([]byte(`{"data":{"issues":{"nodes":[]}}}`))
		return true
	}
	r.mu.Lock()
	r.waits = nil
	r.mu.Unlock()
	r.lookup("IMM-10")
	r.lookup("IMM-11")
	if fmt.Sprint(r.waits) != fmt.Sprint([]time.Duration{5 * time.Minute}) {
		t.Errorf("waits after a low budget = %v, want [5m0s]", r.waits)
	}
}

func TestLinearIssues401MarksNeedsReconnect(t *testing.T) {
	r := newLIRig(t)
	r.tokens.token = "revoked-token" // the fake answers 401 to it
	r.lookup("IMM-1")
	if r.tokens.reconnects != 1 {
		t.Fatalf("reconnects = %d, want 1", r.tokens.reconnects)
	}
	if len(r.seen()) != 0 || len(r.mem.rows) != 0 {
		t.Errorf("a refused grant stored something")
	}
	// The organization now needs to reconnect: no further call to Linear.
	before := r.lin.count("/graphql")
	r.advance(LinearIssueStaleAfter + time.Minute)
	r.lookup("IMM-1", "IMM-2")
	if r.lin.count("/graphql") != before || r.tokens.reconnects != 1 {
		t.Errorf("Linear was called again after needs_reconnect")
	}
}

func TestLinearIssuesNotStartedFetchesNothing(t *testing.T) {
	lin := newFakeLinearAPI(t)
	mem := &memLinearIssues{rows: map[string]sqlc.LinearIssue{}, now: time.Now,
		teams: []sqlc.ListProjectLinearTeamsRow{{OrganizationID: liOrg, TeamID: liTeamIMM, TeamKey: "IMM"}}}
	l := newLinearIssues(mem, &fakeIssueTokens{token: fakeLinearAccess}, lin.client(), nil)
	if got, err := l.Lookup(context.Background(), liOrg, liProject, []string{"IMM-1"}); err != nil || len(got) != 0 {
		t.Fatalf("lookup = %v, %v", got, err)
	}
	l.wg.Wait()
	if lin.count("/graphql") != 0 {
		t.Errorf("a store that was not started called Linear")
	}
	var nilStore *LinearIssues
	if got, err := nilStore.Lookup(context.Background(), liOrg, liProject, []string{"IMM-1"}); err != nil || len(got) != 0 {
		t.Errorf("a nil store answers nothing: %v, %v", got, err)
	}
}
