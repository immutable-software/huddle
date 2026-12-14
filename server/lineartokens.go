package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/integrations"
	"github.com/andrewmyhre/huddle/integrations/linear"
	"github.com/andrewmyhre/huddle/secretbox"
)

// LinearTokens hands out an organization's Linear access token, refreshing it
// when it is about to expire (IMM-3368). Linear issues a refresh token to
// every authorization-code grant (actor=app included): the access token lasts
// about 24 hours and the refresh token 30 days from issue, and a refresh
// rotates both. The refresh runs under the organization's integrations lock,
// so two callers never spend the same refresh token, and the new pair is
// sealed into the row before the access token is used.
//
// When Linear refuses the refresh (revoked, expired, already spent) or the row
// has no refresh token left, the grant is dropped from the row and its public
// needs_reconnect flag is set; Test then tells the admin to connect again, and
// a new install clears the flag. A caller that sees Linear answer 401 to an
// access token it was given calls MarkNeedsReconnect.
type LinearTokens struct {
	pool *pgxpool.Pool
	box  *secretbox.Box
	app  LinearApp
	hc   *http.Client
	now  func() time.Time
	log  *zap.Logger
}

// Errors of AccessToken.
var (
	// ErrLinearNotConnected: the organization has no enabled linear row with
	// a grant (never connected, or turned off).
	ErrLinearNotConnected = linear.ErrNotConnected
	// ErrLinearReconnect: Linear refused the stored grant; an admin must
	// connect Linear again.
	ErrLinearReconnect = linear.ErrReconnect
)

// linearRefreshMargin refreshes an access token this long before it expires.
const linearRefreshMargin = 5 * time.Minute

// NewLinearTokens returns the token store. Every Linear call goes through the
// public-address client; WithHTTP replaces it for a test.
func NewLinearTokens(pool *pgxpool.Pool, box *secretbox.Box, app LinearApp, log *zap.Logger) *LinearTokens {
	if log == nil {
		log = zap.NewNop()
	}
	return &LinearTokens{pool: pool, box: box, app: app, hc: newProviderClient(nil), now: time.Now, log: log}
}

// WithHTTP sets the client used for Linear, for a test.
func (t *LinearTokens) WithHTTP(hc *http.Client) *LinearTokens { t.hc = hc; return t }

// WithClock sets the clock, for tests.
func (t *LinearTokens) WithClock(now func() time.Time) *LinearTokens { t.now = now; return t }

// fresh reports whether the access token can still be used for a while.
func (t *LinearTokens) fresh(tok linear.Tokens) bool {
	return tok.Access() != "" && tok.AccessExpiresAt.After(t.now().Add(linearRefreshMargin))
}

// AccessToken is the organization's current access token. The value is for an
// Authorization header only: never log, store or return it.
func (t *LinearTokens) AccessToken(ctx context.Context, org pgtype.UUID) (string, error) {
	q := sqlc.New(t.pool)
	row, err := q.GetOrganizationIntegration(ctx, sqlc.GetOrganizationIntegrationParams{OrganizationID: org, Kind: integrations.KindLinear})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrLinearNotConnected
	} else if err != nil {
		return "", err
	}
	if !row.Enabled {
		return "", ErrLinearNotConnected
	}
	tok, ok, err := openLinearTokens(t.box, row)
	if err != nil {
		return "", err
	}
	if !ok {
		if linearNeedsReconnect(row.Config) {
			return "", ErrLinearReconnect
		}
		return "", ErrLinearNotConnected
	}
	if t.fresh(tok) {
		return tok.Access(), nil
	}
	return t.refresh(ctx, org)
}

// refresh takes the lock, re-reads the row (another caller may have refreshed
// it meanwhile) and refreshes the grant when it is still stale.
func (t *LinearTokens) refresh(ctx context.Context, org pgtype.UUID) (string, error) {
	app, ok := t.app.App()
	if !ok {
		return "", errors.New("the Linear OAuth app is not configured on this server")
	}
	var access string
	reconnect := false
	err := pgx.BeginFunc(ctx, t.pool, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		if _, err := q.LockOrganizationForIntegrations(ctx, org); err != nil {
			return err
		}
		row, err := q.GetOrganizationIntegration(ctx, sqlc.GetOrganizationIntegrationParams{OrganizationID: org, Kind: integrations.KindLinear})
		if err != nil {
			return err
		}
		tok, ok, err := openLinearTokens(t.box, row)
		if err != nil {
			return err
		}
		if !ok {
			reconnect = linearNeedsReconnect(row.Config)
			return nil
		}
		if t.fresh(tok) {
			access = tok.Access()
			return nil
		}
		var next linear.Tokens
		switch {
		case tok.Refresh() == "" || (!tok.RefreshExpiresAt.IsZero() && !tok.RefreshExpiresAt.After(t.now())):
			err = linear.ErrRefused
		default:
			cctx, cancel := context.WithTimeout(ctx, linearInstallTimeout)
			next, err = linear.NewClient(app, t.hc).WithClock(t.now).Refresh(cctx, tok.Refresh())
			cancel()
		}
		switch {
		case errors.Is(err, linear.ErrRefused):
			reconnect = true
			return markLinearReconnect(ctx, q, row)
		case err != nil:
			return err
		}
		arg := sqlc.UpsertOrganizationIntegrationParams{ID: row.ID, OrganizationID: org, Kind: integrations.KindLinear, Enabled: row.Enabled,
			Config: row.Config, SecretsVersion: integrationSecretsVersion, UpdatedBy: row.UpdatedBy}
		if arg.SecretsCiphertext, err = sealLinearTokens(t.box, row.ID, next); err != nil {
			return err
		}
		if _, err := q.UpsertOrganizationIntegration(ctx, arg); err != nil {
			return err
		}
		access = next.Access()
		return nil
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return "", ErrLinearNotConnected
	case err != nil:
		t.log.Warn("linear token refresh failed", zap.String("organization", uuidString(org)), zap.Error(err))
		return "", err
	case reconnect:
		t.log.Info("linear grant refused; the organization must connect Linear again", zap.String("organization", uuidString(org)))
		return "", ErrLinearReconnect
	case access == "":
		return "", ErrLinearNotConnected
	}
	return access, nil
}

// MarkNeedsReconnect drops the organization's grant and sets needs_reconnect,
// for a caller whose access token Linear answered 401.
func (t *LinearTokens) MarkNeedsReconnect(ctx context.Context, org pgtype.UUID) error {
	return pgx.BeginFunc(ctx, t.pool, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		if _, err := q.LockOrganizationForIntegrations(ctx, org); err != nil {
			return err
		}
		row, err := q.GetOrganizationIntegration(ctx, sqlc.GetOrganizationIntegrationParams{OrganizationID: org, Kind: integrations.KindLinear})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		} else if err != nil {
			return err
		}
		return markLinearReconnect(ctx, q, row)
	})
}

// markLinearReconnect clears the row's sealed grant and sets needs_reconnect,
// keeping everything else.
func markLinearReconnect(ctx context.Context, q *sqlc.Queries, row sqlc.OrganizationIntegration) error {
	cfg, err := publicOf(row.Config)
	if err != nil {
		return err
	}
	cfg["needs_reconnect"] = true
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	_, err = q.UpsertOrganizationIntegration(ctx, sqlc.UpsertOrganizationIntegrationParams{ID: row.ID, OrganizationID: row.OrganizationID,
		Kind: row.Kind, Enabled: row.Enabled, Config: raw, SecretsVersion: integrationSecretsVersion, UpdatedBy: row.UpdatedBy})
	return err
}

func linearNeedsReconnect(raw []byte) bool {
	cfg, err := publicOf(raw)
	if err != nil {
		return false
	}
	v, _ := cfg["needs_reconnect"].(bool)
	return v
}

// ForOrganization is the token source the Linear kind's Linker uses: the same
// store addressed by the organization id as text (integrations.Config
// .OrganizationID).
func (t *LinearTokens) ForOrganization() linear.TokenSource { return linearOrgTokens{t} }

type linearOrgTokens struct{ t *LinearTokens }

func (o linearOrgTokens) AccessToken(ctx context.Context, org string) (string, error) {
	id, err := orgUUID(org)
	if err != nil {
		return "", linear.ErrNotConnected
	}
	return o.t.AccessToken(ctx, id)
}

func (o linearOrgTokens) MarkNeedsReconnect(ctx context.Context, org string) error {
	id, err := orgUUID(org)
	if err != nil {
		return nil
	}
	return o.t.MarkNeedsReconnect(ctx, id)
}
