package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/integrations"
	"github.com/andrewmyhre/huddle/integrations/github"
)

// IMM-3419: GitHub repository links go through a chosen installation. The
// organization's installations reach the Linker, a candidate names the
// installation it was listed through, and a link stores it.
func TestGitHubLinksStoreTheirInstallation(t *testing.T) {
	t.Parallel()
	rig := newLinkRig(t)
	acme, _ := newUUID()
	other, _ := newUUID()
	foreign, _ := newUUID()
	rig.store.ghInstalls = []sqlc.OrganizationGithubInstallation{
		{ID: acme, OrganizationID: rig.orgA, InstallationID: 777, AccountLogin: "acme", AccountType: "Organization"},
		{ID: other, OrganizationID: rig.orgA, InstallationID: 888, AccountLogin: "other", AccountType: "User"},
		{ID: foreign, OrganizationID: rig.orgB, InstallationID: 999, AccountLogin: "elsewhere"},
	}
	repo := func(id, ref, account string) integrations.Resource {
		attrs := map[string]string{"visibility": "public"}
		if ref != "" {
			attrs[github.AttrInstallation], attrs[github.AttrAccount] = ref, account
		}
		return integrations.Resource{Kind: github.ResourceRepository, ID: id, Label: id, ExternalID: "1", Attrs: attrs}
	}
	gh := &linkerIntegration{fakeIntegration: &fakeIntegration{kind: integrations.KindGitHub,
		schemas: map[integrations.Level]string{integrations.LevelOrg: orgFakeSchema}},
		offered: []integrations.Resource{
			repo("acme/api", uuidString(acme), "acme"),
			repo("other/x", uuidString(other), "other"),
			repo("bare/x", "", ""),
		}}
	if err := rig.api.reg.Register(gh); err != nil {
		t.Fatal(err)
	}
	rig.install(t, rig.orgA, integrations.KindGitHub, true)

	// Candidates: the Linker is handed the organization's installations, not
	// another organization's and not the single-installation keys.
	rec := rig.do(http.MethodGet, pathOf(strings.Replace(ProjectIntegrationCandidatesPath, "{kind}", "github", 1), rig.project), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("candidates = %d %s", rec.Code, rec.Body)
	}
	ins := github.Installations(gh.seenCfg)
	if len(ins) != 2 || ins[0].Ref != uuidString(acme) || ins[0].ID != 777 || ins[1].AccountLogin != "other" {
		t.Errorf("the Linker saw installations %+v", ins)
	}
	if _, ok := gh.seenCfg.Public["installation_id"]; ok {
		t.Error("the Linker saw a single installation_id")
	}
	var cands ProjectIntegrationCandidatesOutput
	if err := json.Unmarshal(rec.Body.Bytes(), &cands.Body); err != nil {
		t.Fatal(err)
	}
	byID := map[string]ProjectIntegrationResource{}
	for _, r := range cands.Body.Resources {
		byID[r.ResourceID] = r
	}
	if in := byID["acme/api"].Installation; in == nil || in.ID != uuidString(acme) || in.AccountLogin != "acme" {
		t.Errorf("acme/api offered through %+v", in)
	}
	if in := byID["other/x"].Installation; in == nil || in.AccountLogin != "other" {
		t.Errorf("other/x offered through %+v", in)
	}

	// Linking stores the installation and answers with it, listing only the
	// installation of the repository's account.
	rec = rig.link(rig.project, "github", "repository", "acme/api")
	if rec.Code != http.StatusCreated {
		t.Fatalf("link = %d %s", rec.Code, rec.Body)
	}
	if ins := github.Installations(gh.seenCfg); len(ins) != 1 || ins[0].AccountLogin != "acme" {
		t.Errorf("Create listed through %+v, want only acme's installation", ins)
	}
	var got ProjectIntegrationLink
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Installation == nil || got.Installation.ID != uuidString(acme) || got.Installation.AccountLogin != "acme" {
		t.Errorf("link answer installation = %+v", got.Installation)
	}
	if n := len(rig.store.links); n != 1 || rig.store.links[0].GithubInstallation != acme {
		t.Fatalf("stored links = %+v", rig.store.links)
	}
	// The list names each link's installation.
	links := rig.list(t, rig.project).Body.Links
	if len(links) != 1 || links[0].Installation == nil || links[0].Installation.AccountLogin != "acme" || links[0].Installation.AccountType != "Organization" {
		t.Errorf("listed links = %+v", links)
	}

	// A GitHub resource that names no installation is never stored.
	if rec := rig.link(rig.project, "github", "repository", "bare/x"); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("a repository with no installation = %d %s", rec.Code, rec.Body)
	}
	// An installation removed between listing and storing: the link refuses.
	rig.store.ghGone = map[pgtype.UUID]bool{other: true}
	if rec := rig.link(rig.project, "github", "repository", "other/x"); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "removed while linking") {
		t.Errorf("a removed installation = %d %s", rec.Code, rec.Body)
	}
	if len(rig.store.links) != 1 {
		t.Errorf("links after the refusals = %+v", rig.store.links)
	}
	// A repository of an account the organization holds no installation of
	// is refused before GitHub is asked.
	calls := gh.candCalls
	if rec := rig.link(rig.project, "github", "repository", "nobody/x"); rec.Code != http.StatusUnprocessableEntity || gh.candCalls != calls {
		t.Errorf("an account with no installation = %d %s, %d listings", rec.Code, rec.Body, gh.candCalls-calls)
	}
	// Another kind stores no installation.
	if rec := rig.link(rig.project, "slack", "channel", "C1"); rec.Code != http.StatusCreated {
		t.Fatalf("slack link = %d %s", rec.Code, rec.Body)
	}
	for _, l := range rig.store.links {
		if l.ResourceKind == "channel" && l.GithubInstallation != (pgtype.UUID{}) {
			t.Errorf("a slack link stored an installation: %+v", l)
		}
	}
}

// Only the github_installation foreign key reads as an installation removed
// while linking; another foreign key stays a store failure.
func TestGitHubInstallationGoneIsThatConstraintOnly(t *testing.T) {
	t.Parallel()
	if !isGitHubInstallationGone(&pgconn.PgError{Code: "23503", ConstraintName: linkGitHubInstallationFKey}) {
		t.Error("the installation foreign key was not recognised")
	}
	for _, e := range []error{&pgconn.PgError{Code: "23503", ConstraintName: "project_integration_links_project_id_fkey"}, &pgconn.PgError{Code: "23505", ConstraintName: linkGitHubInstallationFKey}, nil} {
		if isGitHubInstallationGone(e) {
			t.Errorf("%v read as the installation removed", e)
		}
	}
}
