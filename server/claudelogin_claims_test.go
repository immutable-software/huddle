package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// memClaims is the database single flight in memory, shared by the replicas
// of one test; alive says which boot ids have a heartbeat.
type memClaims struct {
	mu    sync.Mutex
	rows  map[string]string
	alive map[string]bool
}

type memClaimsAs struct {
	*memClaims
	self string
}

func (c memClaimsAs) Claim(_ context.Context, id, _ string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if o, ok := c.rows[id]; ok && o != c.self && c.alive[o] {
		return false, nil
	}
	c.rows[id] = c.self
	return true, nil
}

func (c memClaimsAs) Release(_ context.Context, id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.rows[id] == c.self {
		delete(c.rows, id)
	}
	return nil
}

func (c memClaimsAs) Owner(_ context.Context, id string) (string, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	o, ok := c.rows[id]
	return o, ok, nil
}

func (c memClaimsAs) ClearDead(_ context.Context, id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if o, ok := c.rows[id]; ok && !c.alive[o] {
		delete(c.rows, id)
	}
	return nil
}

// loginReplica is one API stand-in: a login rig behind the forwarder.
type loginReplica struct {
	rig *loginRig
	srv *httptest.Server
	fwd *Forwarder
}

func newLoginReplica(t *testing.T, boot string, claims *memClaims, dir *fwdDir) *loginReplica {
	t.Helper()
	rig := newLoginRig(t)
	rig.api.WithClaims(memClaimsAs{claims, boot})
	f := NewForwarder(&fwdStore{}, dir, func(string) bool { return false }, nil).WithLoginClaims(memClaimsAs{claims, boot})
	f.self = boot
	srv := httptest.NewServer(f.Middleware()(rig.h))
	t.Cleanup(srv.Close)
	return &loginReplica{rig: rig, srv: srv, fwd: f}
}

func (l *loginReplica) call(t *testing.T, method, path string) int {
	t.Helper()
	req, _ := http.NewRequest(method, l.srv.URL+path, strings.NewReader(""))
	req.AddCookie(&http.Cookie{Name: SessionCookie, Value: sessionFor(clOwner)})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

func twoLoginReplicas(t *testing.T) (a, b *loginReplica, claims *memClaims, dir *fwdDir) {
	t.Helper()
	claims = &memClaims{rows: map[string]string{}, alive: map[string]bool{"boot-a": true, "boot-b": true}}
	dir = &fwdDir{}
	a = newLoginReplica(t, "boot-a", claims, dir)
	b = newLoginReplica(t, "boot-b", claims, dir)
	dir.live = []Replica{
		{BootID: "boot-a", Address: strings.TrimPrefix(a.srv.URL, "http://")},
		{BootID: "boot-b", Address: strings.TrimPrefix(b.srv.URL, "http://")},
	}
	return a, b, claims, dir
}

// A second start on another replica is refused while the first replica runs
// the login, and is allowed again once it ended.
func TestClaudeLoginSecondStartOnAnotherReplicaIsRefused(t *testing.T) {
	t.Parallel()
	a, b, claims, _ := twoLoginReplicas(t)
	path := clPath(MeSubscriptionLoginPath, clSub)
	if got := a.call(t, http.MethodPost, path); got != http.StatusOK {
		t.Fatalf("start on A = %d", got)
	}
	if got := b.call(t, http.MethodPost, path); got != http.StatusConflict {
		t.Fatalf("start on B while A runs it = %d, want 409", got)
	}
	if n := len(b.rig.launcher.launched); n != 0 {
		t.Fatalf("B launched %d logins, want 0", n)
	}
	if got := a.call(t, http.MethodDelete, path); got != http.StatusNoContent {
		t.Fatalf("cancel on A = %d", got)
	}
	waitClaim(t, claims, clSub, false)
	if got := b.call(t, http.MethodPost, path); got != http.StatusOK {
		t.Fatalf("start on B after A ended = %d", got)
	}
}

// A code and a cancel that land on the other replica reach the owner.
func TestClaudeLoginCodeAndCancelAreForwardedToTheOwner(t *testing.T) {
	t.Parallel()
	a, b, claims, _ := twoLoginReplicas(t)
	path := clPath(MeSubscriptionLoginPath, clSub)
	if got := a.call(t, http.MethodPost, path); got != http.StatusOK {
		t.Fatalf("start on A = %d", got)
	}
	// B has no run of its own: without forwarding this would be a 404.
	if got := b.call(t, http.MethodDelete, path); got != http.StatusNoContent {
		t.Fatalf("cancel on B = %d, want 204 from the owner", got)
	}
	if !a.rig.launcher.last().stopped {
		t.Fatal("the cancel on B did not stop the harness on A")
	}
	waitClaim(t, claims, clSub, false)

	if got := a.call(t, http.MethodPost, path); got != http.StatusOK {
		t.Fatalf("second start on A = %d", got)
	}
	codePath := clPath(MeSubscriptionLoginCodePath, clSub)
	req, _ := http.NewRequest(http.MethodPost, b.srv.URL+codePath, strings.NewReader(`{"code":"`+clGood+`"}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: SessionCookie, Value: sessionFor(clOwner)})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("code on B = %d, want 200 from the owner", resp.StatusCode)
	}
}

// A dead owner's login is gone: a cancel clears it, a start takes it over.
func TestClaudeLoginDeadOwnerIsCleared(t *testing.T) {
	t.Parallel()
	_, b, claims, _ := twoLoginReplicas(t)
	path := clPath(MeSubscriptionLoginPath, clSub)
	claims.rows[clSub] = "boot-dead"
	if got := b.call(t, http.MethodDelete, path); got != http.StatusNotFound {
		t.Fatalf("cancel of a dead owner's login = %d, want 404", got)
	}
	waitClaim(t, claims, clSub, false)

	claims.rows[clSub] = "boot-dead"
	if got := b.call(t, http.MethodPost, path); got != http.StatusOK {
		t.Fatalf("start over a dead owner's login = %d, want 200", got)
	}
}

func waitClaim(t *testing.T, c *memClaims, id string, want bool) {
	t.Helper()
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		c.mu.Lock()
		_, ok := c.rows[id]
		c.mu.Unlock()
		if ok == want {
			return
		}
	}
	t.Fatalf("claim of %s present = %v, want %v", id, !want, want)
}
