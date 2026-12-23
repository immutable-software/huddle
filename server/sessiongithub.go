package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/harness/gen/harnessv1"
	"github.com/andrewmyhre/huddle/harness/runtime"
	"github.com/andrewmyhre/huddle/integrations"
	"github.com/andrewmyhre/huddle/integrations/github"
	"github.com/andrewmyhre/huddle/volumes"
)

// A scoped GitHub installation token at session launch and resume (IMM-3004,
// ADR 0004 section 8.2 option B). Every launch path (create, a dispatched
// child, resume and restart) asks GitHubSessionAccess for one through
// SessionAPI.withGitHubAccess, so a launch has a token as fresh as the launch
// and a link removed since applies from the next one.
//
// The token is never stored. It lives in the launch's plan (labPlan.github, a
// redacting type), is copied into the harness's env at launchSession, and is
// carried to the pod the way every project secret is (the per-launch Secret
// the driver builds from spec.Env). It is not in a table, an event, a log
// line or the stored session row, and its value is added to the run's
// scrubber and to the names the harness redacts.
//
// One token per installation (IMM-3420): a project may link repositories on
// several GitHub accounts, each reached through its own installation, and one
// installation token covers only its own installation's repositories. So the
// launch mints one token per installation its links use, each narrowed to
// that installation's linked repositories, and delivers each in its own env
// name (GitHubCredentialEnvPrefix + n). HUDDLE_REPO_CLONES names, for each
// repository, the env name of its token (RepoClone.Credential, a name, never
// a value); the harness clones each repository with its token and stores it
// in that repository's own git config (a repo-local credential helper reading
// a token file in the clone's .git), so the agent's plain git fetch and git
// push use the right token, and `git credential fill` returns it for gh
// (IMM-3421).
//
// Expiry: an installation token lasts one hour (GitHub's rule; the earliest
// expires_at is exported as GitHubTokenExpiresEnv). A session that outlives
// it has a pod whose pushes fail with 401 until its next launch: a resume or
// restart mints new tokens, and the harness's clone step rewrites every
// repository's stored credential from them (or removes it when the launch has
// none). That clone step is the one place a stored credential is written.
// A running harness can ask the hub for fresh tokens (IMM-3607, ADR 0004 8.2
// option C, harnessgithubrefresh.go): the same minter, the project's links as
// they are now, at most once a minute per session, and every new value is
// added to the run's scrubber. The answer also names the repositories whose
// installation failed to mint (gitHubLaunch.failed), so the harness keeps
// their credentials rather than reading the gap as an unlink (IMM-3608; the
// harness side is harnesses/claude/src/githubRefresh.ts).

const (
	// GitHubTokenEnv is the token for gh. With one installation it is also
	// what git uses, through the git config env below; with several it is the
	// first installation's token (gh reads the current repository's token
	// through git once IMM-3421's wrapper lands).
	GitHubTokenEnv = "GH_TOKEN"
	// GitHubCredentialEnvPrefix names each installation's token:
	// HUDDLE_GITHUB_TOKEN_1, _2, ... in link order.
	GitHubCredentialEnvPrefix = "HUDDLE_GITHUB_TOKEN_"
	// GitHubTokenExpiresEnv is when the first token stops working (RFC
	// 3339), so an agent can tell an expired token from a refused one.
	GitHubTokenExpiresEnv = "HUDDLE_GITHUB_TOKEN_EXPIRES_AT"
	// GitHubRepositoriesEnv lists the repositories the tokens reach.
	GitHubRepositoriesEnv = "HUDDLE_GITHUB_REPOSITORIES"
	// RepoClonesEnv is what the harness clones before the agent's first turn
	// (IMM-3041): a JSON list of {repository, path, credential}, path being
	// where the repository lives in the session's repository workspace
	// (/repos/<folder>) and credential the env name of its token (none when
	// its installation's token could not be minted).
	RepoClonesEnv = "HUDDLE_REPO_CLONES"
)

// RepoClone is one linked repository, where it is cloned and the env name of
// its token.
type RepoClone struct {
	Repository string `json:"repository"`
	Path       string `json:"path"`
	Credential string `json:"credential,omitempty"`
}

// repoClones gives each repository its folder in the workspace: its name,
// lowercased, and "<owner>-<name>" when that is taken by another repository
// (or the name is not a plain folder name), with a numeric suffix as the last
// resort. The input is in link order, so the choice is the same at every
// launch of a session and a resume finds each clone where it left it.
func repoClones(repos []string) []RepoClone {
	taken := map[string]bool{}
	out := make([]RepoClone, 0, len(repos))
	for _, full := range repos {
		owner, name, ok := strings.Cut(strings.ToLower(full), "/")
		if !ok {
			continue
		}
		folder := name
		if folder == "" || strings.HasPrefix(folder, ".") || strings.ContainsAny(folder, "/\\ ") || taken[folder] {
			folder = owner + "-" + name
		}
		base := folder
		for i := 2; taken[folder] || strings.HasPrefix(folder, "."); i++ {
			folder = base + "-" + strconv.Itoa(i)
		}
		taken[folder] = true
		out = append(out, RepoClone{Repository: full, Path: volumes.SessionReposPath + "/" + folder})
	}
	return out
}

// The notice codes of a launch's GitHub access.
const (
	// NoticeGitHubUnavailable: the token could not be minted, so the session
	// runs without git access to the linked repositories.
	NoticeGitHubUnavailable = "github_unavailable"
	// NoticeGitHubSuspended: an installation is suspended on GitHub, so its
	// repositories have no git access (the others still do).
	NoticeGitHubSuspended = "github_suspended"
	// NoticeGitHubOff: the project has linked repositories but the
	// organization's GitHub integration is missing or disabled (IMM-3052).
	NoticeGitHubOff = "github_off"
	// NoticeRepoClonesUnsupported: the session's image does not clone
	// repositories (IMM-3052).
	NoticeRepoClonesUnsupported = "repo_clones_unsupported"
)

// gitHubLaunch is a launch's tokens. It redacts itself everywhere it could be
// formatted or encoded; only apply reads the values.
type gitHubLaunch struct {
	// tokens is one per installation the links use and could be minted, in
	// link order.
	tokens []launchToken
	// failed is every linked repository whose installation was resolved but
	// could not be minted a token (a GitHub error or a suspension), in link
	// order. A refresh tells a harness these apart from a repository that is
	// no longer linked (IMM-3608).
	failed []string
	// clones and workspace are the launch's repository workspace (IMM-3041):
	// set whenever the project has linked repositories, token or not, so a
	// session whose mint failed still has its workspace (and the harness
	// reports each clone it could not make).
	clones    []RepoClone
	workspace *runtime.RepoWorkspace
}

// launchToken is one installation's token and the repositories it reaches.
type launchToken struct {
	token   string
	expires time.Time
	repos   []string
	// account is the installation's GitHub account, lowercased, as the
	// repositories' URLs name it.
	account string
}

func (gitHubLaunch) String() string               { return "[redacted github launch token]" }
func (gitHubLaunch) GoString() string             { return "server.gitHubLaunch{[redacted]}" }
func (gitHubLaunch) MarshalJSON() ([]byte, error) { return []byte(`"[redacted]"`), nil }
func (g gitHubLaunch) set() bool                  { return len(g.tokens) > 0 }

// repos is every repository a token reaches, in link order.
func (g gitHubLaunch) repos() []string {
	var out []string
	for _, t := range g.tokens {
		out = append(out, t.repos...)
	}
	return out
}

// credentialEnv is the env name of the n-th token (from 0).
func credentialEnv(n int) string { return GitHubCredentialEnvPrefix + strconv.Itoa(n+1) }

// gitHeaderConfig sets the GIT_CONFIG_* extraheaders: with one token one
// for all of github.com (as before IMM-3420); with several, one per token
// for its account's path, http.https://github.com/<account>/.extraheader
// (git matches http.<url> by path prefix), so each repository gets its own
// installation's token even from an image whose harness predates the
// per-repository credentials. A token with no usable account name gets no
// header (its repositories rely on their stored credential). It returns the
// names to redact and the values to scrub.
func gitHeaderConfig(tokens []launchToken, env map[string]string) (names []string, values [][]byte) {
	header := func(tok string) string {
		return "Authorization: basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+tok))
	}
	n := 0
	add := func(key, tok string) {
		h := header(tok)
		k := "GIT_CONFIG_VALUE_" + strconv.Itoa(n)
		env["GIT_CONFIG_KEY_"+strconv.Itoa(n)] = key
		env[k] = h
		names = append(names, k)
		values = append(values, []byte(h))
		n++
	}
	if len(tokens) == 1 {
		add("http.https://github.com/.extraheader", tokens[0].token)
	} else {
		for _, t := range tokens {
			if githubAccountRe.MatchString(t.account) {
				add("http.https://github.com/"+t.account+"/.extraheader", t.token)
			}
		}
	}
	if n > 0 {
		env["GIT_CONFIG_COUNT"] = strconv.Itoa(n)
	}
	return names, values
}

// githubAccountRe is a GitHub account name as it may go in a config key.
var githubAccountRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,38}$`)

// apply puts the tokens in env: each in its own GitHubCredentialEnvPrefix
// name, which the clone list names per repository; the first as GH_TOKEN
// for gh; and http.extraheaders over GIT_CONFIG_* for git (gitHeaderConfig:
// what flow_git does for one process, here for the pod), so an image whose
// harness predates per-repository credentials still pushes. With several
// tokens each header is scoped to its account's path: one github.com-wide
// header would send one installation's token for every repository, and
// GitHub answers a wrong token with 404 rather than asking for another. It
// returns the
// names the harness must redact and the values the run must scrub. The git
// config is skipped when env already carries a GIT_CONFIG_COUNT, which it
// would clobber. The server's values win over a project secret of the same
// name.
func (g gitHubLaunch) apply(env map[string]string) (names []string, values [][]byte) {
	if len(g.clones) > 0 {
		if b, err := json.Marshal(g.clones); err == nil {
			env[RepoClonesEnv] = string(b)
		}
	}
	if !g.set() {
		return nil, nil
	}
	var expires time.Time
	for i, t := range g.tokens {
		n := credentialEnv(i)
		env[n] = t.token
		names = append(names, n)
		values = append(values, []byte(t.token), []byte(base64.StdEncoding.EncodeToString([]byte("x-access-token:"+t.token))))
		if !t.expires.IsZero() && (expires.IsZero() || t.expires.Before(expires)) {
			expires = t.expires
		}
	}
	first := g.tokens[0].token
	env[GitHubTokenEnv] = first
	names = append(names, GitHubTokenEnv)
	if _, taken := env["GIT_CONFIG_COUNT"]; !taken {
		n, v := gitHeaderConfig(g.tokens, env)
		names = append(names, n...)
		values = append(values, v...)
	}
	if !expires.IsZero() {
		env[GitHubTokenExpiresEnv] = expires.UTC().Format(time.RFC3339)
	}
	if r := g.repos(); len(r) > 0 {
		env[GitHubRepositoriesEnv] = strings.Join(r, ",")
	}
	return names, values
}

// githubSessionQueries are the reads the minter makes.
type githubSessionQueries interface {
	GetOrganizationIntegration(ctx context.Context, arg sqlc.GetOrganizationIntegrationParams) (sqlc.OrganizationIntegration, error)
	ListGitHubSessionRepositories(ctx context.Context, projectID pgtype.UUID) ([]sqlc.ListGitHubSessionRepositoriesRow, error)
	githubInstallationLister
}

// GitHubSessionAccess mints a launch's token. Build it with
// NewGitHubSessionAccess.
type GitHubSessionAccess struct {
	q    githubSessionQueries
	gh   *github.GitHub
	host integrations.Host
	log  *zap.Logger
}

// NewGitHubSessionAccess returns the minter over pool. Every GitHub call goes
// through the public-address client (newProviderClient with no private
// ranges): a private address is refused after DNS, no proxy, no redirect.
func NewGitHubSessionAccess(pool *pgxpool.Pool, gh *github.GitHub, log *zap.Logger) *GitHubSessionAccess {
	return newGitHubSessionAccess(sqlc.New(pool), gh, newProviderClient(nil), log)
}

// newGitHubSessionAccess is NewGitHubSessionAccess with the queries and the
// client given; a nil client refuses every call.
func newGitHubSessionAccess(q githubSessionQueries, gh *github.GitHub, client *http.Client, log *zap.Logger) *GitHubSessionAccess {
	if log == nil {
		log = zap.NewNop()
	}
	return &GitHubSessionAccess{q: q, gh: gh, host: linkHost{client: client}, log: log}
}

// access is the launch's token and notices for project. No notice and no
// token: the project has no linked repository, or no enabled GitHub
// integration. A failure never refuses the launch it is a
// notice the session shows.
func (a *GitHubSessionAccess) access(ctx context.Context, project sqlc.Project) (gitHubLaunch, []SessionNotice) {
	row, err := a.q.GetOrganizationIntegration(ctx, sqlc.GetOrganizationIntegrationParams{OrganizationID: project.OrganizationID, Kind: integrations.KindGitHub})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !row.Enabled) {
		// Linked repositories nobody can clone: say so (IMM-3052). The read is
		// only to decide the notice, and its failure stays silent: the launch
		// never fails on it.
		if links, lerr := a.q.ListGitHubSessionRepositories(ctx, project.ID); lerr == nil && len(links) > 0 {
			return gitHubLaunch{}, []SessionNotice{{Code: NoticeGitHubOff, Text: "This project has linked repositories, but the GitHub integration is off for the organization, so they were not cloned."}}
		}
		return gitHubLaunch{}, nil
	}
	if err != nil {
		return gitHubLaunch{}, a.failed(ctx, project, "read the GitHub integration", err)
	}
	links, err := a.q.ListGitHubSessionRepositories(ctx, project.ID)
	if err != nil {
		return gitHubLaunch{}, a.failed(ctx, project, "read the project's repository links", err)
	}
	if len(links) == 0 {
		return gitHubLaunch{}, nil
	}
	// The repository workspace (IMM-3041): the install setting, and where each
	// linked repository goes.
	size, class := a.gh.RepoWorkspace()
	workspace := func(names []string) gitHubLaunch {
		return gitHubLaunch{clones: repoClones(names), workspace: &runtime.RepoWorkspace{Size: size, Class: class}}
	}
	all := make([]string, 0, len(links))
	for _, l := range links {
		all = append(all, l.ResourceID)
	}
	cfg := map[string]any{}
	if len(row.Config) > 0 {
		if err := json.Unmarshal(row.Config, &cfg); err != nil {
			return workspace(all), a.failed(ctx, project, "read the stored GitHub config", err)
		}
	}
	ins, err := a.q.ListOrganizationGitHubInstallations(ctx, project.OrganizationID)
	if err != nil {
		return workspace(all), a.failed(ctx, project, "read the GitHub installations", err)
	}
	// One group per installation, in the order its first link comes, each
	// with its links in link order (IMM-3420). GitHub refuses a whole token
	// request when any repository is outside the installation, so a token
	// never mixes installations.
	type group struct {
		in    sqlc.OrganizationGithubInstallation
		repos []github.SessionRepo
		names []string
	}
	var groups []*group
	byID := map[pgtype.UUID]*group{}
	var homeless []string
	for _, l := range links {
		in, ok := linkInstallation(ins, l.GithubInstallation, l.ResourceID)
		if !ok {
			homeless = append(homeless, l.ResourceID)
			continue
		}
		g := byID[in.ID]
		if g == nil {
			g = &group{in: in}
			byID[in.ID] = g
			groups = append(groups, g)
		}
		g.repos = append(g.repos, github.SessionRepo{FullName: l.ResourceID, ExternalID: l.ResourceExternalID})
		g.names = append(g.names, l.ResourceID)
	}
	launch := workspace(all)
	var notices []SessionNotice
	if len(homeless) > 0 {
		a.log.Info("session: linked repositories with no GitHub installation of their account left out of the session tokens",
			zap.String("project_id", uuidString(project.ID)), zap.Strings("repositories", homeless))
		notices = append(notices, SessionNotice{Code: NoticeGitHubUnavailable, Text: "No GitHub installation of the organization is on the account that owns these linked repositories, so this session has no git access to them: " +
			strings.Join(homeless, ", ") + ". Install the GitHub App on that account, or link the repositories again."})
	}
	credential := map[string]string{}
	for _, g := range groups {
		mctx, cancel := context.WithTimeout(ctx, linkerTimeout)
		tok, err := a.gh.SessionToken(mctx, a.host, integrations.Config{Public: installationConfig(cfg, g.in)}, g.repos)
		cancel()
		switch {
		case errors.Is(err, github.ErrSuspended):
			launch.failed = append(launch.failed, g.names...)
			notices = append(notices, SessionNotice{Code: NoticeGitHubSuspended, Text: "The GitHub installation on " + g.in.AccountLogin +
				" is suspended, so this session has no git access to " + strings.Join(g.names, ", ") + ". Resume the installation on GitHub and start a new turn."})
			continue
		case err != nil:
			launch.failed = append(launch.failed, g.names...)
			notices = append(notices, a.failed(ctx, project, "mint the GitHub session token for "+strings.Join(g.names, ", "), err)...)
			continue
		}
		env := credentialEnv(len(launch.tokens))
		for _, n := range g.names {
			credential[n] = env
		}
		launch.tokens = append(launch.tokens, launchToken{token: tok.Reveal(), expires: tok.ExpiresAt, repos: g.names, account: strings.ToLower(g.in.AccountLogin)})
	}
	for i := range launch.clones {
		launch.clones[i].Credential = credential[launch.clones[i].Repository]
	}
	return launch, notices
}

// failed logs err (its text carries no token: APIError messages are cut and
// hold GitHub's own words only) and returns the notice. The launch goes ahead
// without GitHub access rather than being refused: the failure is GitHub's or
// the App's configuration, not the project's data, and most sessions do not
// need git; a refusal would stop every conversation of a project whenever
// GitHub is down. It is never silent: the notice is the first event of the
// session and the log line names the project.
func (a *GitHubSessionAccess) failed(ctx context.Context, project sqlc.Project, what string, err error) []SessionNotice {
	a.log.Warn("session: GitHub access could not be prepared", zap.String("request_id", RequestIDFromContext(ctx)),
		zap.String("project_id", uuidString(project.ID)), zap.String("step", what), zap.Error(err))
	return []SessionNotice{{Code: NoticeGitHubUnavailable, Text: "GitHub access for the project's linked repositories could not be prepared (" + what + " failed), so this session has no git access to them. A new turn tries again."}}
}

// repoClonesUnsupportedNotice is the notice for a harness whose Hello does not
// say repo_clones while the launch has clones to make (IMM-3052); nil when
// there is nothing to clone or the harness says it clones.
func repoClonesUnsupportedNotice(clones []RepoClone, h *harnessv1.Hello) *SessionNotice {
	if len(clones) == 0 || h.GetCapabilities().GetRepoClones() {
		return nil
	}
	const shown = 5
	names := make([]string, 0, shown+1)
	for i, c := range clones {
		if i == shown {
			names = append(names, "and "+strconv.Itoa(len(clones)-shown)+" more")
			break
		}
		names = append(names, c.Repository)
	}
	return &SessionNotice{Code: NoticeRepoClonesUnsupported, Text: "This session's image does not clone repositories: " + strings.Join(names, ", ") + " was not cloned. Rebuild the image on the current harness (huddle-containers)."}
}

// WithGitHubAccess has every session launch and resume ask m for the
// project's scoped GitHub token (IMM-3004); nil launches with none.
func (a *SessionAPI) WithGitHubAccess(m *GitHubSessionAccess) *SessionAPI {
	a.githubAccess = m
	if a.runner != nil && m != nil {
		a.runner.githubMint = m
	}
	return a
}

// withGitHubAccess is p with the project's scoped token and any notice, for a
// path that is about to launch. The three launch paths call it beside
// withMounts.
func (a *SessionAPI) withGitHubAccess(ctx context.Context, project sqlc.Project, p labPlan) labPlan {
	if a.githubAccess == nil {
		return p
	}
	p.github, p.githubNotices = a.githubAccess.access(ctx, project)
	return p
}
