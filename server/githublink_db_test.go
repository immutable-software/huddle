package server

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

// Linking an organization to an existing installation (IMM-3417) over the
// real test Postgres and the fake GitHub of githubinstall_db_test.go. Never
// the real GitHub API.

// startLink issues a link state for user in org and returns it, checking the
// authorize URL on the way.
func (r *ghInstallRig) startLink(org, user string) string {
	r.t.Helper()
	out, err := r.api.Link(r.ctx(org, user), &GitHubLinkInput{OrgID: uuidString(r.orgs[org])})
	if err != nil {
		r.t.Fatalf("start link: %v", err)
	}
	u, err := url.Parse(out.Body.URL)
	if err != nil || "http://"+u.Host != r.gh.srv.URL || u.Path != "/login/oauth/authorize" || out.Body.ExpiresAt == nil || out.Body.Installation != nil {
		r.t.Fatalf("authorize url = %q (%v), body %+v", out.Body.URL, err, out.Body)
	}
	q := u.Query()
	// No redirect_uri: GitHub uses the App's registered callback URL.
	if _, sent := q["redirect_uri"]; q.Get("client_id") != "Iv1.client" || sent || q.Get("state") == "" {
		r.t.Fatalf("authorize query = %v", q)
	}
	if !out.Body.ExpiresAt.Equal(r.now.Add(GitHubInstallStateTTL)) {
		r.t.Errorf("expires_at = %v", out.Body.ExpiresAt)
	}
	return q.Get("state")
}

// linkCallback is GitHub's OAuth redirect to the Setup URL: code and state,
// and no installation_id.
func (r *ghInstallRig) linkCallback(user, state string) (string, error) {
	r.t.Helper()
	return r.setup(user, state, "", "")
}

// choose POSTs installation_id as user in org.
func (r *ghInstallRig) choose(org, user string, id int64) (*GitHubLinkOutput, error) {
	in := &GitHubLinkInput{OrgID: uuidString(r.orgs[org]), Body: &GitHubLinkChoice{InstallationID: id}}
	return r.api.Link(r.ctx(org, user), in)
}

// candidateIDs lists user's candidates in org, sorted.
func (r *ghInstallRig) candidateIDs(org, user string) []int64 {
	r.t.Helper()
	out, err := r.api.LinkCandidates(r.ctx(org, user), &GitHubLinkCandidatesInput{OrgID: uuidString(r.orgs[org])})
	if err != nil {
		r.t.Fatalf("candidates: %v", err)
	}
	var ids []int64
	for _, c := range out.Body.Candidates {
		ids = append(ids, c.InstallationID)
	}
	slices.Sort(ids)
	if (len(ids) == 0) != (out.Body.ExpiresAt == nil) {
		r.t.Errorf("expires_at = %v with %d candidates", out.Body.ExpiresAt, len(ids))
	}
	return ids
}

func (r *ghInstallRig) boundIDs(org string) []int64 {
	var ids []int64
	for _, i := range r.installations(org) {
		ids = append(ids, i.InstallationID)
	}
	slices.Sort(ids)
	return ids
}

func TestGitHubLinkOneCandidateBinds(t *testing.T) {
	t.Parallel()
	r := newGHInstallRig(t)
	r.gh.known[4242] = fakeInstallation{login: "acme-co", typ: "Organization"}
	// Another organization already holds it: linking shares it.
	if code, err := r.setup(adminA, r.start("inst-b", adminA), "4242", "install"); err != nil || code != GitHubInstalled {
		t.Fatalf("install in inst-b = %q, %v", code, err)
	}
	r.gh.calls, r.gh.auth = nil, nil
	state := r.startLink("inst-a", adminA)
	code, err := r.linkCallback(adminA, state)
	if err != nil || code != GitHubLinked {
		t.Fatalf("link = %q, %v", code, err)
	}
	got := r.installations("inst-a")
	if len(got) != 1 || got[0].InstallationID != 4242 || got[0].AccountLogin != "acme-co" || got[0].AccountType != "Organization" || got[0].CreatedBy != adminA {
		t.Errorf("installations = %+v", got)
	}
	if ids := r.boundIDs("inst-b"); !slices.Equal(ids, []int64{4242}) {
		t.Errorf("inst-b lost its installation: %v", ids)
	}
	if n := r.count(`SELECT count(*) FROM organization_audit_events WHERE organization_id = $1 AND kind = 'integration' AND action = 'set' AND subject = 'github'`, r.orgs["inst-a"]); n != 1 {
		t.Errorf("%d audit rows, want 1", n)
	}
	wantCalls := []string{"POST /login/oauth/access_token", "GET /user/installations", "GET /app/installations/4242"}
	if strings.Join(r.gh.calls, ",") != strings.Join(wantCalls, ",") {
		t.Errorf("github saw %v, want %v", r.gh.calls, wantCalls)
	}
	// Nothing is left to choose, and no token was stored anywhere.
	if ids := r.candidateIDs("inst-a", adminA); len(ids) != 0 {
		t.Errorf("candidates after a single bind = %v", ids)
	}
	if n := r.count(`SELECT count(*) FROM integration_install_states WHERE candidates::text LIKE '%' || $1 || '%'`, fakeUserToken); n != 0 {
		t.Error("the user token was stored")
	}
}

func TestGitHubLinkSeveralRedirectToChoose(t *testing.T) {
	t.Parallel()
	r := newGHInstallRig(t)
	r.gh.known[1] = fakeInstallation{login: "andrew", typ: "User"}
	r.gh.known[2] = fakeInstallation{login: "acme-co", typ: "Organization"}
	state := r.startLink("inst-a", adminA)
	code, err := r.linkCallback(adminA, state)
	if err != nil || code != GitHubChoose {
		t.Fatalf("link = %q, %v", code, err)
	}
	if ids := r.boundIDs("inst-a"); len(ids) != 0 {
		t.Fatalf("several candidates bound %v before a choice", ids)
	}
	if ids := r.candidateIDs("inst-a", adminA); !slices.Equal(ids, []int64{1, 2}) {
		t.Fatalf("candidates = %v, want [1 2]", ids)
	}
	// The stored candidates carry what GitHub said, never the token.
	if n := r.count(`SELECT count(*) FROM integration_install_states WHERE candidates @> '[{"id":2,"login":"acme-co","type":"Organization"}]'::jsonb AND candidates::text NOT LIKE '%ghu_%'`); n != 1 {
		t.Errorf("stored candidate rows = %d, want 1", n)
	}
	// Only the person who linked sees them.
	if ids := r.candidateIDs("inst-a", adminB); len(ids) != 0 {
		t.Errorf("another admin sees candidates %v", ids)
	}
	out, err := r.choose("inst-a", adminA, 2)
	if err != nil || out.Body.Installation == nil || out.Body.Installation.InstallationID != 2 || out.Body.Installation.AccountLogin != "acme-co" || out.Body.URL != "" {
		t.Fatalf("choose = %+v, %v", out, err)
	}
	if ids := r.boundIDs("inst-a"); !slices.Equal(ids, []int64{2}) {
		t.Errorf("bound = %v, want [2]", ids)
	}
	// A choice works once.
	if ids := r.candidateIDs("inst-a", adminA); len(ids) != 0 {
		t.Errorf("candidates after the choice = %v", ids)
	}
	_, err = r.choose("inst-a", adminA, 1)
	wantError(t, err, http.StatusForbidden, "a second choice")
}

func TestGitHubLinkChoiceOutsideTheListIsForbidden(t *testing.T) {
	t.Parallel()
	r := newGHInstallRig(t)
	r.gh.known[1] = fakeInstallation{login: "a", typ: "User"}
	r.gh.known[2] = fakeInstallation{login: "b", typ: "User"}
	r.gh.known[3] = fakeInstallation{login: "c", typ: "User"}
	r.gh.hidden[3] = true // the App can read it, the person cannot
	r.gh.known[4] = fakeInstallation{login: "d", typ: "User"}
	r.gh.appOf[4] = 99 // another App's installation the person can see
	if code, err := r.linkCallback(adminA, r.startLink("inst-a", adminA)); err != nil || code != GitHubChoose {
		t.Fatalf("link = %q, %v", code, err)
	}
	if ids := r.candidateIDs("inst-a", adminA); !slices.Equal(ids, []int64{1, 2}) {
		t.Fatalf("candidates = %v, want [1 2] (another App's is dropped)", ids)
	}
	for name, id := range map[string]int64{"not the person's": 3, "another App's": 4, "unknown": 999} {
		_, err := r.choose("inst-a", adminA, id)
		wantError(t, err, http.StatusForbidden, name)
	}
	// Candidates belong to the person and the organization they linked.
	_, err := r.choose("inst-a", adminB, 1)
	wantError(t, err, http.StatusForbidden, "another admin")
	_, err = r.choose("inst-b", adminA, 1)
	wantError(t, err, http.StatusForbidden, "another organization")
	if ids := append(r.boundIDs("inst-a"), r.boundIDs("inst-b")...); len(ids) != 0 {
		t.Errorf("a refused choice bound %v", ids)
	}
	// The refusals did not burn the list.
	if _, err := r.choose("inst-a", adminA, 1); err != nil {
		t.Errorf("a stored candidate after refusals: %v", err)
	}
	// Expired candidates are not choosable.
	if code, err := r.linkCallback(adminA, r.startLink("inst-b", adminA)); err != nil || code != GitHubChoose {
		t.Fatalf("link inst-b = %q, %v", code, err)
	}
	r.now = r.now.Add(GitHubInstallStateTTL + time.Second)
	_, err = r.choose("inst-b", adminA, 1)
	wantError(t, err, http.StatusForbidden, "expired candidates")
	if ids := r.candidateIDs("inst-b", adminA); len(ids) != 0 {
		t.Errorf("expired candidates listed: %v", ids)
	}
}

func TestGitHubLinkNoInstallations(t *testing.T) {
	t.Parallel()
	r := newGHInstallRig(t)
	if code, err := r.linkCallback(adminA, r.startLink("inst-a", adminA)); err != nil || code != GitHubNoInstallations {
		t.Errorf("no installations = %q, %v", code, err)
	}
	// Only another App's installation is the same: it is never this App's.
	r.gh.known[5] = fakeInstallation{login: "x", typ: "User"}
	r.gh.appOf[5] = 99
	if code, err := r.linkCallback(adminA, r.startLink("inst-a", adminA)); err != nil || code != GitHubNoInstallations {
		t.Errorf("another App's installation = %q, %v", code, err)
	}
	if ids := r.boundIDs("inst-a"); len(ids) != 0 {
		t.Errorf("bound %v", ids)
	}
}

// The callback branches on the purpose stored with the state, never on what
// GitHub's redirect carries: a link ignores an installation_id in the URL,
// and an install without one is not a link.
func TestGitHubLinkNeverTrustsTheURL(t *testing.T) {
	t.Parallel()
	r := newGHInstallRig(t)
	r.gh.known[1] = fakeInstallation{login: "mine", typ: "User"}
	r.gh.known[7] = fakeInstallation{login: "someone-else", typ: "Organization"}
	r.gh.hidden[7] = true
	code, err := r.setup(adminA, r.startLink("inst-a", adminA), "7", "install")
	if err != nil || code != GitHubLinked {
		t.Fatalf("link with a forged installation_id = %q, %v", code, err)
	}
	if ids := r.boundIDs("inst-a"); !slices.Equal(ids, []int64{1}) {
		t.Errorf("bound = %v, want only [1]", ids)
	}
	// An install state with no installation_id is still an install.
	code, err = r.setup(adminA, r.start("inst-b", adminA), "", "")
	if err != nil || code != GitHubBadInstallation {
		t.Errorf("install without an id = %q, %v, want %q", code, err, GitHubBadInstallation)
	}
	if ids := r.boundIDs("inst-b"); len(ids) != 0 {
		t.Errorf("an install without an id bound %v", ids)
	}
}

func TestGitHubLinkStateIsOneTime(t *testing.T) {
	t.Parallel()
	r := newGHInstallRig(t)
	r.gh.known[1] = fakeInstallation{login: "x", typ: "User"}
	state := r.startLink("inst-a", adminA)
	r.now = r.now.Add(GitHubInstallStateTTL + time.Second)
	_, err := r.linkCallback(adminA, state)
	wantError(t, err, http.StatusBadRequest, "expired")
	if r.gh.requests() != 0 {
		t.Error("an expired link state reached GitHub")
	}
	state = r.startLink("inst-a", adminA)
	if code, err := r.linkCallback(adminA, state); err != nil || code != GitHubLinked {
		t.Fatalf("first use = %q, %v", code, err)
	}
	_, err = r.linkCallback(adminA, state)
	wantError(t, err, http.StatusBadRequest, "replayed")
	_, err = r.linkCallback(adminA, "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA")
	wantError(t, err, http.StatusBadRequest, "forged")
}

func TestGitHubLinkNonAdmin(t *testing.T) {
	t.Parallel()
	r := newGHInstallRig(t)
	r.gh.known[1] = fakeInstallation{login: "x", typ: "User"}
	_, err := r.linkCallback(other, r.startLink("inst-a", other))
	wantError(t, err, http.StatusForbidden, "non-admin")
	state := r.startLink("inst-a", adminA)
	r.admins.mu.Lock()
	r.admins.in[adminA] = false
	r.admins.mu.Unlock()
	_, err = r.linkCallback(adminA, state)
	wantError(t, err, http.StatusForbidden, "demoted")
	if ids := r.boundIDs("inst-a"); len(ids) != 0 || r.gh.requests() != 0 {
		t.Errorf("a non-admin bound %v or reached GitHub", ids)
	}
}

func TestGitHubLinkDeclinedOrRefusedCode(t *testing.T) {
	t.Parallel()
	r := newGHInstallRig(t)
	r.gh.known[1] = fakeInstallation{login: "x", typ: "User"}
	// Declining on GitHub's authorize page comes back with error=access_denied
	// and no code.
	got, err := r.setupWithCode(adminA, r.startLink("inst-a", adminA), "", "", "")
	if err != nil || got != GitHubLinkDeclined {
		t.Errorf("declined = %q, %v, want %q", got, err, GitHubLinkDeclined)
	}
	if r.gh.requests() != 0 {
		t.Error("a declined link reached GitHub")
	}
	// A code GitHub refuses is not the person's to use.
	got, err = r.setupWithCode(adminA, r.startLink("inst-a", adminA), "", "", "bad")
	if err != nil || got != GitHubNotYours {
		t.Errorf("bad code = %q, %v, want %q", got, err, GitHubNotYours)
	}
	// An install state with no code keeps the install flow's answer.
	r.gh.calls = nil
	got, err = r.setupWithCode(adminA, r.start("inst-a", adminA), "1", "install", "")
	if err != nil || got != GitHubNotYours {
		t.Errorf("install without a code = %q, %v, want %q", got, err, GitHubNotYours)
	}
	if ids := r.boundIDs("inst-a"); len(ids) != 0 {
		t.Errorf("bound %v", ids)
	}
}

// Of two concurrent choices of stored candidates, only one binds: the list is
// claimed in one statement before the bind.
func TestGitHubLinkConcurrentChoicesBindOnce(t *testing.T) {
	t.Parallel()
	r := newGHInstallRig(t)
	r.gh.known[1] = fakeInstallation{login: "a", typ: "User"}
	r.gh.known[2] = fakeInstallation{login: "b", typ: "Organization"}
	if code, err := r.linkCallback(adminA, r.startLink("inst-a", adminA)); err != nil || code != GitHubChoose {
		t.Fatalf("link = %q, %v", code, err)
	}
	const n = 6
	errs := make(chan error, n)
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		id := int64(1 + i%2)
		go func() {
			<-start
			_, err := r.choose("inst-a", adminA, id)
			errs <- err
		}()
	}
	close(start)
	ok := 0
	for i := 0; i < n; i++ {
		if err := <-errs; err == nil {
			ok++
		} else {
			wantError(t, err, http.StatusForbidden, "a losing choice")
		}
	}
	if ok != 1 {
		t.Errorf("%d choices succeeded, want 1", ok)
	}
	if ids := r.boundIDs("inst-a"); len(ids) != 1 {
		t.Errorf("bound = %v, want one installation", ids)
	}
	if n := r.count(`SELECT count(*) FROM organization_audit_events WHERE organization_id = $1 AND kind = 'integration' AND subject = 'github'`, r.orgs["inst-a"]); n != 1 {
		t.Errorf("%d audit rows, want 1", n)
	}
}

// A choice GitHub then refuses (suspended) binds nothing and puts the list
// back, so the person can pick another while it lasts.
func TestGitHubLinkFailedChoiceKeepsTheList(t *testing.T) {
	t.Parallel()
	r := newGHInstallRig(t)
	r.gh.known[1] = fakeInstallation{login: "a", typ: "User", suspended: true}
	r.gh.known[2] = fakeInstallation{login: "b", typ: "User"}
	if code, err := r.linkCallback(adminA, r.startLink("inst-a", adminA)); err != nil || code != GitHubChoose {
		t.Fatalf("link = %q, %v", code, err)
	}
	_, err := r.choose("inst-a", adminA, 1)
	wantError(t, err, http.StatusConflict, "suspended")
	if ids := r.candidateIDs("inst-a", adminA); !slices.Equal(ids, []int64{1, 2}) {
		t.Errorf("candidates after a failed choice = %v, want [1 2]", ids)
	}
	if _, err := r.choose("inst-a", adminA, 2); err != nil {
		t.Errorf("the other candidate: %v", err)
	}
	if ids := r.boundIDs("inst-a"); !slices.Equal(ids, []int64{2}) {
		t.Errorf("bound = %v, want [2]", ids)
	}
}
