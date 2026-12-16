package server

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// The Claude sign-in single flight across replicas (IMM-3464, epic IMM-3447,
// docs/design/multiple-replicas.md plan row P14). A login runs in one API
// process (its pod's events and its code relay are held there), so the
// subscription's claude_login_runs row names that process: a start on another
// replica is refused while the owner is alive, and a code or cancel request
// that lands elsewhere is forwarded to the owner (the Forwarder, IMM-3456).
// The row holds state only: never the authorize URL, the code or a credential.

// LoginClaims is the database single flight of the login relay.
type LoginClaims interface {
	// Claim takes the subscription's single flight for this replica. False:
	// another live replica holds it. A dead owner's row is taken over.
	Claim(ctx context.Context, subscriptionID, action string) (bool, error)
	// Release ends this replica's claim.
	Release(ctx context.Context, subscriptionID string) error
	// Owner is the boot id of the replica that holds the claim; false when
	// nobody does.
	Owner(ctx context.Context, subscriptionID string) (string, bool, error)
	// ClearDead removes a claim whose owner has no live heartbeat.
	ClearDead(ctx context.Context, subscriptionID string) error
}

// loginClaimStore is the part of the database the claims use.
type loginClaimStore interface {
	ClaimClaudeLoginRun(ctx context.Context, arg sqlc.ClaimClaudeLoginRunParams) (sqlc.ClaudeLoginRun, error)
	GetClaudeLoginRun(ctx context.Context, subscriptionID pgtype.UUID) (sqlc.ClaudeLoginRun, error)
	ReleaseClaudeLoginRun(ctx context.Context, arg sqlc.ReleaseClaudeLoginRunParams) error
	DeleteDeadClaudeLoginRun(ctx context.Context, subscriptionID pgtype.UUID) (int64, error)
}

// DBLoginClaims is LoginClaims over the database; the owner is this process.
type DBLoginClaims struct{ Q loginClaimStore }

func (c DBLoginClaims) Claim(ctx context.Context, id, action string) (bool, error) {
	u, err := parseUUID(id)
	if err != nil {
		return false, err
	}
	_, err = c.Q.ClaimClaudeLoginRun(ctx, sqlc.ClaimClaudeLoginRunParams{SubscriptionID: u, OwnerBootID: BootID(), Action: action})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (c DBLoginClaims) Release(ctx context.Context, id string) error {
	u, err := parseUUID(id)
	if err != nil {
		return err
	}
	return c.Q.ReleaseClaudeLoginRun(ctx, sqlc.ReleaseClaudeLoginRunParams{SubscriptionID: u, OwnerBootID: BootID()})
}

func (c DBLoginClaims) Owner(ctx context.Context, id string) (string, bool, error) {
	u, err := parseUUID(id)
	if err != nil {
		return "", false, err
	}
	row, err := c.Q.GetClaudeLoginRun(ctx, u)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return row.OwnerBootID, true, nil
}

func (c DBLoginClaims) ClearDead(ctx context.Context, id string) error {
	u, err := parseUUID(id)
	if err != nil {
		return err
	}
	_, err = c.Q.DeleteDeadClaudeLoginRun(ctx, u)
	return err
}

// matchLoginRoute names the subscription of a login route a non-owning replica forwards to the owner:
// POST .../login/code and DELETE .../login. Start and logout are not: they
// are refused by the claim instead.
func matchLoginRoute(r *http.Request) (string, bool) {
	switch r.Method {
	case http.MethodPost:
		return matchSubscriptionPath(MeSubscriptionLoginCodePath, r.URL.Path)
	case http.MethodDelete:
		return matchSubscriptionPath(MeSubscriptionLoginPath, r.URL.Path)
	}
	return "", false
}

// matchSubscriptionPath matches path against a route template and returns the
// {subscriptionID} segment.
func matchSubscriptionPath(tmpl, path string) (string, bool) {
	t := strings.Split(strings.Trim(tmpl, "/"), "/")
	p := strings.Split(strings.Trim(path, "/"), "/")
	if len(t) != len(p) {
		return "", false
	}
	var id string
	for i, seg := range t {
		switch {
		case seg == "{subscriptionID}":
			id = p[i]
		case strings.HasPrefix(seg, "{"):
		case seg != p[i]:
			return "", false
		}
	}
	return id, id != ""
}
