package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/andrewmyhre/huddle/db/sqlc"
	harnessv1 "github.com/andrewmyhre/huddle/harness/gen/harnessv1"
)

// IMM-3607: a running harness asks for fresh GitHub tokens; they are minted as
// a launch's, rate limited per session, and never logged, stored or evented.

type githubTokensSession struct {
	LabSession
	got []*harnessv1.GitHubTokens
}

func (s *githubTokensSession) RespondGitHubTokens(_ context.Context, r *harnessv1.GitHubTokens) error {
	s.got = append(s.got, r)
	return nil
}

// projectOnlyStore reads a project and nothing else: any other store call
// (an event append, a status write) panics on the nil interface, so a test
// that passes proves the request wrote nothing.
type projectOnlyStore struct{ sessionStore }

func (projectOnlyStore) GetProject(context.Context, pgtype.UUID) (sqlc.Project, error) {
	return sqlc.Project{}, nil
}

type refreshRig struct {
	*accessRig
	run  *sessionRun
	sess *githubTokensSession
	logs *observer.ObservedLogs
	mu   sync.Mutex
	now  time.Time
}

func newRefreshRig(t *testing.T) *refreshRig {
	t.Helper()
	a := newAccessRig(t)
	core, logs := observer.New(zapcore.DebugLevel)
	g := &refreshRig{accessRig: a, sess: &githubTokensSession{}, logs: logs, now: time.Unix(1_800_000_000, 0)}
	id, _ := newUUID()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	g.run = &sessionRun{
		ctx: ctx, log: zap.New(core), projectID: uuidString(id),
		c: &sessionRunner{
			store: projectOnlyStore{}, githubMint: a.acc,
			now: func() time.Time { g.mu.Lock(); defer g.mu.Unlock(); return g.now },
		},
		scrub: newLabScrubber([]byte("launch-secret-value")), githubLaunched: true,
	}
	return g
}

func (g *refreshRig) advance(d time.Duration) {
	g.mu.Lock()
	g.now = g.now.Add(d)
	g.mu.Unlock()
}

func (g *refreshRig) ask(id string) *harnessv1.GitHubTokens {
	g.run.serveGitHubTokens(g.sess, &harnessv1.FromHarness{Msg: &harnessv1.FromHarness_GithubTokensRequest{GithubTokensRequest: &harnessv1.GitHubTokensRequest{RequestId: id}}})
	return g.sess.got[len(g.sess.got)-1]
}

func (g *refreshRig) allLogs() string {
	var b strings.Builder
	for _, e := range g.logs.All() {
		b.WriteString(e.Message)
		for _, f := range e.Context {
			b.WriteString(" " + f.Key + "=" + f.String)
			if f.Interface != nil {
				raw, _ := json.Marshal(f.Interface)
				b.Write(raw)
			}
		}
	}
	for _, e := range g.accessRig.logs.All() {
		b.WriteString(e.Message)
		for _, f := range e.Context {
			b.WriteString(" " + f.Key + "=" + f.String)
		}
	}
	return b.String()
}

// Fresh tokens come back with the launch's scoping: the same mint request as
// a launch's (repository ids, the one permission set), never workflows.
func TestGitHubTokensRefreshUsesLaunchScoping(t *testing.T) {
	t.Parallel()
	g := newRefreshRig(t)
	g.acc.access(context.Background(), sqlc.Project{}) // the launch
	res := g.ask("r1")
	if res.GetRequestId() != "r1" || res.GetError() != "" || len(res.GetTokens()) != 1 {
		t.Fatalf("answer = %+v", res)
	}
	tok := res.GetTokens()[0]
	if tok.GetToken() != "ghs_secret2" || strings.Join(tok.GetRepositories(), ",") != "acme/api,acme/web" || !tok.GetExpiresAt().AsTime().Equal(time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("token = repos %v expires %v (value checked: %v)", tok.GetRepositories(), tok.GetExpiresAt().AsTime(), tok.GetToken() == "ghs_secret2")
	}
	if g.fake.count() != 2 {
		t.Fatalf("%d mints, want the launch's and the refresh's", g.fake.count())
	}
	a, _ := json.Marshal(g.fake.bodies[0])
	b, _ := json.Marshal(g.fake.bodies[1])
	if string(a) != string(b) {
		t.Errorf("refresh mint body %s differs from the launch's %s", b, a)
	}
	if strings.Contains(string(b), "workflows") {
		t.Errorf("mint body asks for workflows: %s", b)
	}
}

// A repository unlinked since the launch is in no token's list.
func TestGitHubTokensRefreshLeavesOutUnlinkedRepository(t *testing.T) {
	t.Parallel()
	g := newRefreshRig(t)
	g.q.mu.Lock()
	g.q.links = g.q.links[:1] // acme/web unlinked
	g.q.mu.Unlock()
	res := g.ask("r1")
	if len(res.GetTokens()) != 1 || strings.Join(res.GetTokens()[0].GetRepositories(), ",") != "acme/api" {
		t.Fatalf("answer = %+v", res)
	}
	if ids := g.fake.bodies[0]["repository_ids"]; len(ids.([]any)) != 1 {
		t.Errorf("the mint still asked for the unlinked repository: %v", ids)
	}
	// Unlinked altogether: an empty answer, no error, no mint.
	g.advance(2 * time.Minute)
	g.q.mu.Lock()
	g.q.links = nil
	g.q.mu.Unlock()
	n := g.fake.count()
	if res := g.ask("r2"); len(res.GetTokens()) != 0 || res.GetError() != "" || g.fake.count() != n {
		t.Errorf("no links: answer = %+v, mints %d -> %d", res, n, g.fake.count())
	}
}

// At most one answered request a minute; a refusal mints nothing.
func TestGitHubTokensRefreshIsRateLimited(t *testing.T) {
	t.Parallel()
	g := newRefreshRig(t)
	if res := g.ask("1"); len(res.GetTokens()) != 1 {
		t.Fatalf("first answer = %+v", res)
	}
	g.advance(59 * time.Second)
	res := g.ask("2")
	if len(res.GetTokens()) != 0 || res.GetError() != githubTokensTooSoonText || res.GetRequestId() != "2" {
		t.Fatalf("too soon: %+v", res)
	}
	if g.fake.count() != 1 {
		t.Errorf("a refused request minted: %d mints", g.fake.count())
	}
	g.advance(2 * time.Second)
	if res := g.ask("3"); len(res.GetTokens()) != 1 || res.GetError() != "" {
		t.Errorf("after a minute: %+v", res)
	}
}

func TestGitHubTokensRefusals(t *testing.T) {
	t.Parallel()
	stops := map[string]func(g *refreshRig){
		"stopping":     func(g *refreshRig) { g.run.stopping = true },
		"closing":      func(g *refreshRig) { g.run.closing = true },
		"stopped":      func(g *refreshRig) { g.run.userStopped = true },
		"not launched": func(g *refreshRig) { g.run.githubLaunched = false },
		"no minter":    func(g *refreshRig) { g.run.c.githubMint = nil },
	}
	for name, stop := range stops {
		g := newRefreshRig(t)
		stop(g)
		res := g.ask("1")
		if len(res.GetTokens()) != 0 || res.GetError() == "" || res.GetRequestId() != "1" || g.fake.count() != 0 {
			t.Errorf("%s: answer %+v, mints %d", name, res, g.fake.count())
		}
	}
	g := newRefreshRig(t)
	g.run.ctx = canceled()
	if res := g.ask("1"); len(res.GetTokens()) != 0 || res.GetError() == "" {
		t.Errorf("cancelled: %+v", res)
	}
}

// A GitHub failure is a fixed error, not GitHub's words, and mints no token.
func TestGitHubTokensMintFailure(t *testing.T) {
	t.Parallel()
	g := newRefreshRig(t)
	g.fake.mu.Lock()
	g.fake.status = http.StatusInternalServerError
	g.fake.mu.Unlock()
	res := g.ask("1")
	if len(res.GetTokens()) != 0 || res.GetError() != githubTokensFailedText {
		t.Errorf("answer = %+v", res)
	}
	// The repositories that failed are named, so the harness keeps their
	// credentials (IMM-3608).
	if got := strings.Join(res.GetFailedRepositories(), ","); got != "acme/api,acme/web" {
		t.Errorf("failed repositories = %q", got)
	}
}

// A successful answer names no failed repositories.
func TestGitHubTokensRefreshNamesNoFailureWhenAllMint(t *testing.T) {
	t.Parallel()
	g := newRefreshRig(t)
	if res := g.ask("1"); len(res.GetFailedRepositories()) != 0 {
		t.Errorf("failed repositories = %v", res.GetFailedRepositories())
	}
}

// No token value reaches a log line, and the run's scrubber learns every
// value (and its basic-auth form) before the answer goes out.
func TestGitHubTokensNeverLoggedAndScrubbed(t *testing.T) {
	t.Parallel()
	g := newRefreshRig(t)
	before := g.run.scrub.text("x ghs_secret1 y")
	if !strings.Contains(before, "ghs_secret1") {
		t.Fatalf("scrubber knew the token before it was issued: %q", before)
	}
	res := g.ask("1")
	tok := res.GetTokens()[0].GetToken()
	if tok != "ghs_secret1" {
		t.Fatalf("unexpected fixture token")
	}
	logs := g.allLogs()
	for _, v := range []string{tok, base64.StdEncoding.EncodeToString([]byte("x-access-token:" + tok))} {
		if strings.Contains(logs, v) {
			t.Errorf("a log line carries a token value form (%d bytes)", len(v))
		}
		if out := g.run.scrub.text("a " + v + " b"); strings.Contains(out, v) {
			t.Errorf("the scrubber lets a token form through")
		}
		if out := g.run.scrub.json([]byte(`{"k":"` + v + `"}`)); strings.Contains(string(out), v) {
			t.Errorf("the JSON scrubber lets a token form through")
		}
	}
	if g.run.scrub.text("launch-secret-value") != labRedacted {
		t.Error("learning a late secret lost the launch's")
	}
}
