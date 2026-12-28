package server

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/secretbox"
)

// The launch half of organization secrets (IMM-3573): a launch receives the
// project's organization's secrets merged with the project's own, the
// project's value winning on a name, and never another organization's.

const (
	orgOnlyValue  = "org-only-value-0123456789"
	orgLoserValue = "org-loser-value-0123456789"
	projectValue  = "project-winner-value-0123456789"
)

type orgLaunchRig struct {
	api      *ProjectSecretAPI
	projects *memSecretStore
	orgs     *memOrgSecretStore
	box      *secretbox.Box
	orgA     pgtype.UUID
	orgB     pgtype.UUID
	projA    pgtype.UUID // in orgA
	projB    pgtype.UUID // in orgB
}

func newOrgLaunchRig(t *testing.T) *orgLaunchRig {
	t.Helper()
	r := &orgLaunchRig{
		projects: &memSecretStore{projects: map[pgtype.UUID]sqlc.Project{}},
		orgs:     &memOrgSecretStore{orgs: map[pgtype.UUID]bool{}},
		box:      testBox(t),
	}
	for _, p := range []*pgtype.UUID{&r.orgA, &r.orgB, &r.projA, &r.projB} {
		id, err := newUUID()
		if err != nil {
			t.Fatal(err)
		}
		*p = id
	}
	r.projects.projects[r.projA] = sqlc.Project{ID: r.projA, OrganizationID: r.orgA}
	r.projects.projects[r.projB] = sqlc.Project{ID: r.projB, OrganizationID: r.orgB}
	orgs := &OrganizationSecretAPI{store: r.orgs, box: r.box, log: zap.NewNop()}
	r.api = &ProjectSecretAPI{store: r.projects, orgOpen: orgs.OpenValues, orgOpenOne: orgs.OpenValue, box: r.box}
	return r
}

func (r *orgLaunchRig) orgSecret(t *testing.T, org pgtype.UUID, name, value string) {
	t.Helper()
	id, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	ct, err := r.box.Seal([]byte(value), orgSecretAAD(id, org, name))
	if err != nil {
		t.Fatal(err)
	}
	r.orgs.mu.Lock()
	r.orgs.rows = append(r.orgs.rows, memOrgSecretRow{id: id, org: org, name: name, ciphertext: ct})
	r.orgs.mu.Unlock()
}

func (r *orgLaunchRig) projectSecret(t *testing.T, project pgtype.UUID, name, value string) {
	t.Helper()
	id, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	ct, err := r.box.Seal([]byte(value), secretAAD(id, project, name))
	if err != nil {
		t.Fatal(err)
	}
	r.projects.mu.Lock()
	r.projects.rows = append(r.projects.rows, memSecretRow{id: id, project: project, name: name, ciphertext: ct})
	r.projects.mu.Unlock()
}

// TestLaunchEnvMergesOrganizationSecrets: an org secret reaches a project
// of its organization, a project secret of the same name wins, and a
// project in another organization receives none of it.
func TestLaunchEnvMergesOrganizationSecrets(t *testing.T) {
	t.Parallel()
	r := newOrgLaunchRig(t)
	r.orgSecret(t, r.orgA, "ORG_ONLY", orgOnlyValue)
	r.orgSecret(t, r.orgA, "CLASH", orgLoserValue)
	r.projectSecret(t, r.projA, "CLASH", projectValue)
	r.projectSecret(t, r.projA, "PROJ_ONLY", "proj-only-value-0123456789")
	r.orgSecret(t, r.orgB, "OTHER_ORG", "other-org-value-0123456789")

	env, err := r.api.LaunchEnv(context.Background(), r.projA)
	if err != nil {
		t.Fatal(err)
	}
	if env["ORG_ONLY"] != orgOnlyValue {
		t.Error("the org secret did not reach the project")
	}
	if env["CLASH"] != projectValue {
		t.Errorf("CLASH = the org's value %v, want the project's", env["CLASH"] == orgLoserValue)
	}
	if env["PROJ_ONLY"] == "" || len(env) != 3 {
		t.Errorf("env names = %v, want ORG_ONLY, CLASH, PROJ_ONLY", keysOf(env))
	}
	if _, ok := env["OTHER_ORG"]; ok {
		t.Error("another organization's secret reached the project")
	}

	// The project in the other organization gets only its own org's.
	envB, err := r.api.LaunchEnv(context.Background(), r.projB)
	if err != nil {
		t.Fatal(err)
	}
	if len(envB) != 1 || envB["OTHER_ORG"] == "" {
		t.Errorf("project B env names = %v, want only OTHER_ORG", keysOf(envB))
	}
}

// TestLaunchEnvOrganizationSecretOnly: a project with no secrets of its own
// still gets the organization's.
func TestLaunchEnvOrganizationSecretOnly(t *testing.T) {
	t.Parallel()
	r := newOrgLaunchRig(t)
	r.orgSecret(t, r.orgA, "ORG_ONLY", orgOnlyValue)
	env, err := r.api.LaunchEnv(context.Background(), r.projA)
	if err != nil || env["ORG_ONLY"] != orgOnlyValue {
		t.Fatalf("env = %v, %v", keysOf(env), err)
	}
}

// TestLaunchEnvOrganizationSecretUnopenable: an org secret sealed for
// another row does not open, so the launch is refused, naming the secret
// and never the value.
func TestLaunchEnvOrganizationSecretUnopenable(t *testing.T) {
	t.Parallel()
	r := newOrgLaunchRig(t)
	r.orgSecret(t, r.orgA, "ORG_ONLY", orgOnlyValue)
	r.orgSecret(t, r.orgB, "OTHER", orgLoserValue)
	r.orgs.mu.Lock()
	r.orgs.rows[0].ciphertext = r.orgs.rows[1].ciphertext
	r.orgs.mu.Unlock()
	_, err := r.api.LaunchEnv(context.Background(), r.projA)
	var bad errSecretUnopenable
	if !errors.As(err, &bad) || !bad.org || bad.name != "ORG_ONLY" {
		t.Fatalf("err = %v, want errSecretUnopenable for the org's ORG_ONLY", err)
	}
	if strings.Contains(err.Error(), orgOnlyValue) || strings.Contains(err.Error(), orgLoserValue) {
		t.Error("the error quotes a value")
	}
}

// TestSessionLaunchGetsOrganizationSecrets: a created session receives the
// merged set in its env, HUDDLE_SECRET_NAMES names exactly the delivered
// ones, and no value is served, stored or logged. A resume gets it too.
func TestSessionLaunchGetsOrganizationSecrets(t *testing.T) {
	t.Parallel()
	rig := newConvAPIRig(t, nil)
	r := newOrgLaunchRig(t)
	var project pgtype.UUID
	if err := project.Scan(rig.project); err != nil {
		t.Fatal(err)
	}
	r.projects.projects[project] = sqlc.Project{ID: project, OrganizationID: r.orgA}
	r.orgSecret(t, r.orgA, "ORG_ONLY", orgOnlyValue)
	r.orgSecret(t, r.orgA, "CLASH", orgLoserValue)
	r.projectSecret(t, project, "CLASH", projectValue)
	rig.api.WithProjectSecrets(r.api.LaunchEnv)
	t.Cleanup(func() {
		rig.bodiesMu.Lock()
		all := strings.Join(rig.bodies, "\n")
		rig.bodiesMu.Unlock()
		for _, v := range []string{orgOnlyValue, orgLoserValue, projectValue} {
			for where, text := range map[string]string{"served": all, "stored": rig.db.everything(), "logged": rig.logs.String()} {
				if strings.Contains(text, v) {
					t.Errorf("a secret value was %s", where)
				}
			}
		}
	})

	c := rig.create(t, "hello")
	rig.waitTurns(t, c.ID, 1)
	sessions := rig.launcher.all()
	if len(sessions) != 1 {
		t.Fatalf("launched %d harnesses", len(sessions))
	}
	env := sessions[0].spec.Env
	if env["ORG_ONLY"] != orgOnlyValue || env["CLASH"] != projectValue {
		t.Errorf("launch env: ORG_ONLY ok %v, CLASH is the project's %v", env["ORG_ONLY"] == orgOnlyValue, env["CLASH"] == projectValue)
	}
	if got := env[ProjectSecretNamesEnv]; got != "CLASH,ORG_ONLY" {
		t.Errorf("%s = %q, want CLASH,ORG_ONLY", ProjectSecretNamesEnv, got)
	}
}

// TestOpenSecretResolvesOrganizationSecrets (IMM-3598): an MCP header naming
// a secret resolves against the same merged set as a launch: an org-only
// name opens the organization's value, the project's wins a name, and
// another organization's secret never resolves. An org secret that does not
// open is an error naming the secret, never its value.
func TestOpenSecretResolvesOrganizationSecrets(t *testing.T) {
	t.Parallel()
	r := newOrgLaunchRig(t)
	r.orgSecret(t, r.orgA, "ORG_ONLY", orgOnlyValue)
	r.orgSecret(t, r.orgA, "CLASH", orgLoserValue)
	r.projectSecret(t, r.projA, "CLASH", projectValue)
	r.orgSecret(t, r.orgB, "OTHER_ORG", "other-org-value-0123456789")
	ctx := context.Background()
	for name, want := range map[string]string{"ORG_ONLY": orgOnlyValue, "CLASH": projectValue} {
		if v, ok, err := r.api.OpenSecret(ctx, r.projA, name); err != nil || !ok || v != want {
			t.Errorf("%s: ok %v err %v, right value %v", name, ok, err, v == want)
		}
	}
	if _, ok, err := r.api.OpenSecret(ctx, r.projA, "OTHER_ORG"); ok || err != nil {
		t.Errorf("another organization's secret: ok %v err %v", ok, err)
	}
	if _, ok, err := r.api.OpenSecret(ctx, r.projA, "NO_SUCH"); ok || err != nil {
		t.Errorf("a missing name: ok %v err %v", ok, err)
	}
	// Without the organization opener, only the project's own resolve.
	own := &ProjectSecretAPI{store: r.projects, box: r.box}
	if _, ok, _ := own.OpenSecret(ctx, r.projA, "ORG_ONLY"); ok {
		t.Error("an org secret resolved with no organization opener")
	}
	// A ciphertext that does not open names the secret, not the value.
	r.orgs.mu.Lock()
	for i := range r.orgs.rows {
		if r.orgs.rows[i].name == "ORG_ONLY" {
			r.orgs.rows[i].ciphertext = []byte("garbage-ciphertext-0123456789-abcdef")
		}
	}
	r.orgs.mu.Unlock()
	_, _, err := r.api.OpenSecret(ctx, r.projA, "ORG_ONLY")
	if err == nil || !strings.Contains(err.Error(), "ORG_ONLY") || strings.Contains(err.Error(), orgOnlyValue) {
		t.Errorf("an unopenable org secret: %v", err)
	}
	var unopen errSecretUnopenable
	if !errors.As(err, &unopen) || !unopen.org {
		t.Errorf("error type = %T", err)
	}
}
