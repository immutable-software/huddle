package server

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/integrations/linear"
)

// linearWebhookQueries is what the webhook's issue store needs of the database.
type linearWebhookQueries interface {
	UpsertLinearIssue(ctx context.Context, arg sqlc.UpsertLinearIssueParams) (int64, error)
	DeleteLinearIssueByID(ctx context.Context, arg sqlc.DeleteLinearIssueByIDParams) (int64, error)
}

// LinearWebhookIssues writes the linear_issues rows the Linear webhook
// (IMM-3372) reduced from Issue events. It implements linear.IssueStore.
type LinearWebhookIssues struct{ q linearWebhookQueries }

// NewLinearWebhookIssues returns the store over the pool.
func NewLinearWebhookIssues(pool *pgxpool.Pool) *LinearWebhookIssues {
	return newLinearWebhookIssues(sqlc.New(pool))
}

func newLinearWebhookIssues(q linearWebhookQueries) *LinearWebhookIssues {
	return &LinearWebhookIssues{q: q}
}

var _ linear.IssueStore = (*LinearWebhookIssues)(nil)

// UpsertIssue stores the issue; an older updatedAt than the row's changes
// nothing (UpsertLinearIssue's own guard).
func (s *LinearWebhookIssues) UpsertIssue(ctx context.Context, organizationID string, iss linear.StoredIssue) error {
	org, err := parseUUID(organizationID)
	if err != nil {
		return err
	}
	_, err = s.q.UpsertLinearIssue(ctx, sqlc.UpsertLinearIssueParams{OrganizationID: org, Identifier: iss.Identifier,
		IssueID: iss.IssueID, TeamID: iss.TeamID, StateID: iss.StateID, StateName: iss.StateName, StateType: iss.StateType,
		Url: iss.URL, LinearUpdatedAt: pgtype.Timestamptz{Time: iss.UpdatedAt, Valid: true}})
	return err
}

// DeleteIssue removes the organization's row for Linear's issue id.
func (s *LinearWebhookIssues) DeleteIssue(ctx context.Context, organizationID, issueID string) error {
	org, err := parseUUID(organizationID)
	if err != nil {
		return err
	}
	_, err = s.q.DeleteLinearIssueByID(ctx, sqlc.DeleteLinearIssueByIDParams{OrganizationID: org, IssueID: issueID})
	return err
}
