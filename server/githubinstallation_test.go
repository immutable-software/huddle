package server

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/integrations/github"
)

// installationInConfig is the in-memory fakes' installation: for brevity they
// keep it in their GitHub row's config as the row held it before IMM-3416
// (installation_id, account_login, account_type, suspended), and this reads
// it back as the organization's first installation. No row, or no
// installation_id, is no installation.
func installationInConfig(row *sqlc.OrganizationIntegration) (sqlc.OrganizationGithubInstallation, error) {
	if row == nil {
		return sqlc.OrganizationGithubInstallation{}, pgx.ErrNoRows
	}
	cfg := map[string]any{}
	if len(row.Config) > 0 {
		if err := json.Unmarshal(row.Config, &cfg); err != nil {
			return sqlc.OrganizationGithubInstallation{}, err
		}
	}
	id, ok := github.InstallationID(cfg)
	if !ok {
		return sqlc.OrganizationGithubInstallation{}, pgx.ErrNoRows
	}
	login, _ := cfg["account_login"].(string)
	typ, _ := cfg["account_type"].(string)
	suspended, _ := cfg["suspended"].(bool)
	return sqlc.OrganizationGithubInstallation{OrganizationID: row.OrganizationID, InstallationID: id, AccountLogin: login, AccountType: typ, Suspended: suspended}, nil
}

type firstInstallation struct {
	inst sqlc.OrganizationGithubInstallation
	err  error
}

func (f firstInstallation) FirstOrganizationGitHubInstallation(context.Context, pgtype.UUID) (sqlc.OrganizationGithubInstallation, error) {
	return f.inst, f.err
}

// The bridge for the single-installation readers (IMM-3416): the first
// installation fills the config, keys left in the stored config never speak,
// and an organization with none gets none.
func TestWithFirstGitHubInstallation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	stale := func() map[string]any {
		return map[string]any{"installation_id": float64(9), "account_login": "old", "account_type": "User", "suspended": true, "note": "keep"}
	}

	cfg := stale()
	err := withFirstGitHubInstallation(ctx, firstInstallation{inst: sqlc.OrganizationGithubInstallation{InstallationID: 42, AccountLogin: "acme", AccountType: "Organization"}}, pgtype.UUID{}, cfg)
	if id, ok := github.InstallationID(cfg); err != nil || !ok || id != 42 || cfg["account_login"] != "acme" || cfg["account_type"] != "Organization" || cfg["suspended"] != false || cfg["note"] != "keep" {
		t.Errorf("with an installation: cfg = %v, err %v", cfg, err)
	}

	cfg = stale()
	err = withFirstGitHubInstallation(ctx, firstInstallation{inst: sqlc.OrganizationGithubInstallation{InstallationID: 43, AccountLogin: "u", Suspended: true}}, pgtype.UUID{}, cfg)
	if _, has := cfg["account_type"]; err != nil || has || cfg["suspended"] != true {
		t.Errorf("no account type, suspended: cfg = %v, err %v", cfg, err)
	}

	cfg = stale()
	err = withFirstGitHubInstallation(ctx, firstInstallation{err: pgx.ErrNoRows}, pgtype.UUID{}, cfg)
	if _, ok := github.InstallationID(cfg); err != nil || ok || len(cfg) != 1 || cfg["note"] != "keep" {
		t.Errorf("no installation: cfg = %v, err %v, want only the stored settings", cfg, err)
	}

	boom := errors.New("boom")
	if err := withFirstGitHubInstallation(ctx, firstInstallation{err: boom}, pgtype.UUID{}, stale()); !errors.Is(err, boom) {
		t.Errorf("a failed read = %v, want it returned", err)
	}
}
