package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"github.com/andrewmyhre/go-web-base/core/logging"
	"github.com/andrewmyhre/huddle/db"
	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/integrations"
	"github.com/andrewmyhre/huddle/integrations/github"
)

// The GitHub App install flow (IMM-2981, ADR 0004 section 8.1). An
// installation id is not proof of ownership: ids are small, enumerable integers
// and the App's own key can read every installation, so an id that arrives in a
// query string (or is typed) must never be bound on the strength of GitHub
// saying "that installation exists". What binds the id to the person is GitHub's
// own answer to that person: their user token lists it among the installations
// they can access.
//
//  1. Start (POST .../integrations/github/install): an organization admin
//     (OrganizationIntegrations: Patch) is given the App's install URL with a
//     one-time state. The state is 32 random bytes; only its SHA-256 is stored
//     (integration_install_states), bound to the organization, the user and a
//     10 minute expiry. It is a database nonce, not a signed value: single use
//     needs a row anyway, so there is no key to rotate or leak. It ties the
//     callback to the admin who started it and to this organization; it does
//     not by itself prove that admin may use the installation id.
//  2. Setup (GET /api/v1/integrations/github/setup, the App's Setup URL, with
//     "Request user authorization (OAuth) during installation" on, so GitHub
//     adds ?code=): the state is consumed in one UPDATE that requires the same
//     signed-in user, unused and unexpired (a forged, expired, replayed or
//     someone else's state all look the same: 400). The user must still hold
//     OrganizationIntegrations: Patch in that organization. The code is
//     exchanged for the user's token, GET /user/installations is read with it
//     (paginated, capped), and the installation_id from the query must be in
//     that list and belong to this App (app_id). Only then is the installation
//     looked up with the App's own JWT (it must exist, carry that id and not be
//     suspended) and bound under the organization lock with an audit row: a
//     row of organization_github_installations (installation id, account
//     login and type) is added, or refreshed when the organization already
//     holds that installation (IMM-3416). An organization may hold several
//     installations, and an installation another organization holds is bound
//     to this one too: proof of access is the person's own token, not who
//     bound it first. The user token is used for those two calls only: never
//     stored, logged or returned, and every call goes through the
//     public-address client.
//
// The same Setup URL finishes a link to an existing installation (IMM-3417,
// githublink.go): each state stores the flow it was issued for (purpose
// install or link) and Setup branches on that, never on whether GitHub's
// redirect carries an installation_id. Both flows bind through
// bindInstallation.
//
// After the state is consumed, every outcome is a redirect to the
// organization's Integrations page with ?github=<code>, since the person is in
// a browser, not a script. Before that (no valid state) there is no page to
// send them to, so it is a 400 problem.
const (
	// GitHubInstallPath starts an install; GitHubLinkPath starts a link to an
	// existing installation, lists its candidates and binds the chosen one;
	// GitHubSetupPath is the App's Setup URL (and OAuth redirect URI).
	GitHubInstallPath = OrganizationIntegrationsPath + "/github/install"
	GitHubLinkPath    = OrganizationIntegrationsPath + "/github/link"
	GitHubSetupPath   = APIPrefix + "/integrations/github/setup"

	// GitHubInstallStateTTL is how long a state may be used.
	GitHubInstallStateTTL = 10 * time.Minute

	githubStateBytes     = 32
	githubStateMaxLength = 128
	githubInstallTimeout = 20 * time.Second
	githubStateKeepAfter = 24 * time.Hour
)

// The ?github= codes the Integrations page understands.
const (
	GitHubInstalled       = "installed"
	GitHubPendingApproval = "pending_approval"
	GitHubNotFound        = "installation_not_found"
	GitHubSuspended       = "installation_suspended"
	GitHubUnavailable     = "github_unavailable"
	GitHubBadInstallation = "installation_invalid"
	GitHubNotYours        = "installation_not_yours"
	// The link flow's own codes (IMM-3417): bound the one installation the
	// person can access, choose among several, or none of this App's.
	GitHubLinked          = "linked"
	GitHubChoose          = "choose"
	GitHubNoInstallations = "no_installations"
)

// The flow a state is issued for (integration_install_states.purpose). Linear
// states are always install.
const (
	installPurposeInstall = "install"
	installPurposeLink    = "link"
)

const errInstallState = "this install link is invalid, expired or was already used; start again from the organization's Integrations page"

// GitHubApp is the deployment's App; *github.GitHub is one.
type GitHubApp interface {
	App() (github.AppConfig, bool)
}

// GitHubInstallAPI serves the install flow.
type GitHubInstallAPI struct {
	pool  *pgxpool.Pool
	q     *sqlc.Queries
	app   GitHubApp
	authz Authorizer
	hc    *http.Client
	now   func() time.Time
	log   *zap.Logger
	// publicURL is the deployment's address (HUDDLE_PUBLIC_URL), for the link
	// flow's redirect_uri; empty leaves redirect_uri out.
	publicURL string
}

// NewGitHubInstallAPI returns the handlers. The HTTP client every GitHub call
// goes through is the public-address client (newProviderClient with no private
// networks), never http.DefaultClient; WithHTTP replaces it for a test server.
// pool is used only when a handler runs, so the OpenAPI command passes nil.
func NewGitHubInstallAPI(pool *pgxpool.Pool, app GitHubApp, authz Authorizer, log *zap.Logger) *GitHubInstallAPI {
	if log == nil {
		log = zap.NewNop()
	}
	a := &GitHubInstallAPI{pool: pool, app: app, authz: authz, hc: newProviderClient(nil), now: time.Now,
		log: log.With(zap.String("scope", logging.ScopeAPI))}
	if pool != nil {
		a.q = sqlc.New(pool)
	}
	return a
}

// WithHTTP sets the client used for GitHub, for a test server. It must carry a
// timeout.
func (a *GitHubInstallAPI) WithHTTP(hc *http.Client) *GitHubInstallAPI { a.hc = hc; return a }

// WithPublicURL sets the deployment's public address, from which the link
// flow's redirect_uri (the Setup URL) is built.
func (a *GitHubInstallAPI) WithPublicURL(u string) *GitHubInstallAPI {
	a.publicURL = strings.TrimRight(strings.TrimSpace(u), "/")
	return a
}

// WithClock sets the clock, for tests.
func (a *GitHubInstallAPI) WithClock(now func() time.Time) *GitHubInstallAPI { a.now = now; return a }

// GitHubInstallInput names the organization.
type GitHubInstallInput struct {
	OrgID string `path:"orgID" doc:"The organization's id or its slug."`
}

// GitHubInstallOutput is the answer of Start.
type GitHubInstallOutput struct {
	Body struct {
		URL       string    `json:"url" doc:"Where to send the browser: the Huddle GitHub App's install page on github.com, carrying a one-time state."`
		ExpiresAt time.Time `json:"expires_at" doc:"The state works once, until this time (10 minutes)."`
	}
}

func (a *GitHubInstallAPI) internal(ctx context.Context, what string, err error) error {
	a.log.Warn(what+" failed", zap.String("request_id", RequestIDFromContext(ctx)), zap.Error(err))
	return huma.Error500InternalServerError("the GitHub install failed; try again")
}

// Start is POST /api/v1/orgs/{orgID}/integrations/github/install.
func (a *GitHubInstallAPI) Start(ctx context.Context, in *GitHubInstallInput) (*GitHubInstallOutput, error) {
	s, ok := SessionFromContext(ctx)
	if !ok {
		return nil, huma.Error403Forbidden("only a signed-in user can install the GitHub App")
	}
	org, err := routeOrganization(ctx, in.OrgID)
	if err != nil {
		return nil, err
	}
	app, ok := a.app.App()
	if !ok {
		return nil, huma.Error409Conflict("the GitHub App is not configured on this server; the operator must set it up first (docs/integrations.md)")
	}
	if !app.OAuthConfigured() {
		return nil, huma.Error409Conflict("the GitHub App's OAuth client_id and client_secret are not configured on this server; the install check needs them (docs/integrations.md)")
	}
	state, exp, err := a.newState(ctx, org, s.UserID, installPurposeInstall)
	if err != nil {
		return nil, err
	}
	out := &GitHubInstallOutput{}
	out.Body.URL = app.InstallURLWithState(state)
	out.Body.ExpiresAt = exp
	return out, nil
}

// newState mints a one-time state for user in org and stores its hash with
// the flow it is for (install or link) and a 10 minute expiry.
func (a *GitHubInstallAPI) newState(ctx context.Context, org pgtype.UUID, user, purpose string) (string, time.Time, error) {
	raw := make([]byte, githubStateBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", time.Time{}, a.internal(ctx, "mint install state", err)
	}
	state := base64.RawURLEncoding.EncodeToString(raw)
	now := a.now()
	exp := now.Add(GitHubInstallStateTTL)
	// Old states are dropped as new ones are issued, so no sweeper is needed.
	if _, err := a.q.DeleteExpiredIntegrationInstallStates(ctx, pgtype.Timestamptz{Time: now.Add(-githubStateKeepAfter), Valid: true}); err != nil {
		a.log.Warn("expire install states failed", zap.Error(err))
	}
	if err := a.q.CreateIntegrationInstallState(ctx, sqlc.CreateIntegrationInstallStateParams{StateHash: hashState(state), OrganizationID: org,
		UserID: user, Kind: integrations.KindGitHub, ExpiresAt: pgtype.Timestamptz{Time: exp, Valid: true}, Purpose: purpose}); err != nil {
		return "", time.Time{}, a.internal(ctx, "store install state", err)
	}
	return state, exp, nil
}

func hashState(state string) []byte {
	h := sha256.Sum256([]byte(state))
	return h[:]
}

// GitHubSetupInput is what GitHub appends to the Setup URL.
type GitHubSetupInput struct {
	InstallationID string `query:"installation_id" maxLength:"20" doc:"GitHub's installation id. Never trusted until GitHub confirms it for the App."`
	SetupAction    string `query:"setup_action" maxLength:"20" doc:"install, update or request (the account's owner must approve)."`
	State          string `query:"state" maxLength:"128" doc:"The one-time state issued by Start."`
	Code           string `query:"code" maxLength:"256" doc:"GitHub's OAuth code (the App must request user authorization during installation). Exchanged for the user's token to check they can access the installation."`
}

// GitHubSetupOutput redirects the browser to the Integrations page.
type GitHubSetupOutput struct {
	Status       int    `status:"303"`
	Location     string `header:"Location"`
	CacheControl string `header:"Cache-Control"`
}

// Setup is GET /api/v1/integrations/github/setup, the App's Setup URL.
func (a *GitHubInstallAPI) Setup(ctx context.Context, in *GitHubSetupInput) (*GitHubSetupOutput, error) {
	s, ok := SessionFromContext(ctx)
	if !ok {
		return nil, huma.Error403Forbidden("only a signed-in user can finish installing the GitHub App")
	}
	app, ok := a.app.App()
	if !ok {
		return nil, huma.Error409Conflict("the GitHub App is not configured on this server")
	}
	if in.State == "" || len(in.State) > githubStateMaxLength {
		return nil, huma.Error400BadRequest(errInstallState)
	}
	// Consumed first and in one statement: a replay, a forgery, an expired state
	// and another user's state are all no rows, and another user's is not burnt.
	taken, err := a.q.ConsumeIntegrationInstallState(ctx, sqlc.ConsumeIntegrationInstallStateParams{StateHash: hashState(in.State),
		UserID: s.UserID, Kind: integrations.KindGitHub, Now: pgtype.Timestamptz{Time: a.now(), Valid: true}})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, huma.Error400BadRequest(errInstallState)
	} else if err != nil {
		return nil, a.internal(ctx, "consume install state", err)
	}
	org := taken.OrganizationID
	if !a.mayInstall(s.UserID, org) {
		return nil, huma.Error403Forbidden("you no longer manage this organization's integrations")
	}
	// The flow is the one the state was issued for, never inferred from what
	// GitHub's redirect carries: a link never reads installation_id.
	var code string
	switch taken.Purpose {
	case installPurposeInstall:
		code, err = a.finish(ctx, app, s.UserID, org, in)
	case installPurposeLink:
		code, err = a.finishLink(ctx, app, s.UserID, org, hashState(in.State), in.Code)
	default:
		return nil, huma.Error400BadRequest(errInstallState)
	}
	if err != nil {
		return nil, err
	}
	return a.redirect(ctx, org, code), nil
}

// mayInstall reports whether user still holds OrganizationIntegrations: Patch
// in the organization, by the authorizer the guard uses. It fails closed.
func (a *GitHubInstallAPI) mayInstall(user string, org pgtype.UUID) bool {
	return mayManageIntegrations(a.authz, user, org)
}

// mayManageIntegrations reports whether user holds OrganizationIntegrations:
// Patch in the organization by authz. It fails closed (nil authz, an error).
func mayManageIntegrations(authz Authorizer, user string, org pgtype.UUID) bool {
	if authz == nil {
		return false
	}
	scope := db.Scope{Organization: db.OrganizationDomain(org)}
	ok, err := authz.Authorize(user, scope, string(OrganizationIntegrations), string(Patch))
	return err == nil && ok
}

func (a *GitHubInstallAPI) redirect(ctx context.Context, org pgtype.UUID, code string) *GitHubSetupOutput {
	who := uuidString(org)
	if o, err := a.q.GetOrganization(ctx, org); err == nil && o.Slug != "" {
		who = o.Slug
	}
	return &GitHubSetupOutput{Status: http.StatusSeeOther, Location: "/orgs/" + url.PathEscape(who) + "/integrations?github=" + url.QueryEscape(code),
		CacheControl: "no-store"}
}

// ownsInstallation checks, with the user's own GitHub token, that installation
// id is one of the installations they can access and belongs to this App. The
// token lives only in userAppInstallations. When it returns false the string
// is the code to show.
func (a *GitHubInstallAPI) ownsInstallation(ctx context.Context, client *github.Client, app github.AppConfig, id int64, code string, org pgtype.UUID) (string, bool) {
	list, fail := a.userAppInstallations(ctx, client, app, code)
	if fail != "" {
		return fail, false
	}
	for _, inst := range list {
		if inst.ID == id {
			return "", true
		}
	}
	a.log.Info("github install: installation is not the user's", zap.String("organization", uuidString(org)), zap.Int64("installation", id))
	return GitHubNotYours, false
}

// userAppInstallations exchanges the OAuth code for the user's own token and
// returns the installations of this App (app_id) that the token lists; another
// App's are dropped. The token is used for those two calls only: never stored,
// logged or returned. A non-empty string is the ?github= code of a failure.
func (a *GitHubInstallAPI) userAppInstallations(ctx context.Context, client *github.Client, app github.AppConfig, code string) ([]github.UserInstallation, string) {
	if code == "" {
		return nil, GitHubNotYours
	}
	tok, err := client.ExchangeCode(ctx, code)
	switch {
	case errors.Is(err, github.ErrOAuthRefused):
		return nil, GitHubNotYours
	case err != nil:
		a.log.Warn("github install: code exchange failed", zap.String("request_id", RequestIDFromContext(ctx)), zap.Error(err))
		return nil, GitHubUnavailable
	}
	list, err := client.UserInstallations(ctx, tok)
	switch {
	case errors.Is(err, github.ErrOAuthRefused):
		return nil, GitHubNotYours
	case err != nil:
		a.log.Warn("github install: listing the user's installations failed", zap.String("request_id", RequestIDFromContext(ctx)), zap.Error(err))
		return nil, GitHubUnavailable
	}
	appID, ok := app.AppIDNumber()
	if !ok {
		return nil, GitHubUnavailable
	}
	ours := list[:0:0]
	for _, inst := range list {
		if inst.AppID == appID && inst.ID > 0 {
			ours = append(ours, inst)
		}
	}
	return ours, ""
}

// finish does everything after an install state and the admin are known good
// and returns the code to show. An error is a failure of Huddle's own store.
func (a *GitHubInstallAPI) finish(ctx context.Context, app github.AppConfig, user string, org pgtype.UUID, in *GitHubSetupInput) (string, error) {
	if in.SetupAction == "request" {
		// The account's owner has to approve; nothing is installed yet.
		return GitHubPendingApproval, nil
	}
	id, err := strconv.ParseInt(in.InstallationID, 10, 64)
	if err != nil || id < 1 {
		return GitHubBadInstallation, nil
	}
	cctx, cancel := context.WithTimeout(ctx, githubInstallTimeout)
	defer cancel()
	client := github.NewClient(app, a.hc)
	// The person must be able to see this installation themselves.
	if code, ok := a.ownsInstallation(cctx, client, app, id, in.Code, org); !ok {
		return code, nil
	}
	return a.bindInstallation(ctx, client, user, org, id)
}

// bindInstallation binds installation id to the organization, the last step of
// both the install and the link flow. The caller has already proved, with the
// person's own GitHub token, that they can access id and that it is this
// App's. The installation is looked up with the App's own JWT (it must exist,
// carry that id and not be suspended), then a row of
// organization_github_installations is added, or refreshed when the
// organization already holds it, under the organization lock with an audit
// row. It never replaces another installation. It returns the ?github= code;
// an error is a failure of Huddle's own store.
func (a *GitHubInstallAPI) bindInstallation(ctx context.Context, client *github.Client, user string, org pgtype.UUID, id int64) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, githubInstallTimeout)
	defer cancel()
	inst, err := client.Installation(cctx, id)
	var apiErr *github.APIError
	switch {
	case errors.As(err, &apiErr) && apiErr.Status >= 400 && apiErr.Status < 500:
		a.log.Info("github install: lookup denied", zap.Int("status", apiErr.Status), zap.String("organization", uuidString(org)))
		return GitHubNotFound, nil
	case err != nil:
		a.log.Warn("github install: lookup failed", zap.String("request_id", RequestIDFromContext(ctx)), zap.Error(err))
		return GitHubUnavailable, nil
	case inst.ID != id || inst.AccountLogin == "":
		return GitHubNotFound, nil
	case inst.Suspended:
		return GitHubSuspended, nil
	}
	err = pgx.BeginFunc(ctx, a.pool, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		if _, err := q.LockOrganizationForIntegrations(ctx, org); err != nil {
			return err
		}
		// The organization's GitHub row (enabled flag and settings) is made
		// on its first installation and otherwise left as it is: its id,
		// enabled flag, settings and sealed box stay. The installation is a
		// row of its own, added or refreshed, never replacing another.
		_, err := q.GetOrganizationIntegration(ctx, sqlc.GetOrganizationIntegrationParams{OrganizationID: org, Kind: integrations.KindGitHub})
		if errors.Is(err, pgx.ErrNoRows) {
			id, err := newUUID()
			if err != nil {
				return err
			}
			if _, err := q.UpsertOrganizationIntegration(ctx, sqlc.UpsertOrganizationIntegrationParams{ID: id, OrganizationID: org,
				Kind: integrations.KindGitHub, Enabled: true, Config: []byte("{}"), SecretsVersion: integrationSecretsVersion, UpdatedBy: user}); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		rowID, err := newUUID()
		if err != nil {
			return err
		}
		if _, err := q.UpsertOrganizationGitHubInstallation(ctx, sqlc.UpsertOrganizationGitHubInstallationParams{ID: rowID, OrganizationID: org,
			InstallationID: id, AccountLogin: inst.AccountLogin, AccountType: githubAccountType(inst.AccountType), CreatedBy: user}); err != nil {
			return err
		}
		auditID, err := newUUID()
		if err != nil {
			return err
		}
		return q.InsertOrganizationAuditEvent(ctx, sqlc.InsertOrganizationAuditEventParams{ID: auditID, OrganizationID: org, Actor: user,
			Kind: "integration", Action: "set", Subject: integrations.KindGitHub})
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return "", errNoSuchOrganization()
	case err != nil:
		return "", a.internal(ctx, "bind the installation", err)
	}
	a.log.Info("github installation bound", zap.String("request_id", RequestIDFromContext(ctx)), zap.String("organization", uuidString(org)),
		zap.Int64("installation", id), zap.String("by", user))
	return GitHubInstalled, nil
}

// githubAccountType is GitHub's account type as stored: User or Organization,
// and the empty string for anything else (the table CHECK allows only those).
func githubAccountType(t string) string {
	if t == "User" || t == "Organization" {
		return t
	}
	return ""
}
