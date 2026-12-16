package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/andrewmyhre/huddle/integrations"
)

// linkGitHub is GitHub for the link calls: installation 777 holds acme/api
// (id 11, default main) and acme/web (id 12, private, default trunk), and 888
// holds other/x.
type linkGitHub struct {
	srv *httptest.Server
	mu  sync.Mutex
	// extra repositories of installation 777, to exercise paging.
	extra int
	// classic is "protected", "none" or "forbidden"; rules is the count the
	// rules endpoint returns; adminDenied makes a token with administration a 422.
	classic     string
	rules       int
	adminDenied bool
	// failList is an installation whose repository listing answers 500.
	failList   string
	calls      []string
	mintBodies []string
	auth       []string
}

func newLinkGitHub(t *testing.T) *linkGitHub {
	f := &linkGitHub{classic: "none"}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.calls = append(f.calls, r.Method+" "+r.URL.RequestURI())
		f.auth = append(f.auth, r.Header.Get("Authorization"))
		inst := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer tok-")
		repos := map[string][]string{
			"777": {`{"id":11,"full_name":"Acme/API","private":false,"default_branch":"main"}`, `{"id":12,"full_name":"Acme/Web","private":true,"default_branch":"trunk"}`},
			"888": {`{"id":21,"full_name":"other/x","private":false,"default_branch":"main"}`},
		}
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/access_tokens"):
			var b strings.Builder
			buf := make([]byte, 2048)
			for {
				n, err := r.Body.Read(buf)
				b.Write(buf[:n])
				if err != nil {
					break
				}
			}
			f.mintBodies = append(f.mintBodies, b.String())
			id := strings.Split(r.URL.Path, "/")[3]
			var body struct {
				Repositories []string          `json:"repositories"`
				Permissions  map[string]string `json:"permissions"`
			}
			_ = json.Unmarshal([]byte(b.String()), &body)
			if _, admin := body.Permissions["administration"]; admin && f.adminDenied {
				w.WriteHeader(http.StatusUnprocessableEntity)
				fmt.Fprint(w, `{"message":"permission not granted"}`)
				return
			}
			for _, n := range body.Repositories {
				held := false
				for _, rj := range repos[id] {
					held = held || strings.Contains(strings.ToLower(rj), "/"+strings.ToLower(n)+`"`)
				}
				if !held {
					w.WriteHeader(http.StatusUnprocessableEntity)
					fmt.Fprint(w, `{"message":"not accessible"}`)
					return
				}
			}
			w.WriteHeader(http.StatusCreated)
			fmt.Fprintf(w, `{"token":"tok-%s","expires_at":"2030-01-01T00:00:00Z"}`, id)
		case r.URL.Path == "/installation/repositories" && f.failList != "" && inst == f.failList:
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, `{"message":"boom"}`)
		case r.URL.Path == "/installation/repositories":
			all := append([]string{}, repos[inst]...)
			if inst == "777" {
				for i := 0; i < f.extra; i++ {
					all = append(all, fmt.Sprintf(`{"id":%d,"full_name":"Acme/extra%d","default_branch":"main"}`, 1000+i, i))
				}
			}
			page := 1
			fmt.Sscanf(r.URL.Query().Get("page"), "%d", &page)
			lo, hi := (page-1)*100, page*100
			if lo > len(all) {
				lo = len(all)
			}
			if hi > len(all) {
				hi = len(all)
			}
			fmt.Fprintf(w, `{"total_count":%d,"repositories":[%s]}`, len(all), strings.Join(all[lo:hi], ","))
		case r.URL.Path == "/repos/acme/api":
			// Public: any token reads it, as on GitHub. Only the narrowed
			// token request keeps another installation out.
			fmt.Fprint(w, repos["777"][0])
		case r.URL.Path == "/repos/acme/web" && inst == "777":
			fmt.Fprint(w, repos["777"][1])
		case r.URL.Path == "/repos/other/x" && inst == "888":
			fmt.Fprint(w, repos["888"][0])
		case strings.HasSuffix(r.URL.Path, "/protection"):
			switch f.classic {
			case "protected":
				fmt.Fprint(w, `{"url":"x"}`)
			case "forbidden":
				w.WriteHeader(http.StatusForbidden)
				fmt.Fprint(w, `{"message":"Resource not accessible by integration"}`)
			default:
				w.WriteHeader(http.StatusNotFound)
				fmt.Fprint(w, `{"message":"Branch not protected"}`)
			}
		case strings.Contains(r.URL.Path, "/rules/branches/"):
			fmt.Fprintf(w, `[%s]`, strings.TrimSuffix(strings.Repeat(`{"type":"pull_request"},`, f.rules), ","))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func linker(t *testing.T, f *linkGitHub) (*GitHub, integrations.Host) {
	g := New()
	cfg := globalCfg(t, f.srv.URL)
	g.SetGlobal(func() (integrations.Config, bool) { return cfg, true })
	return g, host{f.srv.Client()}
}

// orgCfg is an organization holding one installation, whose ref is
// "ref-<inst>". It also carries the single-installation keys the session
// token still reads (until IMM-3420).
func orgCfg(inst int, login string, suspended bool) integrations.Config {
	cfg := orgCfgOf(OrgInstallation{Ref: fmt.Sprintf("ref-%d", inst), ID: int64(inst), AccountLogin: login, Suspended: suspended})
	cfg.Public["installation_id"], cfg.Public["account_login"], cfg.Public["suspended"] = float64(inst), login, suspended
	return cfg
}

func orgCfgOf(ins ...OrgInstallation) integrations.Config {
	return integrations.Config{Public: map[string]any{ConfigInstallations: ins}}
}

// repo is a repository resource listed through the installation ref.
func repo(id, ext, ref string) integrations.Resource {
	return integrations.Resource{Kind: "repository", ID: id, ExternalID: ext, Attrs: map[string]string{AttrInstallation: ref, "default_branch": "main"}}
}

func TestCandidatesAreTheInstallationsRepositories(t *testing.T) {
	f := newLinkGitHub(t)
	f.extra = 130 // 132 in all: two pages
	g, h := linker(t, f)
	rs, err := g.Candidates(context.Background(), h, orgCfg(777, "acme", false), "u")
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 132 {
		t.Fatalf("%d candidates, want 132 over two pages", len(rs))
	}
	api := rs[0]
	if api.Kind != "repository" || api.ID != "acme/api" || api.Label != "Acme/API" || api.ExternalID != "11" ||
		api.Attrs["visibility"] != "public" || api.Attrs["default_branch"] != "main" ||
		api.Attrs[AttrInstallation] != "ref-777" || api.Attrs[AttrAccount] != "acme" {
		t.Errorf("first candidate = %+v", api)
	}
	if web := rs[1]; web.Attrs["visibility"] != "private" || web.Attrs["default_branch"] != "trunk" {
		t.Errorf("second candidate = %+v", web)
	}
	for _, r := range rs {
		if strings.Contains(r.ID, "other") {
			t.Errorf("another installation's repository offered: %+v", r)
		}
	}
	// The listing token was narrowed to metadata:read and nothing else.
	if len(f.mintBodies) != 1 || !strings.Contains(f.mintBodies[0], `"metadata":"read"`) || strings.Contains(f.mintBodies[0], "contents") {
		t.Errorf("token request = %v", f.mintBodies)
	}
	// Every call went through the host's client to the fake, and none leaked
	// the token into a path.
	for _, c := range f.calls {
		if strings.Contains(c, "tok-") {
			t.Errorf("a token reached a URL: %s", c)
		}
	}
}

// IMM-3419: an organization holding two installations is offered the
// repositories of both, each labelled with its installation and account; a
// suspended one is left out.
func TestCandidatesSpanEveryInstallation(t *testing.T) {
	f := newLinkGitHub(t)
	g, h := linker(t, f)
	ctx := context.Background()
	acme := OrgInstallation{Ref: "ref-777", ID: 777, AccountLogin: "acme", AccountType: "Organization"}
	other := OrgInstallation{Ref: "ref-888", ID: 888, AccountLogin: "other", AccountType: "User"}
	rs, err := g.Candidates(ctx, h, orgCfgOf(acme, other), "u")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range rs {
		got[r.ID] = r.Attrs[AttrInstallation] + " " + r.Attrs[AttrAccount] + " " + r.Attrs[AttrAccountType]
	}
	want := map[string]string{"acme/api": "ref-777 acme Organization", "acme/web": "ref-777 acme Organization", "other/x": "ref-888 other User"}
	if len(got) != len(want) {
		t.Fatalf("candidates = %v, want %v", got, want)
	}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("%s labelled %q, want %q", id, got[id], w)
		}
	}
	// Through JSON, as a stored config would be.
	b, _ := json.Marshal(map[string]any{ConfigInstallations: []OrgInstallation{acme, other}})
	var pub map[string]any
	_ = json.Unmarshal(b, &pub)
	if in, ok := InstallationByRef(integrations.Config{Public: pub}, "ref-888"); !ok || in.ID != 888 || in.AccountLogin != "other" {
		t.Errorf("InstallationByRef through JSON = %+v, %v", in, ok)
	}
	// A suspended installation is left out; the other still lists.
	other.Suspended = true
	rs, err = g.Candidates(ctx, h, orgCfgOf(acme, other), "u")
	if err != nil || len(rs) != 2 {
		t.Fatalf("with 888 suspended: %d candidates, %v; want acme's 2", len(rs), err)
	}
	for _, r := range rs {
		if r.Attrs[AttrInstallation] != "ref-777" {
			t.Errorf("a suspended installation's repository offered: %+v", r)
		}
	}
}

// IMM-3419: one installation that cannot be listed (here GitHub no longer has
// 999) leaves the others listed, logged and the answer marked partial; when
// none can be listed the error stands.
func TestCandidatesSkipAnInstallationThatFails(t *testing.T) {
	f := newLinkGitHub(t)
	g, h := linker(t, f)
	core, logs := observer.New(zapcore.DebugLevel)
	g.WithLogger(zap.New(core))
	ctx := context.Background()
	acme := OrgInstallation{Ref: "ref-777", ID: 777, AccountLogin: "acme"}
	gone := OrgInstallation{Ref: "ref-999", ID: 999, AccountLogin: "gone"}
	f.failList = "999"
	rs, cut, err := g.CandidatesTruncated(ctx, h, orgCfgOf(gone, acme), "u")
	if err != nil || len(rs) != 2 || !cut {
		t.Fatalf("%d candidates, truncated=%v, err=%v; want acme's 2, partial", len(rs), cut, err)
	}
	warned := logs.FilterMessageSnippet("could not be listed").All()
	if len(warned) != 1 || warned[0].ContextMap()["installation_id"] != int64(999) || warned[0].ContextMap()["account"] != "gone" {
		t.Errorf("log = %+v", warned)
	}
	for _, e := range logs.All() {
		for _, v := range e.ContextMap() {
			if strings.Contains(fmt.Sprint(v), "tok-") {
				t.Errorf("a token reached the log: %v", e.ContextMap())
			}
		}
	}
	if _, _, err := g.CandidatesTruncated(ctx, h, orgCfgOf(gone), "u"); err == nil {
		t.Error("no installation listed, and no error")
	}
}

func TestCandidatesRefuseNoInstallationAndSuspended(t *testing.T) {
	f := newLinkGitHub(t)
	g, h := linker(t, f)
	for name, cfg := range map[string]integrations.Config{
		"not installed": {Public: map[string]any{}},
		"suspended":     orgCfg(777, "acme", true),
	} {
		_, err := g.Candidates(context.Background(), h, cfg, "u")
		var ref integrations.Refusal
		if !asRefusal(err, &ref) {
			t.Errorf("%s: err = %v, want a Refusal", name, err)
		}
		if err2 := g.Allowed(context.Background(), h, cfg, repo("acme/api", "11", "ref-777")); err2 == nil {
			t.Errorf("%s: Allowed accepted", name)
		}
	}
	if len(f.calls) != 0 {
		t.Errorf("GitHub was called for a refused installation: %v", f.calls)
	}
	// Not configured at all.
	if _, err := New().Candidates(context.Background(), h, orgCfg(777, "acme", false), "u"); err == nil {
		t.Error("an inert App listed repositories")
	}
}

func asRefusal(err error, out *integrations.Refusal) bool {
	r, ok := err.(integrations.Refusal)
	*out = r
	return ok
}

func TestAllowedReverifiesAgainstGitHub(t *testing.T) {
	f := newLinkGitHub(t)
	g, h := linker(t, f)
	ctx := context.Background()
	good := repo("acme/api", "11", "ref-777")
	if err := g.Allowed(ctx, h, orgCfg(777, "acme", false), good); err != nil {
		t.Fatalf("a visible repository was refused: %v", err)
	}
	// The token was narrowed to the one repository.
	if m := f.mintBodies[len(f.mintBodies)-1]; !strings.Contains(m, `"repositories":["api"]`) {
		t.Errorf("link token request = %s", m)
	}
	for name, r := range map[string]integrations.Resource{
		"not in the installation": repo("acme/secret", "99", "ref-777"),
		"recreated, new id":       repo("acme/api", "999", "ref-777"),
		"no external id":          repo("acme/api", "", "ref-777"),
		"not lowercased":          repo("Acme/API", "11", "ref-777"),
		"not a repository":        {Kind: "channel", ID: "acme/api", ExternalID: "11", Attrs: map[string]string{AttrInstallation: "ref-777"}},
		"not owner/name":          repo("api", "11", "ref-777"),
		"another account":         repo("other/x", "21", "ref-777"),
		"no installation":         {Kind: "repository", ID: "acme/api", ExternalID: "11"},
		"unknown installation":    repo("acme/api", "11", "ref-999"),
	} {
		if err := g.Allowed(ctx, h, orgCfg(777, "acme", false), r); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// Cross organization: org B's installation (888) cannot link org A's
	// repository, with the right id and name.
	if err := g.Allowed(ctx, h, orgCfg(888, "other", false), good); err == nil {
		t.Error("org B's installation linked org A's repository")
	}
	// Even naming org B's own account for org A's repository fails: GitHub
	// refuses the narrowed token.
	if err := g.Allowed(ctx, h, orgCfg(888, "acme", false), repo("acme/api", "11", "ref-888")); err == nil {
		t.Error("org B's installation, claiming account acme, linked org A's repository")
	}
	// IMM-3419: with two installations held, a repository is allowed only
	// through the installation of its own account.
	both := orgCfgOf(OrgInstallation{Ref: "ref-777", ID: 777, AccountLogin: "acme"}, OrgInstallation{Ref: "ref-888", ID: 888, AccountLogin: "other"})
	core, logs := observer.New(zapcore.DebugLevel)
	g.WithLogger(zap.New(core))
	if err := g.Allowed(ctx, h, both, repo("acme/api", "11", "ref-888")); err == nil {
		t.Error("acme/api was allowed through other's installation")
	}
	if l := logs.FilterMessageSnippet("not the installation's account").All(); len(l) != 1 || l[0].ContextMap()["owner"] != "acme" || l[0].ContextMap()["account"] != "other" {
		t.Errorf("owner mismatch log = %+v", l)
	}
	if err := g.Allowed(ctx, h, both, good); err != nil {
		t.Errorf("acme/api through acme's installation: %v", err)
	}
	if err := g.Allowed(ctx, h, both, repo("other/x", "21", "ref-888")); err != nil {
		t.Errorf("other/x through other's installation: %v", err)
	}
	// A suspended chosen installation refuses, even when another is fine.
	susp := orgCfgOf(OrgInstallation{Ref: "ref-777", ID: 777, AccountLogin: "acme", Suspended: true}, OrgInstallation{Ref: "ref-888", ID: 888, AccountLogin: "other"})
	if err := g.Allowed(ctx, h, susp, good); err == nil {
		t.Error("a repository was allowed through a suspended installation")
	}
}

func TestHostWithoutAClientFailsClosed(t *testing.T) {
	f := newLinkGitHub(t)
	g, _ := linker(t, f)
	if _, err := g.Candidates(context.Background(), host{}, orgCfg(777, "acme", false), "u"); err == nil {
		t.Error("listed repositories without a client")
	}
	if len(f.calls) != 0 {
		t.Errorf("reached GitHub without the host's client: %v", f.calls)
	}
}

func TestCheckLinkReportsBranchProtection(t *testing.T) {
	ctx := context.Background()
	r := repo("acme/api", "11", "ref-777")
	for _, c := range []struct {
		name        string
		classic     string
		rules       int
		adminDenied bool
		want        string
	}{
		{"classic protection", "protected", 0, false, CheckProtected},
		{"no protection", "none", 0, false, CheckNotProtected},
		{"a ruleset protects it", "none", 1, false, CheckProtected},
		{"classic unreadable, no ruleset", "forbidden", 0, false, CheckUnknown},
		{"classic unreadable, ruleset", "forbidden", 2, false, CheckProtected},
		{"administration not granted, no ruleset", "none", 0, true, CheckUnknown},
		{"administration not granted, ruleset", "none", 1, true, CheckProtected},
	} {
		f := newLinkGitHub(t)
		f.classic, f.rules, f.adminDenied = c.classic, c.rules, c.adminDenied
		g, h := linker(t, f)
		got, err := g.CheckLink(ctx, h, orgCfg(777, "acme", false), r)
		if err != nil || got.Status != c.want || got.Message == "" {
			t.Errorf("%s: %+v, %v, want %s", c.name, got, err, c.want)
		}
		for _, call := range f.calls {
			if !strings.HasPrefix(call, "GET ") && !strings.HasPrefix(call, "POST /app/installations/") {
				t.Errorf("%s: the check wrote: %s", c.name, call)
			}
		}
	}
	// IMM-3419: the check reads through the link's own installation.
	{
		f := newLinkGitHub(t)
		g, h := linker(t, f)
		both := orgCfgOf(OrgInstallation{Ref: "ref-777", ID: 777, AccountLogin: "acme"}, OrgInstallation{Ref: "ref-888", ID: 888, AccountLogin: "other"})
		if got, err := g.CheckLink(ctx, h, both, repo("other/x", "21", "ref-888")); err != nil || got.Status != CheckNotProtected {
			t.Errorf("other/x: %+v, %v", got, err)
		}
		minted := 0
		for _, call := range f.calls {
			if strings.HasPrefix(call, "POST /app/installations/") {
				minted++
				if !strings.HasPrefix(call, "POST /app/installations/888/") {
					t.Errorf("the check minted on another installation: %s", call)
				}
			}
		}
		if minted == 0 {
			t.Error("the check minted no token")
		}
		if _, err := g.CheckLink(ctx, h, both, repo("other/x", "21", "ref-999")); err == nil {
			t.Error("a check through an installation the organization does not hold ran")
		}
	}
	// No default branch: unknown, with no call.
	f := newLinkGitHub(t)
	g, h := linker(t, f)
	if got, _ := g.CheckLink(ctx, h, orgCfg(777, "acme", false), integrations.Resource{Kind: "repository", ID: "acme/api"}); got.Status != CheckUnknown || len(f.calls) != 0 {
		t.Errorf("no branch: %+v calls=%v", got, f.calls)
	}
}

type fakeRenamer struct {
	noLinks
	org  string
	id   int64
	name string
}

func (f *fakeRenamer) RenameRepository(_ context.Context, org string, id int64, name string) (bool, error) {
	f.org, f.id, f.name = org, id, name
	return true, nil
}

func TestRepositoryRenameEventReachesTheRenamer(t *testing.T) {
	g := New()
	fr := &fakeRenamer{}
	g.WithRepositoryLinks(fr)
	ev := func(typ, action, body string) integrations.Event {
		_ = action
		return integrations.Event{Type: typ, Org: "org-1", Payload: []byte(body)}
	}
	if err := g.Handle(context.Background(), host{}, ev("repository", "", `{"action":"renamed","repository":{"id":11,"full_name":"Acme/New-Name"}}`)); err != nil {
		t.Fatal(err)
	}
	if fr.org != "org-1" || fr.id != 11 || fr.name != "acme/new-name" {
		t.Errorf("renamer saw %+v", fr)
	}
	*fr = fakeRenamer{}
	for _, body := range []string{
		`{"action":"edited","repository":{"id":11,"full_name":"a/b"}}`,
		`{"action":"renamed","repository":{"id":0,"full_name":"a/b"}}`,
		`{"action":"renamed","repository":{"id":11,"full_name":"no slash"}}`,
		`{`,
	} {
		if err := g.Handle(context.Background(), host{}, ev("repository", "", body)); err != nil {
			t.Fatal(err)
		}
	}
	if fr.id != 0 {
		t.Errorf("a non-rename or malformed event reached the renamer: %+v", fr)
	}
}

func TestFullNameRefusesDotSegments(t *testing.T) {
	for _, bad := range []string{"./x", "../x", "x/.", "x/..", "./.", "../..", "a/b/c", "a"} {
		if validFullName(bad) {
			t.Errorf("%q accepted", bad)
		}
		if _, ok, _ := normalise("pull_request", []byte(`{"repository":{"full_name":"`+bad+`"}}`)); ok {
			t.Errorf("a webhook for %q was normalised", bad)
		}
	}
	for _, good := range []string{"a/b", "acme/.github", "a.b/c-d_e"} {
		if !validFullName(good) {
			t.Errorf("%q refused", good)
		}
	}
	if _, _, ok := splitRepo("../x"); ok {
		t.Error("splitRepo took ../x")
	}
}

func TestNormaliseCarriesTheRepositoryID(t *testing.T) {
	got, ok, _ := normalise("pull_request", []byte(`{"repository":{"id":42,"full_name":"A/B"},"pull_request":{"number":1}}`))
	if !ok || got[0].RepositoryID != 42 {
		t.Errorf("event = %+v", got)
	}
}

func TestCandidatesSayWhenTheListingIsCut(t *testing.T) {
	f := newLinkGitHub(t)
	f.extra = 2100 // past the 2000 cap
	g, h := linker(t, f)
	rs, cut, err := g.CandidatesTruncated(context.Background(), h, orgCfg(777, "acme", false), "u")
	if err != nil || !cut || len(rs) != 2000 {
		t.Fatalf("%d candidates, truncated=%v, err=%v; want 2000 and truncated", len(rs), cut, err)
	}
	f2 := newLinkGitHub(t)
	f2.extra = 130
	g2, h2 := linker(t, f2)
	if rs, cut, err := g2.CandidatesTruncated(context.Background(), h2, orgCfg(777, "acme", false), "u"); err != nil || cut || len(rs) != 132 {
		t.Errorf("a short listing: %d, truncated=%v, %v", len(rs), cut, err)
	}
}
