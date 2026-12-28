package server

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	"github.com/andrewmyhre/go-web-base/core/logging"
	"github.com/andrewmyhre/huddle/db"
	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/secretbox"
)

// Organization secrets (IMM-3572, epic IMM-3571). An organization's secrets
// are the project secrets' sibling one tier up: same name rules, value
// rules and count cap, sealed with secretbox under the credentials key and
// bound to the row (orgSecretAAD), write-only through the API. Only an
// Organization Admin (and so an Owner) creates, replaces and deletes one
// (OrganizationSecrets: Create, Patch, Delete); an Organization Manager and
// above reads the names (OrganizationSecrets: Read), never a value. No
// token of any kind reaches these routes.
//
// This file is storage and the API. A launch receives the values through
// ProjectSecretAPI.LaunchEnv (IMM-3573), project secrets of the same name
// winning; the UI is IMM-3574.
//
// Every change writes an organization_audit_events row (kind secret) in
// the same transaction, and a log line in the api scope, each with the
// name only.

// orgSecretAuditKind is the organization audit kind of a secret change.
const orgSecretAuditKind = "secret"

// organizationSecretStore is what the API reads and writes through.
// pgOrganizationSecretStore is Postgres; a test uses a fake.
type organizationSecretStore interface {
	ListOrganizationSecretNames(ctx context.Context, organizationID pgtype.UUID) ([]sqlc.ListOrganizationSecretNamesRow, error)
	ListOrganizationSecretValues(ctx context.Context, organizationID pgtype.UUID) ([]sqlc.ListOrganizationSecretValuesRow, error)
	// inTx runs fn in one transaction, committed only when fn returns nil.
	inTx(ctx context.Context, fn func(organizationSecretTx) error) error
}

// organizationSecretTx is a write's transaction.
type organizationSecretTx interface {
	LockOrganizationForSecrets(ctx context.Context, id pgtype.UUID) (pgtype.UUID, error)
	GetOrganizationSecretID(ctx context.Context, arg sqlc.GetOrganizationSecretIDParams) (pgtype.UUID, error)
	CountOrganizationSecrets(ctx context.Context, organizationID pgtype.UUID) (int64, error)
	InsertOrganizationSecret(ctx context.Context, arg sqlc.InsertOrganizationSecretParams) error
	ReplaceOrganizationSecret(ctx context.Context, arg sqlc.ReplaceOrganizationSecretParams) (int64, error)
	DeleteOrganizationSecret(ctx context.Context, arg sqlc.DeleteOrganizationSecretParams) (int64, error)
	InsertOrganizationAuditEvent(ctx context.Context, arg sqlc.InsertOrganizationAuditEventParams) error
}

// pgOrganizationSecretStore is organizationSecretStore over a pool.
type pgOrganizationSecretStore struct {
	*sqlc.Queries
	pool *pgxpool.Pool
}

func (s pgOrganizationSecretStore) inTx(ctx context.Context, fn func(organizationSecretTx) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return fn(sqlc.New(tx)) })
}

// OrganizationSecret is an organization secret as the API shows it: never
// its value.
type OrganizationSecret struct {
	Name      string    `json:"name"`
	ValueSet  bool      `json:"value_set" doc:"Always true: a secret exists only with a value. The value itself is write-only and never returned."`
	CreatedBy string    `json:"created_by" doc:"The OIDC subject of the person who first set it."`
	UpdatedBy string    `json:"updated_by" doc:"The OIDC subject of the person who last set it."`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// OrganizationSecretsInput names an organization's secrets.
type OrganizationSecretsInput struct {
	OrgID string `path:"orgID" doc:"The organization's id or its slug."`
}

// ListOrganizationSecretsOutput is the response of GET .../secrets.
type ListOrganizationSecretsOutput struct {
	Body struct {
		Secrets []OrganizationSecret `json:"secrets" nullable:"false" doc:"By name. Never a value."`
	}
}

// OrganizationSecretInput names one secret of an organization.
type OrganizationSecretInput struct {
	OrgID string `path:"orgID" doc:"The organization's id or its slug."`
	Name  string `path:"name" minLength:"1" maxLength:"64" doc:"The environment variable the harness receives it as: upper-case letters, digits and underscores, not starting with a digit. Names starting HUDDLE_, ANTHROPIC_, CLAUDE_ or LD_, and HOME, PATH, NODE_OPTIONS and NODE_PATH, are reserved."`
}

// SetOrganizationSecretInput is the request of PUT .../secrets/{name}.
type SetOrganizationSecretInput struct {
	OrgID string `path:"orgID" doc:"The organization's id or its slug."`
	Name  string `path:"name" minLength:"1" maxLength:"64" doc:"The environment variable the harness receives it as: upper-case letters, digits and underscores, not starting with a digit. Names starting HUDDLE_, ANTHROPIC_, CLAUDE_ or LD_, and HOME, PATH, NODE_OPTIONS and NODE_PATH, are reserved."`
	Body  struct {
		// No schema bounds on the value: the handler checks it, so no
		// validation error can be about the value (huma's are scrubbed of
		// values anyway, router.go).
		Value string `json:"value" writeOnly:"true" doc:"The value. Write-only: it is never returned. 1 to 8192 bytes of UTF-8 with no NUL. A value shorter than 8 characters is not redacted from the agent's output."`
	}
}

// SetOrganizationSecretOutput is the response of PUT .../secrets/{name}.
type SetOrganizationSecretOutput struct {
	Body struct {
		Secret  OrganizationSecret `json:"secret" doc:"The secret as stored. Never its value."`
		Created bool               `json:"created" doc:"True when the name was new, false when an existing value was replaced."`
	}
}

// OrganizationSecretAPI serves the organization secret routes.
type OrganizationSecretAPI struct {
	store organizationSecretStore
	box   *secretbox.Box
	// authz decides the replace's own check (OrganizationSecrets: Patch);
	// nil refuses every replace.
	authz Authorizer
	log   *zap.Logger
}

// NewOrganizationSecretAPI returns the handlers. pool and box are used only
// when a handler runs, so the OpenAPI command passes nil.
func NewOrganizationSecretAPI(pool *pgxpool.Pool, box *secretbox.Box, authz Authorizer, log *zap.Logger) *OrganizationSecretAPI {
	if log == nil {
		log = zap.NewNop()
	}
	a := &OrganizationSecretAPI{box: box, authz: authz, log: log.With(zap.String("scope", logging.ScopeAPI))}
	if pool != nil {
		a.store = pgOrganizationSecretStore{Queries: sqlc.New(pool), pool: pool}
	}
	return a
}

// organizationSecretsPatch is the permission a replace needs on top of the
// route's OrganizationSecrets: Create.
var organizationSecretsPatch = Permission{Resource: OrganizationSecrets, Verb: Patch}

// orgSecretAADVersion versions the binding below, as secretAADVersion does.
const orgSecretAADVersion = "huddle-go/org-secret/v1\x00"

// orgSecretAAD is the additional data an organization secret is sealed
// with: its row id, its organization and its name, so a ciphertext copied
// onto another row, or a row moved or renamed, does not open. It differs
// from a project secret's (the prefix), so one never opens as the other.
// The ids are fixed width, so the encoding is unambiguous.
func orgSecretAAD(id, org pgtype.UUID, name string) []byte {
	b := make([]byte, 0, len(orgSecretAADVersion)+32+len(name))
	b = append(b, orgSecretAADVersion...)
	b = append(b, id.Bytes[:]...)
	b = append(b, org.Bytes[:]...)
	return append(b, name...)
}

func (a *OrganizationSecretAPI) internal(ctx context.Context, what string, err error) error {
	a.log.Warn(what+" failed", zap.String("request_id", RequestIDFromContext(ctx)), zap.Error(err))
	return huma.Error500InternalServerError("the organization secret store failed; try again")
}

func organizationSecretRow(r sqlc.ListOrganizationSecretNamesRow) OrganizationSecret {
	return OrganizationSecret{Name: r.Name, ValueSet: true, CreatedBy: r.CreatedBy, UpdatedBy: r.UpdatedBy,
		CreatedAt: r.CreatedAt.Time, UpdatedAt: r.UpdatedAt.Time}
}

// List is GET /api/v1/orgs/{orgID}/secrets: the names, never a value.
func (a *OrganizationSecretAPI) List(ctx context.Context, in *OrganizationSecretsInput) (*ListOrganizationSecretsOutput, error) {
	if err := refuseToken(ctx, "list an organization's secrets"); err != nil {
		return nil, err
	}
	org, err := parseUUID(in.OrgID)
	if err != nil {
		return nil, errNoSuchOrganization()
	}
	rows, err := a.store.ListOrganizationSecretNames(ctx, org)
	if err != nil {
		return nil, a.internal(ctx, "list organization secrets", err)
	}
	out := &ListOrganizationSecretsOutput{}
	out.Body.Secrets = make([]OrganizationSecret, 0, len(rows))
	for _, r := range rows {
		out.Body.Secrets = append(out.Body.Secrets, organizationSecretRow(r))
	}
	return out, nil
}

// Set is PUT /api/v1/orgs/{orgID}/secrets/{name}: it stores a new secret or
// replaces an existing one's value, and writes the audit row in the same
// transaction. A new name needs the route's OrganizationSecrets: Create; an
// existing one also OrganizationSecrets: Patch, checked here (403 without
// it). 422 for a name or value the rules refuse, or a 51st secret.
func (a *OrganizationSecretAPI) Set(ctx context.Context, in *SetOrganizationSecretInput) (*SetOrganizationSecretOutput, error) {
	if err := refuseToken(ctx, "set an organization's secret"); err != nil {
		return nil, err
	}
	s, ok := SessionFromContext(ctx)
	if !ok {
		return nil, huma.Error403Forbidden("only a signed-in user can manage organization secrets")
	}
	if err := validateSecretName(in.Name); err != nil {
		return nil, huma.Error422UnprocessableEntity(err.Error())
	}
	if err := validateSecretValue(in.Body.Value); err != nil {
		return nil, huma.Error422UnprocessableEntity(err.Error())
	}
	org, err := parseUUID(in.OrgID)
	if err != nil {
		return nil, errNoSuchOrganization()
	}
	if a.box == nil {
		return nil, huma.Error503ServiceUnavailable("organization secrets cannot be stored on this server: it has no credentials key")
	}
	var created bool
	err = a.store.inTx(ctx, func(tx organizationSecretTx) error {
		if _, err := tx.LockOrganizationForSecrets(ctx, org); errors.Is(err, pgx.ErrNoRows) {
			return errNoSuchOrganization()
		} else if err != nil {
			return a.internal(ctx, "lock organization", err)
		}
		id, err := tx.GetOrganizationSecretID(ctx, sqlc.GetOrganizationSecretIDParams{OrganizationID: org, Name: in.Name})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			created = true
		case err != nil:
			return a.internal(ctx, "read organization secret", err)
		}
		if created {
			n, err := tx.CountOrganizationSecrets(ctx, org)
			if err != nil {
				return a.internal(ctx, "count organization secrets", err)
			}
			if n >= maxProjectSecrets {
				return huma.Error422UnprocessableEntity(fmt.Sprintf("the organization already has %d secrets, the most it may hold", maxProjectSecrets))
			}
			if id, err = newUUID(); err != nil {
				return a.internal(ctx, "mint secret id", err)
			}
		} else if !a.mayPatch(s.UserID, org) {
			return huma.Error403Forbidden("replacing a secret's value needs " + organizationSecretsPatch.String())
		}
		sealed, err := a.box.Seal([]byte(in.Body.Value), orgSecretAAD(id, org, in.Name))
		if err != nil {
			return a.internal(ctx, "seal organization secret", err)
		}
		action := "replace"
		if created {
			action = "set"
			err = tx.InsertOrganizationSecret(ctx, sqlc.InsertOrganizationSecretParams{ID: id, OrganizationID: org, Name: in.Name, ValueCiphertext: sealed, CreatedBy: s.UserID})
		} else {
			var n int64
			n, err = tx.ReplaceOrganizationSecret(ctx, sqlc.ReplaceOrganizationSecretParams{ID: id, OrganizationID: org, ValueCiphertext: sealed, UpdatedBy: s.UserID})
			if err == nil && n == 0 {
				err = errors.New("the secret row vanished under its organization's lock")
			}
		}
		if err != nil {
			return a.internal(ctx, "store organization secret", err)
		}
		return a.audit(ctx, tx, org, s.UserID, action, in.Name)
	})
	if err != nil {
		return nil, err
	}
	a.log.Info("organization secret "+map[bool]string{true: "set", false: "replaced"}[created],
		zap.String("request_id", RequestIDFromContext(ctx)), zap.String("organization", uuidString(org)),
		zap.String("name", in.Name), zap.String("by", s.UserID))
	// Read back for the answer, so it carries the stored times.
	rows, err := a.store.ListOrganizationSecretNames(ctx, org)
	if err != nil {
		return nil, a.internal(ctx, "list organization secrets", err)
	}
	out := &SetOrganizationSecretOutput{}
	out.Body.Created = created
	for _, r := range rows {
		if r.Name == in.Name {
			out.Body.Secret = organizationSecretRow(r)
		}
	}
	if out.Body.Secret.Name == "" {
		// Deleted between the commit and the read: say what was stored.
		out.Body.Secret = OrganizationSecret{Name: in.Name, ValueSet: true, CreatedBy: s.UserID, UpdatedBy: s.UserID}
	}
	return out, nil
}

// Delete is DELETE /api/v1/orgs/{orgID}/secrets/{name}: it removes the
// secret and writes the audit row in the same transaction. A running
// session keeps the value it was launched with. 404 for a name the
// organization does not have.
func (a *OrganizationSecretAPI) Delete(ctx context.Context, in *OrganizationSecretInput) (*struct{}, error) {
	if err := refuseToken(ctx, "delete an organization's secret"); err != nil {
		return nil, err
	}
	s, ok := SessionFromContext(ctx)
	if !ok {
		return nil, huma.Error403Forbidden("only a signed-in user can manage organization secrets")
	}
	org, err := parseUUID(in.OrgID)
	if err != nil {
		return nil, errNoSuchOrganization()
	}
	err = a.store.inTx(ctx, func(tx organizationSecretTx) error {
		if _, err := tx.LockOrganizationForSecrets(ctx, org); errors.Is(err, pgx.ErrNoRows) {
			return errNoSuchOrganization()
		} else if err != nil {
			return a.internal(ctx, "lock organization", err)
		}
		n, err := tx.DeleteOrganizationSecret(ctx, sqlc.DeleteOrganizationSecretParams{OrganizationID: org, Name: in.Name})
		if err != nil {
			return a.internal(ctx, "delete organization secret", err)
		}
		if n == 0 {
			return errNoSuchSecret()
		}
		return a.audit(ctx, tx, org, s.UserID, "delete", in.Name)
	})
	if err != nil {
		return nil, err
	}
	a.log.Info("organization secret deleted",
		zap.String("request_id", RequestIDFromContext(ctx)), zap.String("organization", uuidString(org)),
		zap.String("name", in.Name), zap.String("by", s.UserID))
	return nil, nil
}

// audit writes the change's row in tx.
func (a *OrganizationSecretAPI) audit(ctx context.Context, tx organizationSecretTx, org pgtype.UUID, actor, action, name string) error {
	id, err := newUUID()
	if err != nil {
		return a.internal(ctx, "mint audit id", err)
	}
	if err := tx.InsertOrganizationAuditEvent(ctx, sqlc.InsertOrganizationAuditEventParams{ID: id, OrganizationID: org, Actor: actor,
		Kind: orgSecretAuditKind, Action: action, Subject: name}); err != nil {
		return a.internal(ctx, "write organization audit event", err)
	}
	return nil
}

// mayPatch reports whether sub holds OrganizationSecrets: Patch in the
// organization. It fails closed: no authorizer or an error is a no.
func (a *OrganizationSecretAPI) mayPatch(sub string, org pgtype.UUID) bool {
	if a.authz == nil {
		return false
	}
	scope := db.Scope{Organization: organizationDomainOf(uuidString(org))}
	ok, err := a.authz.Authorize(sub, scope, string(organizationSecretsPatch.Resource), string(organizationSecretsPatch.Verb))
	return err == nil && ok
}

// OpenValue opens the organization's one secret of that name, and false when
// it has none (IMM-3598): an MCP header naming an organization secret, read
// by the MCP proxy at each call. Only that row is opened, and only from that
// organization. Nothing here logs a value.
func (a *OrganizationSecretAPI) OpenValue(ctx context.Context, org pgtype.UUID, name string) (string, bool, error) {
	rows, err := a.store.ListOrganizationSecretValues(ctx, org)
	if err != nil {
		return "", false, err
	}
	for _, r := range rows {
		if r.Name != name {
			continue
		}
		if a.box == nil {
			return "", false, errors.New("organization secrets cannot be opened: the server has no credentials key")
		}
		v, err := a.box.Open(r.ValueCiphertext, orgSecretAAD(r.ID, org, r.Name))
		if err != nil {
			return "", false, errSecretUnopenable{name: r.Name, org: true}
		}
		return string(v), true, nil
	}
	return "", false, nil
}

// OpenValues opens the organization's secrets, name to value. It is the
// only reader of a value and exists for the launch merge (IMM-3573); no
// route calls it. A secret that does not open fails the whole call, as a
// project's does (errSecretUnopenable's wording names the secret, never its
// bytes). Nothing here logs a value.
func (a *OrganizationSecretAPI) OpenValues(ctx context.Context, org pgtype.UUID) (map[string]string, error) {
	rows, err := a.store.ListOrganizationSecretValues(ctx, org)
	if err != nil {
		return nil, a.internal(ctx, "read organization secrets", err)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	if a.box == nil {
		return nil, errors.New("organization secrets cannot be opened: the server has no credentials key")
	}
	out := make(map[string]string, len(rows))
	for _, r := range rows {
		v, err := a.box.Open(r.ValueCiphertext, orgSecretAAD(r.ID, org, r.Name))
		if err != nil {
			return nil, errSecretUnopenable{name: r.Name, org: true}
		}
		out[r.Name] = string(v)
	}
	return out, nil
}
