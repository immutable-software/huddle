package server

import (
	"context"
	"encoding/base64"
	"time"

	"go.uber.org/zap"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/andrewmyhre/huddle/db/sqlc"
	harnessv1 "github.com/andrewmyhre/huddle/harness/gen/harnessv1"
)

// A running harness refreshing its GitHub tokens (IMM-3607, epic IMM-3606,
// ADR 0004 section 8.2 option C). The launch's installation tokens last one
// hour (sessiongithub.go); a harness that outlives them sends a
// GitHubTokensRequest on its live stream and gets a GitHubTokens back. The
// tokens are minted by the same code as a launch's (GitHubSessionAccess.access
// over the project's links as they are now), so each installation gets one
// token narrowed to its linked repositories with the launch's permissions,
// never workflows; a repository unlinked since the launch is in no token's
// list and an installation that no longer resolves has no token. An
// installation that resolves but fails to mint (GitHub down, suspended) has
// its repositories in FailedRepositories, so the harness keeps their old
// credentials rather than reading the gap as an unlink (IMM-3608).
//
// Nothing here stores or logs a token. The values go in the answer and the
// run's scrubber (labScrubber.learn) and nowhere else: not an event, not the
// session row, and the log lines name the request and counts only.

// Fixed texts of a refused GitHub tokens request.
const (
	githubTokensStoppedText     = "the session is stopping or has stopped, so no GitHub tokens are issued"
	githubTokensTooSoonText     = "GitHub tokens were issued to this session less than a minute ago; try again shortly"
	githubTokensNotLaunchedText = "this session was launched with no linked repositories, so no GitHub tokens are issued"
	githubTokensFailedText      = "GitHub tokens could not be issued"
)

// githubTokensMinInterval is the least time between two answered requests of
// one session.
const githubTokensMinInterval = time.Minute

// githubTokenMinter mints a project's session tokens; GitHubSessionAccess is
// one.
type githubTokenMinter interface {
	access(ctx context.Context, project sqlc.Project) (gitHubLaunch, []SessionNotice)
}

// githubTokensResponder is a session that can answer a GitHubTokensRequest;
// the hub's Session does.
type githubTokensResponder interface {
	RespondGitHubTokens(ctx context.Context, result *harnessv1.GitHubTokens) error
}

// githubTokensAllowed says whether this run may be given tokens now, and the
// refusal text when not. A request that is allowed uses up the run's minute.
func (r *sessionRun) githubTokensAllowed() (string, bool) {
	if r.ctx.Err() != nil {
		return githubTokensStoppedText, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case r.stopping || r.closing || r.userStopped:
		return githubTokensStoppedText, false
	case !r.githubLaunched:
		return githubTokensNotLaunchedText, false
	}
	now := r.c.now()
	if !r.githubAskedAt.IsZero() && now.Sub(r.githubAskedAt) < githubTokensMinInterval {
		return githubTokensTooSoonText, false
	}
	r.githubAskedAt = now
	return "", true
}

// serveGitHubTokens handles a GitHubTokensRequest of the run's harness,
// reporting whether m was one.
func (r *sessionRun) serveGitHubTokens(sess LabSession, m *harnessv1.FromHarness) bool {
	q := m.GetGithubTokensRequest()
	if q == nil {
		return false
	}
	rid := q.GetRequestId()
	if rid == "" {
		r.log.Warn("session: a GitHub tokens request with no request id was ignored")
		return true
	}
	rs, ok := sess.(githubTokensResponder)
	if !ok {
		r.log.Warn("session: the harness session cannot be sent GitHub tokens", zap.String("request_id", rid))
		return true
	}
	res := &harnessv1.GitHubTokens{RequestId: rid}
	if why, ok := r.githubTokensAllowed(); !ok {
		res.Error = why
	} else {
		r.mintGitHubTokens(res)
	}
	sctx, cancel := context.WithTimeout(context.WithoutCancel(r.ctx), labWriteTimeout)
	defer cancel()
	if err := rs.RespondGitHubTokens(sctx, res); err != nil {
		r.log.Warn("session: GitHub tokens were not delivered", zap.String("request_id", rid), zap.Error(err))
	}
	return true
}

// mintGitHubTokens fills res from the project's links as they are now.
func (r *sessionRun) mintGitHubTokens(res *harnessv1.GitHubTokens) {
	minter := r.c.githubMint
	pid, err := parseUUID(r.projectID)
	if minter == nil || err != nil {
		res.Error = githubTokensFailedText
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.ctx), 2*labWriteTimeout)
	defer cancel()
	project, err := r.c.store.GetProject(ctx, pid)
	if err != nil {
		r.log.Warn("session: GitHub tokens could not be issued: the project was not read",
			zap.String("request_id", res.GetRequestId()), zap.Error(err))
		res.Error = githubTokensFailedText
		return
	}
	launch, notices := minter.access(ctx, project)
	if !launch.set() {
		if len(notices) > 0 {
			// A failure (or an installation gone): no token to give, and the
			// notice texts are not for the harness. The launch path has
			// already logged the cause.
			r.log.Warn("session: no GitHub tokens could be issued", zap.String("request_id", res.GetRequestId()), zap.Int("notices", len(notices)))
			res.Error = githubTokensFailedText
			res.FailedRepositories = append([]string(nil), launch.failed...)
		}
		// No notice: the project has no links now. An empty answer.
		return
	}
	for _, t := range launch.tokens {
		// The scrubber first, so no value is ever sent before it is known.
		r.scrub.learn([]byte(t.token), []byte(base64.StdEncoding.EncodeToString([]byte("x-access-token:"+t.token))))
		res.Tokens = append(res.Tokens, &harnessv1.GitHubToken{
			Repositories: append([]string(nil), t.repos...),
			Token:        t.token,
			ExpiresAt:    timestamppb.New(t.expires),
		})
	}
	// An installation that failed to mint is still linked: the harness keeps
	// the credential it has for these until it expires (IMM-3608).
	res.FailedRepositories = append([]string(nil), launch.failed...)
	r.log.Info("session: GitHub tokens issued", zap.String("request_id", res.GetRequestId()), zap.Int("tokens", len(res.Tokens)), zap.Int("failed_repositories", len(res.FailedRepositories)))
}
