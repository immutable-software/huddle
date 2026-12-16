package huddle

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// IMM-3380: scripts/wait-argocd-sync.sh against a fake Argo CD REST API.

const (
	syncRev   = "0123456789abcdef0123456789abcdef01234567"
	syncToken = "s3cr3t-argo-token-value"
)

// argoApp builds the part of an Application the script reads.
func argoApp(syncStatus, rev, health, phase, msg string) map[string]any {
	st := map[string]any{
		"sync":   map[string]any{"status": syncStatus, "revision": rev},
		"health": map[string]any{"status": health},
		"resources": []map[string]any{
			{"kind": "Deployment", "name": "huddle-ui", "namespace": "huddle", "status": "Synced", "health": map[string]any{"status": health, "message": "rollout stuck"}},
			{"kind": "Service", "name": "ok-svc", "namespace": "huddle", "status": "Synced", "health": map[string]any{"status": "Healthy"}},
		},
	}
	if phase != "" {
		st["operationState"] = map[string]any{"phase": phase, "message": msg}
	}
	return map[string]any{"status": st}
}

type fakeArgo struct {
	mu       sync.Mutex
	polls    map[string][]map[string]any // GET sequence per app, last repeats
	n        map[string]int
	calls    []string // "METHOD path"
	syncCode int
	syncMsg  string
	syncBody map[string]string
	autoSync bool // refuse a sync pinned to a revision, as Argo does with auto-sync on
}

func newFakeArgo(t *testing.T, polls map[string][]map[string]any) (*fakeArgo, string) {
	t.Helper()
	f := &fakeArgo{polls: polls, n: map[string]int{}, syncBody: map[string]string{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer "+syncToken {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"error":"invalid session","code":16}`)
			return
		}
		f.calls = append(f.calls, r.Method+" "+r.URL.RequestURI())
		rest := strings.TrimPrefix(r.URL.Path, "/api/v1/applications/")
		if app, ok := strings.CutSuffix(rest, "/sync"); ok && r.Method == http.MethodPost {
			var b map[string]string
			_ = json.NewDecoder(r.Body).Decode(&b)
			f.syncBody[app] = b["revision"]
			if f.autoSync && b["revision"] != "" {
				w.WriteHeader(http.StatusBadRequest)
				m := "Cannot sync to " + b["revision"] + ": auto-sync currently set to deploy"
				fmt.Fprintf(w, `{"error":%q,"message":%q,"code":9}`, m, m)
				return
			}
			if f.syncCode != 0 {
				w.WriteHeader(f.syncCode)
				fmt.Fprintf(w, `{"error":%q,"message":%q,"code":9}`, f.syncMsg, f.syncMsg)
				return
			}
			fmt.Fprint(w, `{}`)
			return
		}
		seq, ok := f.polls[rest]
		if !ok || r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("refresh") != "" {
			fmt.Fprint(w, `{}`)
			return
		}
		i := f.n[rest]
		if i >= len(seq) {
			i = len(seq) - 1
		}
		f.n[rest]++
		_ = json.NewEncoder(w).Encode(seq[i])
	}))
	t.Cleanup(srv.Close)
	return f, srv.URL
}

// jqDir is a directory holding a jq for the script (IMM-3380). The CI golang
// image has no jq, so when none is on PATH the tests build gojq, as the
// wait-prod-sync step does, once per test binary.
var (
	jqOnce sync.Once
	jqDir  string
	jqErr  error
)

// withJQ returns env with a jq on PATH, building gojq when the host has none.
func withJQ(t *testing.T, env []string) []string {
	t.Helper()
	if _, err := exec.LookPath("jq"); err == nil {
		return env
	}
	jqOnce.Do(func() {
		dir, err := os.MkdirTemp("", "gojq-")
		if err != nil {
			jqErr = err
			return
		}
		build := exec.Command("go", "install", "github.com/itchyny/gojq/cmd/gojq@v0.12.17")
		build.Env = append(os.Environ(), "GOBIN="+dir)
		if out, err := build.CombinedOutput(); err != nil {
			jqErr = fmt.Errorf("go install gojq: %v: %s", err, out)
			return
		}
		if err := os.Symlink(filepath.Join(dir, "gojq"), filepath.Join(dir, "jq")); err != nil {
			jqErr = err
			return
		}
		jqDir = dir
	})
	if jqErr != nil {
		t.Fatalf("no jq on PATH and gojq could not be built: %v", jqErr)
	}
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if !strings.HasPrefix(kv, "PATH=") {
			out = append(out, kv)
		}
	}
	return append(out, "PATH="+jqDir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func runWaitSync(t *testing.T, url, token, rev string, extra ...string) (string, error, time.Duration) {
	t.Helper()
	dir := t.TempDir()
	revFile := filepath.Join(dir, ".deploy-revision")
	if rev != "" {
		if err := os.WriteFile(revFile, []byte(rev+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	script, _ := filepath.Abs("scripts/wait-argocd-sync.sh")
	cmd := exec.Command("sh", script, revFile)
	cmd.Env = append(withJQ(t, os.Environ()), "ARGOCD_SERVER="+url, "ARGOCD_PROD_SYNC_TOKEN="+token, "POLL_INTERVAL=0", "WAIT_TIMEOUT=60")
	cmd.Env = append(cmd.Env, extra...)
	start := time.Now()
	o, err := cmd.CombinedOutput()
	return string(o), err, time.Since(start)
}

func healthyApp() map[string]any { return argoApp("Synced", syncRev, "Healthy", "Succeeded", "") }

func both(seq ...map[string]any) map[string][]map[string]any {
	return map[string][]map[string]any{"huddle-platform-prod": seq, "huddle-prod": seq}
}

func TestWaitArgoSyncSkips(t *testing.T) {
	t.Parallel()
	f, url := newFakeArgo(t, both(healthyApp()))
	o, err, _ := runWaitSync(t, url, "", syncRev)
	if err != nil || !strings.Contains(o, "skipped: argocd_prod_sync_token is not set") || strings.Count(strings.TrimSpace(o), "\n") != 0 {
		t.Errorf("no token: err=%v, want one skip line:\n%s", err, o)
	}
	o, err, _ = runWaitSync(t, url, "disabled", syncRev)
	if err != nil || !strings.Contains(o, `skipped: argocd_prod_sync_token is "disabled"`) {
		t.Errorf("disabled token: err=%v, want the disabled skip:\n%s", err, o)
	}
	o, err, _ = runWaitSync(t, url, syncToken, "")
	if err != nil || !strings.Contains(o, "pushed nothing") {
		t.Errorf("no revision: err=%v, want skip:\n%s", err, o)
	}
	if len(f.calls) != 0 {
		t.Errorf("a skip called Argo: %v", f.calls)
	}
}

func TestWaitArgoSyncSuccess(t *testing.T) {
	t.Parallel()
	f, url := newFakeArgo(t, both(
		argoApp("OutOfSync", "old", "Healthy", "Running", ""),
		healthyApp()))
	o, err, _ := runWaitSync(t, url, syncToken, syncRev)
	if err != nil {
		t.Fatalf("failed: %v\n%s", err, o)
	}
	if strings.Contains(o, syncToken) {
		t.Errorf("output contains the token:\n%s", o)
	}
	for _, app := range []string{"huddle-platform-prod", "huddle-prod"} {
		if f.syncBody[app] != syncRev {
			t.Errorf("%s synced to %q, want %s", app, f.syncBody[app], syncRev)
		}
	}
	// Platform fully done before the app is touched; refresh, then sync, then poll.
	want := []string{
		"GET /api/v1/applications/huddle-platform-prod?refresh=normal",
		"POST /api/v1/applications/huddle-platform-prod/sync",
		"GET /api/v1/applications/huddle-platform-prod",
		"GET /api/v1/applications/huddle-platform-prod",
		"GET /api/v1/applications/huddle-prod?refresh=normal",
	}
	if len(f.calls) < len(want) || strings.Join(f.calls[:len(want)], "|") != strings.Join(want, "|") {
		t.Errorf("calls = %v, want to start %v", f.calls, want)
	}
}

func TestWaitArgoSyncRevisionMismatchThenMatch(t *testing.T) {
	t.Parallel()
	_, url := newFakeArgo(t, both(
		argoApp("Synced", "oldoldold", "Healthy", "Succeeded", ""),
		argoApp("Synced", "oldoldold", "Healthy", "Succeeded", ""),
		healthyApp()))
	o, err, _ := runWaitSync(t, url, syncToken, syncRev)
	if err != nil {
		t.Fatalf("failed: %v\n%s", err, o)
	}
	if !strings.Contains(o, "revision=oldoldold") || !strings.Contains(o, "huddle-prod: Synced at "+syncRev) {
		t.Errorf("did not wait through the stale revision:\n%s", o)
	}
}

func TestWaitArgoSyncFailures(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		polls map[string][]map[string]any
		want  []string
	}{
		{"sync error", both(argoApp("OutOfSync", "x", "Healthy", "Failed", "one or more objects failed to apply")),
			[]string{"failed", "one or more objects failed to apply"}},
		{"degraded", both(argoApp("Synced", syncRev, "Degraded", "Succeeded", "")),
			[]string{"health=Degraded", "resource Deployment/huddle-ui", "rollout stuck"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, url := newFakeArgo(t, c.polls)
			o, err, _ := runWaitSync(t, url, syncToken, syncRev)
			if err == nil {
				t.Fatalf("succeeded, want failure:\n%s", o)
			}
			for _, w := range c.want {
				if !strings.Contains(o, w) {
					t.Errorf("output lacks %q:\n%s", w, o)
				}
			}
			if strings.Contains(o, "ok-svc") || strings.Contains(o, syncToken) {
				t.Errorf("output lists a healthy resource or the token:\n%s", o)
			}
		})
	}
}

func TestWaitArgoSyncPlatformFailureStopsBeforeApp(t *testing.T) {
	t.Parallel()
	f, url := newFakeArgo(t, map[string][]map[string]any{
		"huddle-platform-prod": {argoApp("Synced", syncRev, "Degraded", "Succeeded", "")},
		"huddle-prod":          {healthyApp()},
	})
	if _, err, _ := runWaitSync(t, url, syncToken, syncRev); err == nil {
		t.Fatal("want failure")
	}
	for _, c := range f.calls {
		if strings.Contains(c, "/huddle-prod") {
			t.Errorf("huddle-prod was called after a platform failure: %v", f.calls)
		}
	}
}

func TestWaitArgoSyncTimeout(t *testing.T) {
	t.Parallel()
	_, url := newFakeArgo(t, both(argoApp("Synced", "oldoldold", "Progressing", "Succeeded", "")))
	o, err, took := runWaitSync(t, url, syncToken, syncRev, "WAIT_TIMEOUT=2", "POLL_INTERVAL=1")
	if err == nil {
		t.Fatalf("succeeded, want a timeout:\n%s", o)
	}
	if !strings.Contains(o, "within 2s") || !strings.Contains(o, "Deployment/huddle-ui") {
		t.Errorf("timeout output lacks the bound or the unhealthy resources:\n%s", o)
	}
	if took > 30*time.Second {
		t.Errorf("took %v", took)
	}
}

func TestWaitArgoSyncAPIErrorsNeverLeakToken(t *testing.T) {
	t.Parallel()
	f, url := newFakeArgo(t, both(healthyApp()))
	f.syncCode, f.syncMsg = http.StatusForbidden, "permission denied: applications, sync"
	o, err, _ := runWaitSync(t, url, syncToken, syncRev)
	if err == nil || !strings.Contains(o, "permission denied: applications, sync") || strings.Contains(o, syncToken) {
		t.Errorf("sync 403: err=%v, want Argo's message and no token:\n%s", err, o)
	}
	// A wrong token is refused and still not echoed.
	o, err, _ = runWaitSync(t, url, "wrong-"+syncToken, syncRev)
	if err == nil || strings.Contains(o, syncToken) {
		t.Errorf("bad token: err=%v:\n%s", err, o)
	}
}

func TestWaitArgoSyncAutoSyncRefusesRevision(t *testing.T) {
	t.Parallel()
	f, url := newFakeArgo(t, both(
		argoApp("OutOfSync", "old", "Healthy", "Running", ""),
		healthyApp()))
	f.autoSync = true
	o, err, _ := runWaitSync(t, url, syncToken, syncRev)
	if err != nil {
		t.Fatalf("failed: %v\n%s", err, o)
	}
	if !strings.Contains(o, "auto-sync is on, syncing to its target branch") {
		t.Errorf("no auto-sync fallback line:\n%s", o)
	}
	for _, app := range []string{"huddle-platform-prod", "huddle-prod"} {
		if f.syncBody[app] != "" {
			t.Errorf("%s: last sync pinned %q, want an unpinned retry", app, f.syncBody[app])
		}
	}
	n := 0
	for _, c := range f.calls {
		if strings.HasSuffix(c, "/huddle-platform-prod/sync") {
			n++
		}
	}
	if n != 2 {
		t.Errorf("platform sync calls = %d, want 2 (pinned, then unpinned): %v", n, f.calls)
	}
}
