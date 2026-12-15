package server

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// An organization's GitHub installations (IMM-3418, epic IMM-3413): the
// Integrations page lists them and removes one.
//
//   - GET .../integrations/github/installations: every installation the
//     organization holds, oldest first (OrganizationIntegrations: Read, as the
//     organization's other integration reads).
//   - DELETE .../integrations/github/installations/{installationID}: removes one
//     by its row id (OrganizationIntegrations: Patch, the permission that adds
//     one through the install flow). Refused with 409 naming the count while
//     any project link was made through it. The installation stays on GitHub
//     and in every other organization holding it. Audited (kind integration,
//     action delete) in the same transaction.
//
// The row is locked FOR UPDATE before the links are counted, and a link insert
// takes a key-share lock on it through project_integration_links'
// github_installation foreign key, so a link made concurrently either is
// counted or fails once the row is gone; ON DELETE CASCADE never removes a
// link silently here.

// The installation routes.
const (
	OrganizationGitHubInstallationsPath = OrganizationIntegrationsPath + "/github/installations"
	OrganizationGitHubInstallationPath  = OrganizationGitHubInstallationsPath + "/{installationID}"
)

type orgGitHubInstallationStore interface {
	ListOrganizationGitHubInstallations(ctx context.Context, organizationID pgtype.UUID) ([]sqlc.OrganizationGithubInstallation, error)
	// inInstallationTx runs fn in one transaction, committed only when fn
	// returns nil.
	inInstallationTx(ctx context.Context, fn func(orgGitHubInstallationTx) error) error
}

type orgGitHubInstallationTx interface {
	LockOrganizationForIntegrations(ctx context.Context, id pgtype.UUID) (pgtype.UUID, error)
	LockOrganizationGitHubInstallation(ctx context.Context, arg sqlc.LockOrganizationGitHubInstallationParams) (sqlc.OrganizationGithubInstallation, error)
	CountGitHubInstallationLinks(ctx context.Context, githubInstallation pgtype.UUID) (int64, error)
	DeleteOrganizationGitHubInstallation(ctx context.Context, arg sqlc.DeleteOrganizationGitHubInstallationParams) (int64, error)
	InsertOrganizationAuditEvent(ctx context.Context, arg sqlc.InsertOrganizationAuditEventParams) error
}

func (s pgOrganizationIntegrationStore) inInstallationTx(ctx context.Context, fn func(orgGitHubInstallationTx) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return fn(sqlc.New(tx)) })
}

// OrgGitHubInstallation is one GitHub installation the organization holds.
type OrgGitHubInstallation struct {
	ID             string    `json:"id" doc:"The binding's id in Huddle, the one DELETE takes."`
	InstallationID int64     `json:"installation_id" doc:"GitHub's installation id."`
	AccountLogin   string    `json:"account_login" doc:"The GitHub account the App is installed on."`
	AccountType    string    `json:"account_type" doc:"User or Organization; empty when GitHub did not say."`
	Suspended      bool      `json:"suspended" doc:"True while the installation is suspended on GitHub."`
	CreatedBy      string    `json:"created_by"`
	CreatedAt      time.Time `json:"created_at"`
}

// OrgGitHubInstallationsOutput is the answer of the list.
type OrgGitHubInstallationsOutput struct {
	Body struct {
		Installations []OrgGitHubInstallation `json:"installations"`
	}
}

// OrgGitHubInstallationInput names one installation of the organization.
type OrgGitHubInstallationInput struct {
	OrgID          string `path:"orgID" doc:"The organization's id or its slug."`
	InstallationID string `path:"installationID" doc:"The binding's id (the id the list gives), not GitHub's installation id."`
}

func errNoSuchGitHubInstallation() error {
	return huma.Error404NotFound("this organization holds no such GitHub installation")
}

// ListGitHubInstallations is GET .../integrations/github/installations.
func (a *OrganizationIntegrationsAPI) ListGitHubInstallations(ctx context.Context, in *OrganizationIntegrationsInput) (*OrgGitHubInstallationsOutput, error) {
	org, err := routeOrganization(ctx, in.OrgID)
	if err != nil {
		return nil, err
	}
	rows, err := a.installations.ListOrganizationGitHubInstallations(ctx, org)
	if err != nil {
		return nil, a.internal(ctx, "list the GitHub installations", err)
	}
	out := &OrgGitHubInstallationsOutput{}
	out.Body.Installations = make([]OrgGitHubInstallation, 0, len(rows))
	for _, r := range rows {
		out.Body.Installations = append(out.Body.Installations, OrgGitHubInstallation{ID: uuidString(r.ID), InstallationID: r.InstallationID,
			AccountLogin: r.AccountLogin, AccountType: r.AccountType, Suspended: r.Suspended, CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt.Time})
	}
	return out, nil
}

// RemoveGitHubInstallation is DELETE .../integrations/github/installations/{installationID}.
func (a *OrganizationIntegrationsAPI) RemoveGitHubInstallation(ctx context.Context, in *OrgGitHubInstallationInput) (*struct{}, error) {
	s, ok := SessionFromContext(ctx)
	if !ok {
		return nil, huma.Error403Forbidden("only a signed-in user can remove a GitHub installation")
	}
	org, err := routeOrganization(ctx, in.OrgID)
	if err != nil {
		return nil, err
	}
	var id pgtype.UUID
	if err := id.Scan(in.InstallationID); err != nil || !id.Valid {
		return nil, errNoSuchGitHubInstallation()
	}
	var removed sqlc.OrganizationGithubInstallation
	err = a.installations.inInstallationTx(ctx, func(tx orgGitHubInstallationTx) error {
		if _, err := tx.LockOrganizationForIntegrations(ctx, org); errors.Is(err, pgx.ErrNoRows) {
			return errNoSuchOrganization()
		} else if err != nil {
			return a.internal(ctx, "lock organization", err)
		}
		inst, err := tx.LockOrganizationGitHubInstallation(ctx, sqlc.LockOrganizationGitHubInstallationParams{OrganizationID: org, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoSuchGitHubInstallation()
		} else if err != nil {
			return a.internal(ctx, "read the GitHub installation", err)
		}
		n, err := tx.CountGitHubInstallationLinks(ctx, id)
		if err != nil {
			return a.internal(ctx, "count the installation's links", err)
		}
		if n > 0 {
			return huma.Error409Conflict(installationInUse(inst.AccountLogin, n))
		}
		if _, err := tx.DeleteOrganizationGitHubInstallation(ctx, sqlc.DeleteOrganizationGitHubInstallationParams{OrganizationID: org, ID: id}); err != nil {
			return a.internal(ctx, "delete the GitHub installation", err)
		}
		auditID, err := newUUID()
		if err != nil {
			return a.internal(ctx, "mint audit id", err)
		}
		if err := tx.InsertOrganizationAuditEvent(ctx, sqlc.InsertOrganizationAuditEventParams{ID: auditID, OrganizationID: org, Actor: s.UserID,
			Kind: "integration", Action: "delete", Subject: "github installation " + inst.AccountLogin + " (" + strconv.FormatInt(inst.InstallationID, 10) + ")"}); err != nil {
			return a.internal(ctx, "write organization audit event", err)
		}
		removed = inst
		return nil
	})
	if err != nil {
		return nil, err
	}
	a.log.Info("github installation removed", zap.String("request_id", RequestIDFromContext(ctx)),
		zap.String("organization", uuidString(org)), zap.Int64("installation_id", removed.InstallationID), zap.String("by", s.UserID))
	return &struct{}{}, nil
}

// installationInUse is the 409 text: how many project links still use it.
func installationInUse(login string, n int64) string {
	links := "project links still use"
	if n == 1 {
		links = "project link still uses"
	}
	return strconv.FormatInt(n, 10) + " " + links + " the GitHub installation on " + login + "; unlink those repositories first"
}
