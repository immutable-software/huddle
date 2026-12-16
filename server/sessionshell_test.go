package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5/pgtype"
	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/harness/shellpod"
)

const (
	shellProject = "0f0e0d0c-0b0a-4908-8706-050403020100"
	shellSession = "1f0e0d0c-0b0a-4908-8706-050403020101"
	shellOther   = "2f0e0d0c-0b0a-4908-8706-050403020102"
)

// fakePod is an in-process stand-in for huddle-shell: it checks the bearer
// token, sends status ready, echoes binary frames, records text frames and
// answers ping with pong.
type fakePod struct {
	srv   *httptest.Server
	token string

	mu      sync.Mutex
	texts   []string
	closeAs string // when set, the pod sends this closed reason after the first binary frame
}

func newFakePod(t *testing.T) *fakePod {
	t.Helper()
	p := &fakePod{token: strings.Repeat("t", 40)}
	p.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+p.token {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		ctx := r.Context()
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"status","state":"ready"}`))
		for {
			typ, data, err := c.Read(ctx)
			if err != nil {
				return
			}
			if typ == websocket.MessageBinary {
				_ = c.Write(ctx, websocket.MessageBinary, data)
				p.mu.Lock()
				reason := p.closeAs
				p.mu.Unlock()
				if reason != "" {
					_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"status","state":"closed","reason":"`+reason+`"}`))
					_ = c.Close(websocket.StatusNormalClosure, "")
					return
				}
				continue
			}
			p.mu.Lock()
			p.texts = append(p.texts, string(data))
			p.mu.Unlock()
			if strings.Contains(string(data), `"ping"`) {
				_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"pong"}`))
			}
		}
	}))
	t.Cleanup(p.srv.Close)
	return p
}

func (p *fakePod) sawText(sub string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, s := range p.texts {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

type fakeShellMgr struct {
	pod *fakePod
	err error

	mu     sync.Mutex
	reqs   []shellpod.Request
	closed []string
}

func (m *fakeShellMgr) Ensure(_ context.Context, req shellpod.Request) (shellpod.Endpoint, error) {
	m.mu.Lock()
	m.reqs = append(m.reqs, req)
	m.mu.Unlock()
	if m.err != nil {
		return shellpod.Endpoint{}, m.err
	}
	return shellpod.Endpoint{URL: "ws" + strings.TrimPrefix(m.pod.srv.URL, "http") + "/shell", Token: m.pod.token}, nil
}

func (m *fakeShellMgr) Close(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = append(m.closed, id)
	return nil
}

func (m *fakeShellMgr) closedIDs() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.closed...)
}

type shellRig struct {
	srv     *httptest.Server
	shell   *SessionShellAPI
	mgr     *fakeShellMgr
	pod     *fakePod
	grants  *grants
	logs    bytes.Buffer
	mu      sync.Mutex
	audits  []sqlc.InsertProjectAuditEventParams
	recheck func() int
}

func newShellRig(t *testing.T, opt SessionShellOptions, mut func(*shellRig)) *shellRig {
	t.Helper()
	rig := &shellRig{pod: newFakePod(t), recheck: func() int { return http.StatusOK }}
	rig.mgr = &fakeShellMgr{pod: rig.pod}
	rig.grants = &grants{allowed: map[string]bool{testSub + "|SessionShell|Open": true}}
	if mut != nil {
		mut(rig)
	}
	opt.Log = bufferLogger(&syncWriter{w: &rig.logs, mu: &rig.mu})
	var mgr shellpod.Manager = rig.mgr
	if rig.mgr == nil {
		mgr = nil
	}
	s := newSessionShell(mgr, opt)
	s.session = func(_ context.Context, project, id string) (sqlc.Session, error) {
		var row sqlc.Session
		if project != shellProject {
			return row, errNoSuchSession()
		}
		if err := row.ID.Scan(id); err != nil {
			return row, errNoSuchSession()
		}
		_ = row.ProjectID.Scan(project)
		return row, nil
	}
	s.participant = func(context.Context, sqlc.Session) error { return nil }
	s.may = func(context.Context, pgtype.UUID, Permission) bool { return true }
	s.audit = func(_ context.Context, p sqlc.InsertProjectAuditEventParams) error {
		rig.mu.Lock()
		defer rig.mu.Unlock()
		rig.audits = append(rig.audits, p)
		return nil
	}
	s.recheckFor = func(*http.Request) func(context.Context) int {
		return func(context.Context) int { return rig.recheck() }
	}
	rig.shell = s
	r := NewRouter("t", "0").WithAuth(newMemStore(), rig.grants)
	if err := Register(r, Operation{
		OperationID: "open-session-shell", Method: http.MethodGet, Path: SessionShellPath, Permission: sessionShellOpen,
	}, s.Open); err != nil {
		t.Fatal(err)
	}
	rig.srv = httptest.NewServer(mustBuild(t, r, zap.NewNop()))
	t.Cleanup(rig.srv.Close)
	return rig
}

type syncWriter struct {
	w  *bytes.Buffer
	mu *sync.Mutex
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

func (r *shellRig) url(session string) string {
	return "ws" + strings.TrimPrefix(r.srv.URL, "http") + "/api/v1/projects/" + shellProject + "/sessions/" + session + "/shell"
}

func (r *shellRig) dial(t *testing.T, session, origin string) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	h := http.Header{"Cookie": {SessionCookie + "=" + testSessionID}}
	if origin != "" {
		h.Set("Origin", origin)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, resp, err := websocket.Dial(ctx, r.url(session), &websocket.DialOptions{HTTPHeader: h})
	if c != nil {
		c.SetReadLimit(1 << 20)
		t.Cleanup(func() { c.CloseNow() })
	}
	return c, resp, err
}

func (r *shellRig) dialOK(t *testing.T, session string) *websocket.Conn {
	t.Helper()
	c, _, err := r.dial(t, session, r.srv.URL)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	return c
}

func readFrame(t *testing.T, c *websocket.Conn) (websocket.MessageType, []byte, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return c.Read(ctx)
}

// expectText reads until a text frame containing sub arrives.
func expectText(t *testing.T, c *websocket.Conn, sub string) string {
	t.Helper()
	for i := 0; i < 20; i++ {
		typ, data, err := readFrame(t, c)
		if err != nil {
			t.Fatalf("waiting for %q: %v", sub, err)
		}
		if typ == websocket.MessageText && strings.Contains(string(data), sub) {
			return string(data)
		}
	}
	t.Fatalf("no frame with %q", sub)
	return ""
}

func (r *shellRig) auditList() []sqlc.InsertProjectAuditEventParams {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]sqlc.InsertProjectAuditEventParams(nil), r.audits...)
}

func shellWaitFor(t *testing.T, what string, f func() bool) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if f() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestSessionShellRelaysBothWaysAndAudits(t *testing.T) {
	t.Parallel()
	rig := newShellRig(t, SessionShellOptions{}, nil)
	c := rig.dialOK(t, shellSession)
	expectText(t, c, `"starting"`)
	expectText(t, c, `"ready"`)
	ctx := context.Background()
	if err := c.Write(ctx, websocket.MessageBinary, []byte("ls -la\r")); err != nil {
		t.Fatal(err)
	}
	typ, data, err := readFrame(t, c)
	if err != nil || typ != websocket.MessageBinary || string(data) != "ls -la\r" {
		t.Fatalf("echo = %v %q %v", typ, data, err)
	}
	// Control frames pass through untouched, in both directions.
	if err := c.Write(ctx, websocket.MessageText, []byte(`{"type":"resize","cols":120,"rows":40}`)); err != nil {
		t.Fatal(err)
	}
	if err := c.Write(ctx, websocket.MessageText, []byte(`{"type":"ping"}`)); err != nil {
		t.Fatal(err)
	}
	expectText(t, c, `"pong"`)
	if !rig.pod.sawText(`"cols":120,"rows":40`) {
		t.Fatalf("pod did not see the resize: %v", rig.pod.texts)
	}
	rig.mgr.mu.Lock()
	req := rig.mgr.reqs[0]
	rig.mgr.mu.Unlock()
	if req.ProjectID != shellProject || req.SessionID != shellSession || req.UserID != testSub {
		t.Fatalf("Ensure request = %+v", req)
	}
	_ = c.Close(websocket.StatusNormalClosure, "")
	shellWaitFor(t, "close audit", func() bool { return len(rig.auditList()) == 2 })
	a := rig.auditList()
	if a[0].Kind != "session_shell" || a[0].Action != "open" || a[0].Actor != testSub || !strings.Contains(a[0].Subject, shellSession) {
		t.Fatalf("open audit = %+v", a[0])
	}
	if a[1].Action != "close" || !strings.Contains(a[1].Subject, "client") || !strings.Contains(a[1].Subject, "in 7, out 7") {
		t.Fatalf("close audit = %+v", a[1])
	}
}

func TestSessionShellRefusesWithoutPermission(t *testing.T) {
	t.Parallel()
	rig := newShellRig(t, SessionShellOptions{}, func(r *shellRig) { r.grants.allowed = map[string]bool{} })
	_, resp, err := rig.dial(t, shellSession, rig.srv.URL)
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("dial = %v %v, want 403", resp, err)
	}
	if len(rig.mgr.reqs) != 0 {
		t.Fatal("a pod was asked for without the permission")
	}
}

func TestSessionShellOriginCheck(t *testing.T) {
	t.Parallel()
	rig := newShellRig(t, SessionShellOptions{AllowedOrigins: []string{"https://app.example.com"}}, nil)
	for _, origin := range []string{"", "https://evil.example.com", "null", "http://" + "x.invalid", rig.srv.URL + "/path"} {
		_, resp, err := rig.dial(t, shellSession, origin)
		if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
			t.Errorf("origin %q: %v %v, want 403", origin, resp, err)
		}
	}
	if _, _, err := rig.dial(t, shellSession, "https://app.example.com"); err != nil {
		t.Errorf("allowed origin refused: %v", err)
	}
	if _, _, err := rig.dial(t, shellOther, rig.srv.URL); err != nil {
		t.Errorf("same-origin refused: %v", err)
	}
}

func TestSessionShellOffAnswers404(t *testing.T) {
	t.Parallel()
	rig := newShellRig(t, SessionShellOptions{}, func(r *shellRig) { r.mgr = nil })
	_, resp, err := rig.dial(t, shellSession, rig.srv.URL)
	if err == nil || resp == nil || resp.StatusCode != http.StatusNotFound {
		t.Fatalf("dial = %v %v, want 404", resp, err)
	}
}

func TestSessionShellRevokedMidSessionCloses(t *testing.T) {
	t.Parallel()
	var status struct {
		sync.Mutex
		v int
	}
	status.v = http.StatusOK
	rig := newShellRig(t, SessionShellOptions{Recheck: 30 * time.Millisecond}, nil)
	rig.recheck = func() int { status.Lock(); defer status.Unlock(); return status.v }
	c := rig.dialOK(t, shellSession)
	expectText(t, c, `"ready"`)
	status.Lock()
	status.v = http.StatusForbidden
	status.Unlock()
	expectText(t, c, `"reason":"revoked"`)
	if _, _, err := readFrame(t, c); err == nil {
		t.Fatal("the socket stayed open after revocation")
	}
	shellWaitFor(t, "pod close", func() bool { ids := rig.mgr.closedIDs(); return len(ids) == 1 && ids[0] == shellSession })
	shellWaitFor(t, "close audit", func() bool { a := rig.auditList(); return len(a) == 2 && strings.Contains(a[1].Subject, "revoked") })
}

func TestSessionShellSessionDeletedCloses(t *testing.T) {
	t.Parallel()
	rig := newShellRig(t, SessionShellOptions{Recheck: 30 * time.Millisecond}, nil)
	rig.recheck = func() int { return http.StatusNotFound }
	c := rig.dialOK(t, shellSession)
	expectText(t, c, `"reason":"session_deleted"`)
}

func TestSessionShellLimits(t *testing.T) {
	t.Parallel()
	rig := newShellRig(t, SessionShellOptions{PerUser: 1}, nil)
	first := rig.dialOK(t, shellSession)
	expectText(t, first, `"ready"`)
	// Another session of the same person is over the per-person limit.
	_, resp, err := rig.dial(t, shellOther, rig.srv.URL)
	if err == nil || resp == nil || resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("second session = %v %v, want 429", resp, err)
	}
	// The same session again displaces the first connection.
	second := rig.dialOK(t, shellSession)
	expectText(t, second, `"ready"`)
	expectText(t, first, `"reason":"displaced"`)
}

func TestSessionShellTotalLimit(t *testing.T) {
	t.Parallel()
	rig := newShellRig(t, SessionShellOptions{PerUser: 5, Total: 1}, nil)
	c := rig.dialOK(t, shellSession)
	expectText(t, c, `"ready"`)
	_, resp, err := rig.dial(t, shellOther, rig.srv.URL)
	if err == nil || resp == nil || resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("over total = %v %v, want 429", resp, err)
	}
}

func TestSessionShellPodEndReasonReachesBrowser(t *testing.T) {
	t.Parallel()
	rig := newShellRig(t, SessionShellOptions{}, nil)
	rig.pod.closeAs = "exited"
	c := rig.dialOK(t, shellSession)
	expectText(t, c, `"ready"`)
	_ = c.Write(context.Background(), websocket.MessageBinary, []byte("exit\r"))
	got := expectText(t, c, `"closed"`)
	var f struct{ Reason string }
	_ = json.Unmarshal([]byte(got), &f)
	if f.Reason != "exited" {
		t.Fatalf("closed frame = %s", got)
	}
	shellWaitFor(t, "close audit", func() bool { a := rig.auditList(); return len(a) == 2 && strings.Contains(a[1].Subject, "exited") })
}

func TestSessionShellUnavailableAndMaxAge(t *testing.T) {
	t.Parallel()
	rig := newShellRig(t, SessionShellOptions{}, nil)
	rig.mgr.err = errors.New("shell cap reached")
	c := rig.dialOK(t, shellSession)
	expectText(t, c, `"reason":"unavailable"`)
	if n := len(rig.auditList()); n != 0 {
		t.Fatalf("audit rows for a shell that never opened: %d", n)
	}

	rig2 := newShellRig(t, SessionShellOptions{MaxAge: 80 * time.Millisecond}, nil)
	c2 := rig2.dialOK(t, shellSession)
	expectText(t, c2, `"reason":"max_age"`)
}

func TestSessionShellNothingTypedReachesLogsOrAudit(t *testing.T) {
	t.Parallel()
	rig := newShellRig(t, SessionShellOptions{}, nil)
	c := rig.dialOK(t, shellSession)
	expectText(t, c, `"ready"`)
	const marker = "hunter2-TOPSECRET-marker"
	if err := c.Write(context.Background(), websocket.MessageBinary, []byte("echo "+marker+"\r")); err != nil {
		t.Fatal(err)
	}
	if _, data, err := readFrame(t, c); err != nil || !strings.Contains(string(data), marker) {
		t.Fatalf("echo: %q %v", data, err)
	}
	_ = c.Close(websocket.StatusNormalClosure, "")
	shellWaitFor(t, "close audit", func() bool { return len(rig.auditList()) == 2 })
	shellWaitFor(t, "close log", func() bool {
		rig.mu.Lock()
		defer rig.mu.Unlock()
		return strings.Contains(rig.logs.String(), "session shell closed")
	})
	rig.mu.Lock()
	defer rig.mu.Unlock()
	if strings.Contains(rig.logs.String(), marker) {
		t.Fatal("terminal bytes reached the log")
	}
	for _, a := range rig.audits {
		if strings.Contains(a.Subject, marker) {
			t.Fatal("terminal bytes reached the audit")
		}
	}
}

func TestSessionShellAuditFailureRefusesTheShell(t *testing.T) {
	t.Parallel()
	rig := newShellRig(t, SessionShellOptions{}, nil)
	rig.shell.audit = func(context.Context, sqlc.InsertProjectAuditEventParams) error { return errors.New("db down") }
	c := rig.dialOK(t, shellSession)
	expectText(t, c, `"reason":"audit_failed"`)
}

func TestSessionShellOversizeInputCloses(t *testing.T) {
	t.Parallel()
	rig := newShellRig(t, SessionShellOptions{}, nil)
	c := rig.dialOK(t, shellSession)
	expectText(t, c, `"ready"`)
	_ = c.Write(context.Background(), websocket.MessageBinary, make([]byte, shellMaxInputFrame+1))
	for i := 0; i < 5; i++ {
		if _, _, err := readFrame(t, c); err != nil {
			return
		}
	}
	t.Fatal("an input frame over 64 KiB did not close the socket")
}

// A displacement notice ends the local socket only when it names another
// socket that registered before it (no database: the handler's logic).
func TestShellLimitsDisplace(t *testing.T) {
	t.Parallel()
	l := &shellLimits{conns: map[string]*shellEntry{}}
	var reasons []string
	e, _, ok := l.acquire("u1", "s1", 2, 4, func(r string) { reasons = append(reasons, r) })
	if !ok {
		t.Fatal("refused")
	}
	l.displace("u1", "s1", e.id, e.at.Add(time.Second))     // its own notice
	l.displace("u1", "s1", "other", e.at.Add(-time.Second)) // older than the socket
	l.displace("u2", "s1", "other", e.at.Add(time.Second))  // another person
	l.displace("u1", "s2", "other", e.at.Add(time.Second))  // another shell
	if len(reasons) != 0 {
		t.Fatalf("ended by %v", reasons)
	}
	l.displace("u1", "s1", "other", e.at.Add(time.Second))
	if len(reasons) != 1 || reasons[0] != "displaced" {
		t.Fatalf("not displaced: %v", reasons)
	}
}
