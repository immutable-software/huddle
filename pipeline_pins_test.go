package huddle

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// IMM-3138: prod moves by a manual bump-prod-pins pipeline that commits the
// exact chart versions to the `deploy` branch. These tests pin the step, and
// run scripts/bump-prod-pins.sh against a fake plain-HTTP chart registry.

// TestBumpProdPinsStep pins the manual step: manual and main only, the one
// secrets it reads mint the App push token, it never touches a cluster, and no
// other step runs on the manual event.
func TestBumpProdPinsStep(t *testing.T) {
	t.Parallel()
	s := pipelineStepNamed(t, "bump-prod-pins")
	if len(s.When) != 1 || s.When[0]["event"] != "manual" || s.When[0]["branch"] != "main" {
		t.Errorf("bump-prod-pins when = %v, want exactly: manual on main", s.When)
	}
	for env, secret := range map[string]string{
		"PINS_APP_CLIENT_ID":       "huddle_go_pins_app_client_id",
		"PINS_APP_INSTALLATION_ID": "huddle_go_pins_app_installation_id",
		"PINS_APP_KEY":             "huddle_go_pins_app_key",
	} {
		if sec, _ := s.Environment[env].(map[string]any); sec["from_secret"] != secret {
			t.Errorf("bump-prod-pins %s = %v, want from_secret %s", env, s.Environment[env], secret)
		}
	}
	if s.Environment["PINS_REPO"] != "immutable-software/huddle" {
		t.Errorf("bump-prod-pins PINS_REPO = %v, want immutable-software/huddle", s.Environment["PINS_REPO"])
	}
	cmds := strings.Join(s.Commands, "\n")
	for _, want := range []string{
		"go run ./cmd/huddle-pins-token",
		"git clone --quiet --branch deploy --single-branch https://github.com/immutable-software/huddle.git",
		"sh scripts/bump-prod-pins.sh",
		"git push origin HEAD:deploy",
		"unset PINS_APP_KEY",
		"credential.https://github.com.helper",
	} {
		if !strings.Contains(cmds, want) {
			t.Errorf("bump-prod-pins commands lack %q", want)
		}
	}
	for _, bad := range []string{"git push --force", "push -f", "HEAD:main", " main\n", "--no-verify", "@github.com", "echo \"$${PINS_TOKEN", "printf", "export PINS_TOKEN", "set -x", "GIT_TRACE", "GIT_CURL_VERBOSE"} {
		if strings.Contains(cmds, bad) {
			t.Errorf("bump-prod-pins commands contain %q", bad)
		}
	}
	// The workflow admits manual, so a step without its own manual-free
	// filter would run on it. Every other step must stay push only.
	for _, o := range allSteps(t) {
		if o.Name == "bump-prod-pins" || o.Name == "wait-prod-sync" {
			continue
		}
		for _, w := range o.When {
			if fmt.Sprint(w["event"]) != "push" {
				t.Errorf("step %s when %v: only bump-prod-pins and wait-prod-sync may run on another event", o.Name, o.When)
			}
		}
	}
	// The workflow itself admits push on main and manual on main, nothing else.
	var doc struct {
		When []map[string]string `yaml:"when"`
	}
	if err := yaml.Unmarshal([]byte(mustRead(t, ".woodpecker.yml")), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.When) != 2 || doc.When[0]["event"] != "push" || doc.When[1]["event"] != "manual" || doc.When[0]["branch"] != "main" || doc.When[1]["branch"] != "main" {
		t.Errorf("workflow when = %v, want push on main and manual on main", doc.When)
	}
}

// fakePinRegistry serves just what bump-prod-pins.sh reads from a chart
// registry: tag lists, manifests and config blobs, over plain HTTP.
// commits maps "chart:version" to the huddle-go/commit annotation ("" = none).
func fakePinRegistry(t *testing.T, tags map[string][]string, commits map[string]string) string {
	t.Helper()
	// The script reads a blob by digest only, so the manifest's digest
	// carries the version (its digits, zero padded).
	mux := http.NewServeMux()
	mux.HandleFunc("/v2/charts/", func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/v2/charts/"), "/")
		if len(parts) != 3 {
			http.NotFound(w, r)
			return
		}
		chart, kind, ref := parts[0], parts[1], parts[2]
		switch kind {
		case "tags":
			q := make([]string, len(tags[chart]))
			for i, v := range tags[chart] {
				q[i] = `"` + v + `"`
			}
			fmt.Fprintf(w, `{"name":"charts/%s","tags":[%s]}`, chart, strings.Join(q, ","))
		case "manifests":
			if _, ok := commits[chart+":"+ref]; !ok {
				http.NotFound(w, r)
				return
			}
			// A 64 hex digest that encodes the version: pad the version's
			// digits with zeros.
			digits := regexp.MustCompile(`[^0-9]`).ReplaceAllString(ref, "")
			d := digits + strings.Repeat("0", 64-len(digits))
			fmt.Fprintf(w, `{"schemaVersion":2,"config":{"mediaType":"application/vnd.cncf.helm.config.v1+json","digest":"sha256:%s","size":1},"layers":[]}`, d)
		case "blobs":
			digits := strings.TrimRight(strings.TrimPrefix(ref, "sha256:"), "0")
			for k, c := range commits {
				kc, kv, _ := strings.Cut(k, ":")
				if kc == chart && regexp.MustCompile(`[^0-9]`).ReplaceAllString(kv, "") == digits {
					if c == "" {
						fmt.Fprint(w, `{"name":"`+chart+`","version":"`+kv+`"}`)
					} else {
						fmt.Fprintf(w, `{"name":"%s","version":"%s","annotations":{"huddle-go/commit":"%s"}}`, chart, kv, c)
					}
					return
				}
			}
			http.NotFound(w, r)
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return strings.TrimPrefix(srv.URL, "http://")
}

func runBumpPins(t *testing.T, registry string, env ...string) (string, string, error) {
	t.Helper()
	out := t.TempDir()
	script, _ := filepath.Abs("scripts/bump-prod-pins.sh")
	cmd := exec.Command("sh", script, out)
	cmd.Env = append(os.Environ(), "CHART_REGISTRY="+registry, "CI_COMMIT_SHA=", "PIN_HUDDLE_VERSION=", "PIN_PLATFORM_VERSION=")
	cmd.Env = append(cmd.Env, env...)
	o, err := cmd.CombinedOutput()
	return string(o), out, err
}

// pinChart is the part of a generated wrapper Chart.yaml the pin reads.
type pinChart struct {
	Name         string `yaml:"name"`
	Dependencies []struct {
		Name       string `yaml:"name"`
		Version    string `yaml:"version"`
		Repository string `yaml:"repository"`
	} `yaml:"dependencies"`
}

func TestBumpProdPinsWritesExactPins(t *testing.T) {
	t.Parallel()
	const sha = "0123456789abcdef0123456789abcdef01234567"
	reg := fakePinRegistry(t,
		map[string][]string{
			"huddle":          {"0.1.9", "0.1.119", "0.1.125", "0.2.999"},
			"huddle-platform": {"0.3.1", "0.4.9", "0.4.125", "0.5.999"},
		},
		map[string]string{
			"huddle:0.1.9": "", "huddle:0.1.119": "", "huddle:0.1.125": sha, "huddle:0.2.999": "other",
			"huddle-platform:0.3.1": "", "huddle-platform:0.4.9": "", "huddle-platform:0.4.125": sha, "huddle-platform:0.5.999": "other",
		})

	o, out, err := runBumpPins(t, reg, "CI_COMMIT_SHA="+sha)
	if err != nil {
		t.Fatalf("bump-prod-pins failed: %v\n%s", err, o)
	}
	want := map[string][2]string{"huddle": {"huddle", "0.1.125"}, "huddle-platform": {"huddle-platform", "0.4.125"}}
	for dir, w := range want {
		base := filepath.Join(out, "deploy/argocd/prod", dir)
		var c pinChart
		if err := yaml.Unmarshal([]byte(mustRead(t, filepath.Join(base, "Chart.yaml"))), &c); err != nil {
			t.Fatal(err)
		}
		if len(c.Dependencies) != 1 || c.Dependencies[0].Name != w[0] || c.Dependencies[0].Version != w[1] {
			t.Errorf("%s pin dependencies = %+v, want one %s at exactly %s", dir, c.Dependencies, w[0], w[1])
		}
		if c.Dependencies[0].Repository != "oci://registry.registry.svc.cluster.local:5000/charts" {
			t.Errorf("%s pin repository = %q: must match the ArgoCD repository Secret url", dir, c.Dependencies[0].Repository)
		}
		if !regexp.MustCompile(`^\d+\.\d+\.\d+$`).MatchString(c.Dependencies[0].Version) {
			t.Errorf("%s pin version %q is not exact", dir, c.Dependencies[0].Version)
		}
		// values-prod.yaml is the chart's own, nested under the dependency name.
		var nested, orig map[string]any
		if err := yaml.Unmarshal([]byte(mustRead(t, filepath.Join(base, "values-prod.yaml"))), &nested); err != nil {
			t.Fatal(err)
		}
		if err := yaml.Unmarshal([]byte(mustRead(t, filepath.Join("charts", dir, "values-prod.yaml"))), &orig); err != nil {
			t.Fatal(err)
		}
		if len(nested) != 1 || fmt.Sprint(nested[dir]) != fmt.Sprint(orig) {
			t.Errorf("%s values-prod.yaml is not charts/%s/values-prod.yaml nested under %q", dir, dir, dir)
		}
	}

	// The same inputs again write the same files (a re-run is a no-op commit).
	_, out2, err := runBumpPins(t, reg, "CI_COMMIT_SHA="+sha)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"huddle/Chart.yaml", "huddle-platform/values-prod.yaml"} {
		if mustRead(t, filepath.Join(out, "deploy/argocd/prod", f)) != mustRead(t, filepath.Join(out2, "deploy/argocd/prod", f)) {
			t.Errorf("%s differs between two runs on the same inputs", f)
		}
	}

	// A rollback names exact versions; they only need to exist.
	o, out3, err := runBumpPins(t, reg, "PIN_HUDDLE_VERSION=0.1.119", "PIN_PLATFORM_VERSION=0.4.9")
	if err != nil {
		t.Fatalf("explicit versions failed: %v\n%s", err, o)
	}
	if got := mustRead(t, filepath.Join(out3, "deploy/argocd/prod/huddle/Chart.yaml")); !strings.Contains(got, `version: "0.1.119"`) {
		t.Errorf("explicit huddle version not pinned:\n%s", got)
	}
}

func TestBumpProdPinsFailsClearly(t *testing.T) {
	t.Parallel()
	const sha = "0123456789abcdef0123456789abcdef01234567"
	reg := fakePinRegistry(t,
		map[string][]string{"huddle": {"0.1.125"}, "huddle-platform": {"0.4.125"}},
		map[string]string{"huddle:0.1.125": sha, "huddle-platform:0.4.125": "feedface"})

	cases := []struct {
		name string
		env  []string
		want string
	}{
		{"newest platform built from another commit", []string{"CI_COMMIT_SHA=" + sha}, "was built from commit 'feedface'"},
		{"explicit version not published", []string{"PIN_HUDDLE_VERSION=0.1.7", "PIN_PLATFORM_VERSION=0.4.125"}, "huddle 0.1.7 is not published"},
		{"a range is not a pin", []string{"PIN_HUDDLE_VERSION=0.*", "PIN_PLATFORM_VERSION=0.4.125"}, "not an exact x.y.z version"},
		{"no commit and no versions", nil, "CI_COMMIT_SHA is not set"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			o, out, err := runBumpPins(t, reg, c.env...)
			if err == nil {
				t.Fatalf("succeeded, want failure:\n%s", o)
			}
			if !strings.Contains(o, c.want) {
				t.Errorf("output lacks %q:\n%s", c.want, o)
			}
			if _, statErr := os.Stat(filepath.Join(out, "deploy")); statErr == nil {
				t.Errorf("a failed run wrote pin files")
			}
		})
	}
}

// IMM-3380: wait-prod-sync follows bump-prod-pins, on manual main only, with
// the Argo CD token as its one secret, and calls scripts/wait-argocd-sync.sh.
func TestWaitProdSyncStep(t *testing.T) {
	t.Parallel()
	s := pipelineStepNamed(t, "wait-prod-sync")
	if len(s.When) != 1 || s.When[0]["event"] != "manual" || s.When[0]["branch"] != "main" {
		t.Errorf("wait-prod-sync when = %v, want exactly: manual on main", s.When)
	}
	if fmt.Sprint(s.DependsOn) != "[bump-prod-pins]" {
		t.Errorf("wait-prod-sync depends_on = %v, want [bump-prod-pins]", s.DependsOn)
	}
	if sec, _ := s.Environment["ARGOCD_PROD_SYNC_TOKEN"].(map[string]any); sec["from_secret"] != "argocd_prod_sync_token" {
		t.Errorf("ARGOCD_PROD_SYNC_TOKEN = %v, want from_secret argocd_prod_sync_token", s.Environment["ARGOCD_PROD_SYNC_TOKEN"])
	}
	if s.Environment["ARGOCD_SERVER"] != "http://argocd-server.argocd.svc.cluster.local" {
		t.Errorf("ARGOCD_SERVER = %v, want the plain in-cluster default", s.Environment["ARGOCD_SERVER"])
	}
	for env := range s.Environment {
		if env != "ARGOCD_PROD_SYNC_TOKEN" && env != "ARGOCD_SERVER" {
			t.Errorf("wait-prod-sync has unexpected environment %s", env)
		}
	}
	cmds := strings.Join(s.Commands, "\n")
	if !strings.Contains(cmds, `sh scripts/wait-argocd-sync.sh "$${CI_WORKSPACE}/.deploy-revision"`) {
		t.Errorf("wait-prod-sync commands = %q", cmds)
	}
	// The golang image has no jq; the step builds gojq and names it jq, before the script runs.
	if i, j := strings.Index(cmds, "gojq@"), strings.Index(cmds, "wait-argocd-sync.sh"); i < 0 || i > j {
		t.Errorf("wait-prod-sync must install gojq before running the script: %q", cmds)
	}
	for _, bad := range []string{"set -x", "echo", "printf", "ARGOCD_PROD_SYNC_TOKEN"} {
		if strings.Contains(cmds, bad) {
			t.Errorf("wait-prod-sync commands contain %q", bad)
		}
	}
	// bump-prod-pins hands over the pushed sha, and clears a stale one first.
	b := strings.Join(pipelineStepNamed(t, "bump-prod-pins").Commands, "\n")
	for _, want := range []string{`rm -f "$${CI_WORKSPACE}/.deploy-revision"`, `git rev-parse HEAD > "$${CI_WORKSPACE}/.deploy-revision"`} {
		if !strings.Contains(b, want) {
			t.Errorf("bump-prod-pins commands lack %q", want)
		}
	}
}
