package server

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/integrations/github"
)

// githubWebhookActor is the audit actor and updated_by of a change GitHub's
// own installation webhook makes.
const githubWebhookActor = "github-webhook"

type githubInstallationQueries interface {
	DeleteGitHubInstallation(ctx context.Context, arg sqlc.DeleteGitHubInstallationParams) (int64, error)
	SetGitHubInstallationSuspended(ctx context.Context, arg sqlc.SetGitHubInstallationSuspendedParams) (int64, error)
	InsertOrganizationAuditEvent(ctx context.Context, arg sqlc.InsertOrganizationAuditEventParams) error
}

// GitHubInstallations changes an organization's binding to a GitHub
// installation when GitHub says it was deleted or (un)suspended (IMM-2982). It
// is the server-set path: only the signed webhook, never a request, reaches it.
// It implements github.InstallationStore. The webhook route calls it once for
// each organization holding the installation (IMM-3416), and each call changes
// only that organization's row. Each change and its audit row are one
// transaction, and a statement that matches no row (a repeat, or an
// installation the organization no longer holds) writes nothing.
type GitHubInstallations struct {
	pool *pgxpool.Pool
	// tx runs fn in a transaction; replaced in tests.
	tx func(ctx context.Context, fn func(githubInstallationQueries) error) error
}

// NewGitHubInstallations returns the store over pool.
func NewGitHubInstallations(pool *pgxpool.Pool) *GitHubInstallations {
	g := &GitHubInstallations{pool: pool}
	g.tx = func(ctx context.Context, fn func(githubInstallationQueries) error) error {
		return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error { return fn(sqlc.New(tx)) })
	}
	return g
}

func (g *GitHubInstallations) change(ctx context.Context, org, installation, action, subject string, run func(q githubInstallationQueries, o pgtype.UUID, inst int64) (int64, error)) (bool, error) {
	var o pgtype.UUID
	if err := o.Scan(org); err != nil || !o.Valid {
		return false, errors.New("github installation: organization id is not a uuid")
	}
	inst, err := strconv.ParseInt(installation, 10, 64)
	if err != nil || inst < 1 {
		return false, errors.New("github installation: installation id is not a positive integer")
	}
	var changed bool
	err = g.tx(ctx, func(q githubInstallationQueries) error {
		n, err := run(q, o, inst)
		if err != nil || n == 0 {
			return err
		}
		id, err := newUUID()
		if err != nil {
			return err
		}
		changed = true
		return q.InsertOrganizationAuditEvent(ctx, sqlc.InsertOrganizationAuditEventParams{ID: id, OrganizationID: o, Actor: githubWebhookActor,
			Kind: "integration", Action: action, Subject: subject})
	})
	return changed, err
}

// ClearInstallation deletes the organization's binding to the installation,
// and with it the repository links made through it. The organization's GitHub
// integration stays installed and enabled, and its other installations stay.
func (g *GitHubInstallations) ClearInstallation(ctx context.Context, org, installation string) (bool, error) {
	return g.change(ctx, org, installation, "delete", "github installation removed by GitHub", func(q githubInstallationQueries, o pgtype.UUID, inst int64) (int64, error) {
		return q.DeleteGitHubInstallation(ctx, sqlc.DeleteGitHubInstallationParams{OrganizationID: o, InstallationID: inst})
	})
}

// SetSuspended flags or unflags the installation as suspended.
func (g *GitHubInstallations) SetSuspended(ctx context.Context, org, installation string, suspended bool) (bool, error) {
	subject := "github installation resumed by GitHub"
	if suspended {
		subject = "github installation suspended by GitHub"
	}
	return g.change(ctx, org, installation, "set", subject, func(q githubInstallationQueries, o pgtype.UUID, inst int64) (int64, error) {
		return q.SetGitHubInstallationSuspended(ctx, sqlc.SetGitHubInstallationSuspendedParams{Suspended: suspended, OrganizationID: o, InstallationID: inst})
	})
}

// githubInstallationReader reads the organization's first installation.
type githubInstallationReader interface {
	FirstOrganizationGitHubInstallation(ctx context.Context, organizationID pgtype.UUID) (sqlc.OrganizationGithubInstallation, error)
}

// githubInstallationKeys are the org config keys that once held the
// organization's one installation (before IMM-3416) and that
// withFirstGitHubInstallation now fills from organization_github_installations.
var githubInstallationKeys = []string{"installation_id", "account_login", "account_type", "suspended"}

// withFirstGitHubInstallation puts the organization's oldest installation that
// is not suspended (the oldest of all when every one is) into its GitHub
// config as installation_id, account_login, account_type and suspended, the
// keys the single-installation reader (the Integrations page) reads. Repository links read every
// installation instead (withGitHubInstallations, IMM-3419). Any
// such key left in the stored config is dropped first, so only the
// installations table speaks; an organization with none gets none.
//
// Temporary (IMM-3416): an organization may hold several installations;
// session tokens and the huddle_github tools resolve each link's own
// (linkInstallation, IMM-3420), and the installation list (IMM-3418)
// replaces this.
func withFirstGitHubInstallation(ctx context.Context, q githubInstallationReader, org pgtype.UUID, cfg map[string]any) error {
	_, err := firstGitHubInstallation(ctx, q, org, cfg)
	return err
}

// firstGitHubInstallation is withFirstGitHubInstallation and also returns
// the id of the installation row it put in cfg (not valid when the
// organization holds none), so a reader can tell which links were made
// through it.
func firstGitHubInstallation(ctx context.Context, q githubInstallationReader, org pgtype.UUID, cfg map[string]any) (pgtype.UUID, error) {
	for _, k := range githubInstallationKeys {
		delete(cfg, k)
	}
	inst, err := q.FirstOrganizationGitHubInstallation(ctx, org)
	if errors.Is(err, pgx.ErrNoRows) {
		return pgtype.UUID{}, nil
	} else if err != nil {
		return pgtype.UUID{}, err
	}
	cfg["installation_id"] = inst.InstallationID
	cfg["account_login"] = inst.AccountLogin
	if inst.AccountType != "" {
		cfg["account_type"] = inst.AccountType
	}
	cfg["suspended"] = inst.Suspended
	return inst.ID, nil
}

// githubInstallationLister reads every installation the organization holds.
type githubInstallationLister interface {
	ListOrganizationGitHubInstallations(ctx context.Context, organizationID pgtype.UUID) ([]sqlc.OrganizationGithubInstallation, error)
}

// withGitHubInstallations puts every installation the organization holds,
// oldest first, into its GitHub config under github.ConfigInstallations, for
// the repository link calls (IMM-3419), which act through the installation a
// repository was listed through (github.InstallationByRef). The
// single-installation keys are dropped first, so a link call never reads
// them; an organization with none gets an empty list.
func withGitHubInstallations(ctx context.Context, q githubInstallationLister, org pgtype.UUID, cfg map[string]any) error {
	for _, k := range githubInstallationKeys {
		delete(cfg, k)
	}
	rows, err := q.ListOrganizationGitHubInstallations(ctx, org)
	if err != nil {
		return err
	}
	ins := make([]github.OrgInstallation, 0, len(rows))
	for _, r := range rows {
		ins = append(ins, github.OrgInstallation{Ref: uuidString(r.ID), ID: r.InstallationID, AccountLogin: r.AccountLogin, AccountType: r.AccountType, Suspended: r.Suspended})
	}
	cfg[github.ConfigInstallations] = ins
	return nil
}

// linkInstallation is the installation a repository link acts through
// (IMM-3420), from the organization's installations (oldest first): the one
// the link stored (IMM-3419). A link that stored none (made before
// IMM-3419, or whose installation row is gone) takes the installation whose
// account owns the repository, and failing that the oldest one that is not
// suspended. ok is false only when the organization holds no installation,
// or none of those rules finds one.
func linkInstallation(ins []sqlc.OrganizationGithubInstallation, linked pgtype.UUID, repo string) (sqlc.OrganizationGithubInstallation, bool) {
	if linked.Valid {
		for _, in := range ins {
			if in.ID == linked {
				return in, true
			}
		}
	}
	owner, _, _ := strings.Cut(repo, "/")
	for _, in := range ins {
		if owner != "" && strings.EqualFold(in.AccountLogin, owner) {
			return in, true
		}
	}
	for _, in := range ins {
		if !in.Suspended {
			return in, true
		}
	}
	return sqlc.OrganizationGithubInstallation{}, false
}

// installationConfig is the org config of one installation, in the
// single-installation keys the token and tool code reads (installation_id,
// account_login, account_type, suspended), on top of the stored config base
// (which is not changed).
func installationConfig(base map[string]any, in sqlc.OrganizationGithubInstallation) map[string]any {
	cfg := make(map[string]any, len(base)+4)
	for k, v := range base {
		cfg[k] = v
	}
	for _, k := range githubInstallationKeys {
		delete(cfg, k)
	}
	delete(cfg, github.ConfigInstallations)
	cfg["installation_id"] = in.InstallationID
	cfg["account_login"] = in.AccountLogin
	if in.AccountType != "" {
		cfg["account_type"] = in.AccountType
	}
	cfg["suspended"] = in.Suspended
	return cfg
}
