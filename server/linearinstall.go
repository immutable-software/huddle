package server

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"github.com/andrewmyhre/go-web-base/core/logging"
	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/integrations"
	"github.com/andrewmyhre/huddle/integrations/linear"
	"github.com/andrewmyhre/huddle/secretbox"
)

// The Linear OAuth install (IMM-3368, docs/design/linear-integration.md
// sections 1 and 6), built on the GitHub App install flow (IMM-2981):
//
//  1. Start (POST .../integrations/linear/install): an organization admin
//     (OrganizationIntegrations: Patch) gets Linear's authorize URL for the
//     deployment's OAuth app (actor=app, scope read) carrying a one-time
//     state. Only the state's SHA-256 is stored (integration_install_states,
//     kind linear), bound to the organization, the user and a 10 minute
//     expiry.
//  2. Callback (GET /api/v1/integrations/linear/callback, the app's redirect
//     URI): the state is consumed in one UPDATE that requires the same
//     signed-in user, unused and unexpired (otherwise 400), and the user must
//     still hold OrganizationIntegrations: Patch (otherwise 403). The code is
//     exchanged at Linear's fixed token endpoint; the workspace the grant is
//     for is read with one GraphQL call; then, under the organization lock,
//     workspace_id, workspace_url_key and workspace_name are written (never
//     from a request), the tokens are sealed into the row's secrets box, and
//     an audit row is written. A workspace another organization holds is
//     refused by the unique index of migration 000139 and nothing is stored.
//
// Unlike a GitHub installation id, the workspace here is not something the
// browser hands over: it is what Linear says the code's grant belongs to, and
// the code is bound to this app's client secret, so there is no id to forge.
//
// After the state is consumed every outcome is a 303 to the organization's
// Integrations page with ?linear=<code>.
const (
	LinearInstallPath  = OrganizationIntegrationsPath + "/linear/install"
	LinearCallbackPath = APIPrefix + "/integrations/linear/callback"

	// LinearInstallStateTTL is how long a state may be used.
	LinearInstallStateTTL = 10 * time.Minute

	linearInstallTimeout = 20 * time.Second
)

// The ?linear= codes the Integrations page understands.
const (
	LinearInstalled        = "installed"
	LinearDenied           = "denied"
	LinearRefused          = "linear_refused"
	LinearUnavailable      = "linear_unavailable"
	LinearWorkspaceInvalid = "workspace_invalid"
	LinearWorkspaceClaimed = "workspace_claimed"
)

// The sealed secrets of a linear organization row. They are server-set: no
// request can write them and a save of the row keeps them (reservedServerSecrets).
const (
	linearAccessToken      = "access_token"
	linearRefreshToken     = "refresh_token"
	linearAccessExpiresAt  = "access_expires_at"
	linearRefreshExpiresAt = "refresh_expires_at"
)

// LinearApp is the deployment's Linear OAuth app; *linear.Linear is one.
type LinearApp interface {
	App() (linear.AppConfig, bool)
}

// LinearInstallAPI serves the install flow.
type LinearInstallAPI struct {
	pool      *pgxpool.Pool
	q         *sqlc.Queries
	box       *secretbox.Box
	app       LinearApp
	authz     Authorizer
	hc        *http.Client
	publicURL string
	now       func() time.Time
	log       *zap.Logger
}

// NewLinearInstallAPI returns the handlers. Every Linear call goes through the
// public-address client; WithHTTP replaces it for a test. publicURL is the
// deployment's address (HUDDLE_PUBLIC_URL), the base of the redirect URI.
// pool is used only when a handler runs, so the OpenAPI command passes nil.
func NewLinearInstallAPI(pool *pgxpool.Pool, box *secretbox.Box, app LinearApp, authz Authorizer, publicURL string, log *zap.Logger) *LinearInstallAPI {
	if log == nil {
		log = zap.NewNop()
	}
	a := &LinearInstallAPI{pool: pool, box: box, app: app, authz: authz, hc: newProviderClient(nil),
		publicURL: strings.TrimRight(strings.TrimSpace(publicURL), "/"), now: time.Now,
		log: log.With(zap.String("scope", logging.ScopeAPI))}
	if pool != nil {
		a.q = sqlc.New(pool)
	}
	return a
}

// WithHTTP sets the client used for Linear, for a test. It must carry a
// timeout. The hosts stay Linear's fixed ones: a test reaches its fake by a
// transport that rewrites them.
func (a *LinearInstallAPI) WithHTTP(hc *http.Client) *LinearInstallAPI { a.hc = hc; return a }

// WithClock sets the clock, for tests.
func (a *LinearInstallAPI) WithClock(now func() time.Time) *LinearInstallAPI { a.now = now; return a }

// RedirectURI is the address Linear sends the browser back to; the operator
// registers exactly this in the Linear OAuth app.
func (a *LinearInstallAPI) RedirectURI() string { return a.publicURL + LinearCallbackPath }

// LinearInstallInput names the organization.
type LinearInstallInput struct {
	OrgID string `path:"orgID" doc:"The organization's id or its slug."`
}

// LinearInstallOutput is the answer of Start.
type LinearInstallOutput struct {
	Body struct {
		URL       string    `json:"url" doc:"Where to send the browser: Linear's authorize page for the deployment's OAuth app (actor=app, scope read), carrying a one-time state."`
		ExpiresAt time.Time `json:"expires_at" doc:"The state works once, until this time (10 minutes)."`
	}
}

func (a *LinearInstallAPI) internal(ctx context.Context, what string, err error) error {
	a.log.Warn(what+" failed", zap.String("request_id", RequestIDFromContext(ctx)), zap.Error(err))
	return huma.Error500InternalServerError("the Linear install failed; try again")
}

// Start is POST /api/v1/orgs/{orgID}/integrations/linear/install.
func (a *LinearInstallAPI) Start(ctx context.Context, in *LinearInstallInput) (*LinearInstallOutput, error) {
	s, ok := SessionFromContext(ctx)
	if !ok {
		return nil, huma.Error403Forbidden("only a signed-in user can connect Linear")
	}
	org, err := routeOrganization(ctx, in.OrgID)
	if err != nil {
		return nil, err
	}
	app, ok := a.app.App()
	if !ok {
		return nil, huma.Error409Conflict("the Linear OAuth app is not configured on this server; the operator must enter its client id and secret at Settings, Integrations first (docs/integrations.md)")
	}
	if !manifestPublicURLOK(a.publicURL) {
		return nil, huma.Error409Conflict("this deployment's public address (HUDDLE_PUBLIC_URL) is not set or is not an https URL (http is allowed only for localhost), so Linear has no address to send the browser back to")
	}
	raw := make([]byte, githubStateBytes)
	if _, err := rand.Read(raw); err != nil {
		return nil, a.internal(ctx, "mint install state", err)
	}
	state := base64.RawURLEncoding.EncodeToString(raw)
	now := a.now()
	exp := now.Add(LinearInstallStateTTL)
	if _, err := a.q.DeleteExpiredIntegrationInstallStates(ctx, pgtype.Timestamptz{Time: now.Add(-githubStateKeepAfter), Valid: true}); err != nil {
		a.log.Warn("expire install states failed", zap.Error(err))
	}
	if err := a.q.CreateIntegrationInstallState(ctx, sqlc.CreateIntegrationInstallStateParams{StateHash: hashState(state), OrganizationID: org,
		UserID: s.UserID, Kind: integrations.KindLinear, ExpiresAt: pgtype.Timestamptz{Time: exp, Valid: true}, Purpose: installPurposeInstall}); err != nil {
		return nil, a.internal(ctx, "store install state", err)
	}
	out := &LinearInstallOutput{}
	out.Body.URL = app.AuthorizeURL(a.RedirectURI(), state)
	out.Body.ExpiresAt = exp
	return out, nil
}

// LinearCallbackInput is what Linear appends to the redirect URI.
type LinearCallbackInput struct {
	Code  string `query:"code" maxLength:"512" doc:"Linear's authorization code, exchanged once for the grant."`
	State string `query:"state" maxLength:"128" doc:"The one-time state issued by Start."`
	Error string `query:"error" maxLength:"100" doc:"Set by Linear when the person declined or the request was refused."`
}

// LinearCallbackOutput redirects the browser to the Integrations page.
type LinearCallbackOutput struct {
	Status       int    `status:"303"`
	Location     string `header:"Location"`
	CacheControl string `header:"Cache-Control"`
}

// Callback is GET /api/v1/integrations/linear/callback, the app's redirect URI.
func (a *LinearInstallAPI) Callback(ctx context.Context, in *LinearCallbackInput) (*LinearCallbackOutput, error) {
	s, ok := SessionFromContext(ctx)
	if !ok {
		return nil, huma.Error403Forbidden("only a signed-in user can finish connecting Linear")
	}
	app, ok := a.app.App()
	if !ok {
		return nil, huma.Error409Conflict("the Linear OAuth app is not configured on this server")
	}
	if in.State == "" || len(in.State) > githubStateMaxLength {
		return nil, huma.Error400BadRequest(errInstallState)
	}
	// Consumed first and in one statement: a replay, a forgery, an expired
	// state and another user's state are all no rows, and another user's is
	// not burnt.
	taken, err := a.q.ConsumeIntegrationInstallState(ctx, sqlc.ConsumeIntegrationInstallStateParams{StateHash: hashState(in.State),
		UserID: s.UserID, Kind: integrations.KindLinear, Now: pgtype.Timestamptz{Time: a.now(), Valid: true}})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, huma.Error400BadRequest(errInstallState)
	} else if err != nil {
		return nil, a.internal(ctx, "consume install state", err)
	}
	org := taken.OrganizationID
	if !mayManageIntegrations(a.authz, s.UserID, org) {
		return nil, huma.Error403Forbidden("you no longer manage this organization's integrations")
	}
	code, err := a.finish(ctx, app, s.UserID, org, in)
	if err != nil {
		return nil, err
	}
	return &LinearCallbackOutput{Status: http.StatusSeeOther, Location: integrationsPage(ctx, a.q, org, "linear", code), CacheControl: "no-store"}, nil
}

// finish does everything after the state and the admin are known good and
// returns the code to show. An error is a failure of Huddle's own store.
func (a *LinearInstallAPI) finish(ctx context.Context, app linear.AppConfig, user string, org pgtype.UUID, in *LinearCallbackInput) (string, error) {
	if in.Error != "" {
		return LinearDenied, nil
	}
	if in.Code == "" {
		return LinearRefused, nil
	}
	cctx, cancel := context.WithTimeout(ctx, linearInstallTimeout)
	defer cancel()
	client := linear.NewClient(app, a.hc).WithClock(a.now)
	tok, err := client.ExchangeCode(cctx, in.Code, a.RedirectURI())
	switch {
	case errors.Is(err, linear.ErrRefused):
		return LinearRefused, nil
	case err != nil:
		a.log.Warn("linear install: code exchange failed", zap.String("request_id", RequestIDFromContext(ctx)), zap.Error(err))
		return LinearUnavailable, nil
	}
	ws, err := client.Workspace(cctx, tok.Access())
	switch {
	case errors.Is(err, linear.ErrRefused):
		return LinearRefused, nil
	case errors.Is(err, linear.ErrBadWorkspace):
		return LinearWorkspaceInvalid, nil
	case err != nil:
		a.log.Warn("linear install: workspace read failed", zap.String("request_id", RequestIDFromContext(ctx)), zap.Error(err))
		return LinearUnavailable, nil
	}
	err = pgx.BeginFunc(ctx, a.pool, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		if _, err := q.LockOrganizationForIntegrations(ctx, org); err != nil {
			return err
		}
		prev, err := q.GetOrganizationIntegration(ctx, sqlc.GetOrganizationIntegrationParams{OrganizationID: org, Kind: integrations.KindLinear})
		had := err == nil
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		cfg := map[string]any{}
		arg := sqlc.UpsertOrganizationIntegrationParams{OrganizationID: org, Kind: integrations.KindLinear, Enabled: true,
			SecretsVersion: integrationSecretsVersion, UpdatedBy: user}
		if had {
			// The row keeps its id, enabled flag and public settings (the
			// stage overrides). The box holds only the grant, which is replaced.
			if cfg, err = publicOf(prev.Config); err != nil {
				return err
			}
			arg.ID, arg.Enabled = prev.ID, prev.Enabled
		} else if arg.ID, err = newUUID(); err != nil {
			return err
		}
		cfg["workspace_id"] = ws.ID
		cfg["workspace_url_key"] = ws.URLKey
		cfg["workspace_name"] = ws.Name
		delete(cfg, "needs_reconnect")
		if arg.Config, err = json.Marshal(cfg); err != nil {
			return err
		}
		if arg.SecretsCiphertext, err = sealLinearTokens(a.box, arg.ID, tok); err != nil {
			return err
		}
		if _, err := q.UpsertOrganizationIntegration(ctx, arg); err != nil {
			return err
		}
		auditID, err := newUUID()
		if err != nil {
			return err
		}
		return q.InsertOrganizationAuditEvent(ctx, sqlc.InsertOrganizationAuditEventParams{ID: auditID, OrganizationID: org, Actor: user,
			Kind: "integration", Action: "set", Subject: integrations.KindLinear})
	})
	switch {
	case isUniqueViolation(err):
		a.log.Info("linear install: workspace held by another organization", zap.String("organization", uuidString(org)), zap.String("workspace", ws.ID))
		return LinearWorkspaceClaimed, nil
	case errors.Is(err, pgx.ErrNoRows):
		return "", errNoSuchOrganization()
	case err != nil:
		return "", a.internal(ctx, "bind the Linear workspace", err)
	}
	a.log.Info("linear workspace bound", zap.String("request_id", RequestIDFromContext(ctx)), zap.String("organization", uuidString(org)),
		zap.String("workspace", ws.ID), zap.String("by", user))
	return LinearInstalled, nil
}

// sealLinearTokens seals a grant as the row's secrets box (bound to the row id
// and the secrets column, as every organization integration's secrets are).
func sealLinearTokens(box *secretbox.Box, id pgtype.UUID, t linear.Tokens) ([]byte, error) {
	m := map[string]string{
		linearAccessToken:     t.Access(),
		linearAccessExpiresAt: t.AccessExpiresAt.UTC().Format(time.RFC3339),
	}
	if t.Refresh() != "" {
		m[linearRefreshToken] = t.Refresh()
		m[linearRefreshExpiresAt] = t.RefreshExpiresAt.UTC().Format(time.RFC3339)
	}
	return sealMap(box, integrationAAD(id, integrationColSecrets), m)
}

// openLinearTokens opens the grant of a linear row; ok is false when it holds
// none.
func openLinearTokens(box *secretbox.Box, r sqlc.OrganizationIntegration) (linear.Tokens, bool, error) {
	m, err := openMap(box, integrationAAD(r.ID, integrationColSecrets), r.SecretsCiphertext)
	if err != nil {
		return linear.Tokens{}, false, err
	}
	if m[linearAccessToken] == "" {
		return linear.Tokens{}, false, nil
	}
	ae, _ := time.Parse(time.RFC3339, m[linearAccessExpiresAt])
	re, _ := time.Parse(time.RFC3339, m[linearRefreshExpiresAt])
	return linear.NewTokens(m[linearAccessToken], m[linearRefreshToken], ae, re), true, nil
}

// integrationsPage is the organization's Integrations page with ?<param>=code.
func integrationsPage(ctx context.Context, q *sqlc.Queries, org pgtype.UUID, param, code string) string {
	who := uuidString(org)
	if o, err := q.GetOrganization(ctx, org); err == nil && o.Slug != "" {
		who = o.Slug
	}
	return "/orgs/" + url.PathEscape(who) + "/integrations?" + param + "=" + url.QueryEscape(code)
}
