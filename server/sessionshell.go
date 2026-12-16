package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/jackc/pgx/v5/pgtype"
	"go.uber.org/zap"

	coreserver "github.com/andrewmyhre/go-web-base/core/server"

	"github.com/andrewmyhre/huddle/db"
	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/harness/shellpod"
)

// The session shell route (IMM-3407, plan row 6 of docs/design/session-shell.md,
// epic IMM-3396).
//
//	GET /api/v1/projects/{projectID}/sessions/{sessionID}/shell
//
// A WebSocket upgrade. The route authenticates the signed-in person (cookie
// only: every token kind is refused), holds them to SessionShell: Open in the
// project, AgentConversations: Read and the session's write rule (the starter,
// a joined participant or a Project Manager), checks the Origin, asks the
// shellpod.Manager for the session's shell (starting it when needed) and
// relays the browser to the pod's huddle-shell server (docs/session-shell-server.md),
// frame for frame:
//
//   - binary frames are terminal bytes, both ways;
//   - text frames are JSON control: from the browser resize, pause, resume and
//     ping; from the server status (starting, from this route, then ready and
//     closed with a reason) and pong.
//
// The route adds no frame of its own except {"type":"status","state":"starting"}
// before the pod is ready and, when this route (not the pod) ends the
// connection, {"type":"status","state":"closed","reason":R} with R one of
// unavailable, pod_unreachable, audit_failed, revoked, session_deleted,
// recheck_failed, max_age, keepalive, write_timeout, shutdown or displaced.
//
// Terminal bytes are never logged, audited or stored: the log and the audit
// carry ids, reasons, durations and byte counts only.
//
// Backpressure: each direction is one goroutine that reads a message only
// after the previous one was written, so a slow reader slows its writer all
// the way to the pty and memory holds at most one message per direction (64
// KiB). A write that makes no progress for 30 seconds ends the connection.

const (
	// SessionShellPath is the route (the /sessions family only: the shell is
	// newer than the /conversations names).
	SessionShellPath = SessionPath + "/shell"

	shellMaxInputFrame   = 64 << 10
	shellMaxControlFrame = 4 << 10
	shellMaxOutputFrame  = 64 << 10

	defaultShellPerUser   = 2
	defaultShellTotal     = 4
	defaultShellMaxAge    = 8 * time.Hour
	defaultShellRecheck   = 60 * time.Second
	defaultShellPing      = 25 * time.Second
	defaultShellPingWait  = 10 * time.Second
	defaultShellWrite     = 30 * time.Second
	defaultShellEnsure    = 100 * time.Second
	defaultShellDial      = 15 * time.Second
	defaultShellRecheckOK = 3 // consecutive unreadable rechecks tolerated
)

// SessionShellOptions tunes a SessionShellAPI. A zero field takes the design's
// default; the others are test seams or deployment values.
type SessionShellOptions struct {
	// AllowedOrigins are extra origins (scheme://host) a browser may open the
	// shell from, besides the request's own host (the same-origin case).
	AllowedOrigins []string
	// PerUser and Total cap open shells (design: 2 per user, 4 at once).
	PerUser, Total int
	// MaxAge, Recheck, Ping, PingWait, Write, Ensure and Dial are durations.
	MaxAge, Recheck, Ping, PingWait, Write, Ensure, Dial time.Duration
	// Log is the logger; nil logs nothing.
	Log *zap.Logger
}

// SessionShellAPI serves the route. A nil Manager means the feature is off:
// the route answers 404.
type SessionShellAPI struct {
	mgr  shellpod.Manager
	opt  SessionShellOptions
	log  *zap.Logger
	lim  *shellLimits
	live atomic.Int64
	// notify announces displacements to the other replicas; nil: one replica.
	notify shellListener

	// session, participant, may and audit are SessionAPI's, as fields so a
	// test can supply them without Postgres.
	session     func(ctx context.Context, project, id string) (sqlc.Session, error)
	participant func(ctx context.Context, row sqlc.Session) error
	may         func(ctx context.Context, project pgtype.UUID, perm Permission) bool
	orgOf       func(ctx context.Context, project string) string
	audit       func(ctx context.Context, p sqlc.InsertProjectAuditEventParams) error
	stop        func() <-chan struct{}

	// reauth re-authorizes the original credentials on the recheck tick
	// (NewShellReauth); recheckFor is what tests replace.
	reauth     http.Handler
	recheckFor func(r *http.Request) func(context.Context) int
}

type shellAuditer interface {
	InsertProjectAuditEvent(ctx context.Context, arg sqlc.InsertProjectAuditEventParams) error
}

// NewSessionShell builds the route's handler over the session API. mgr may be
// nil (the feature is off).
func NewSessionShell(api *SessionAPI, mgr shellpod.Manager, opt SessionShellOptions) *SessionShellAPI {
	s := newSessionShell(mgr, opt)
	s.session = api.session
	s.participant = api.requireParticipant
	s.may = api.mayInProject
	s.audit = func(ctx context.Context, p sqlc.InsertProjectAuditEventParams) error {
		a, ok := api.q.(shellAuditer)
		if !ok {
			return fmt.Errorf("session shell audit: no audit store")
		}
		return a.InsertProjectAuditEvent(ctx, p)
	}
	s.orgOf = func(ctx context.Context, project string) string {
		var id pgtype.UUID
		if id.Scan(project) != nil {
			return ""
		}
		p, err := api.q.GetProject(ctx, id)
		if err != nil {
			return ""
		}
		return uuidString(p.OrganizationID)
	}
	s.stop = api.runner.stopSignal
	return s
}

func newSessionShell(mgr shellpod.Manager, opt SessionShellOptions) *SessionShellAPI {
	if opt.PerUser <= 0 {
		opt.PerUser = defaultShellPerUser
	}
	if opt.Total <= 0 {
		opt.Total = defaultShellTotal
	}
	for p, d := range map[*time.Duration]time.Duration{
		&opt.MaxAge: defaultShellMaxAge, &opt.Recheck: defaultShellRecheck, &opt.Ping: defaultShellPing,
		&opt.PingWait: defaultShellPingWait, &opt.Write: defaultShellWrite, &opt.Ensure: defaultShellEnsure,
		&opt.Dial: defaultShellDial,
	} {
		if *p <= 0 {
			*p = d
		}
	}
	log := opt.Log
	if log == nil {
		log = zap.NewNop()
	}
	s := &SessionShellAPI{mgr: mgr, opt: opt, log: log, lim: &shellLimits{conns: map[string]*shellEntry{}}}
	s.orgOf = func(context.Context, string) string { return "" }
	s.recheckFor = func(r *http.Request) func(context.Context) int { return recheckWith(r, s.reauth) }
	return s
}

// shellLimits counts the open sockets of this process: at most one per
// (person, session), at most perUser sessions per person and total in all.
// The shells themselves are counted from the cluster (kube.ShellManager), so
// the limits on shells are exact across replicas; this is the guard on the
// sockets of one replica, and a socket for a shell another replica already
// holds displaces over NOTIFY (shellDisplaceChannel).
type shellLimits struct {
	mu    sync.Mutex
	conns map[string]*shellEntry // user + "\x00" + session
}

type shellEntry struct {
	user   string
	id     string    // unique per socket
	at     time.Time // when it registered
	cancel func(reason string)
}

// acquire registers a connection for (user, session). A second one for the
// same pair displaces the first (it is told so). It reports false at a cap.
func (l *shellLimits) acquire(user, session string, perUser, total int, cancel func(string)) (e *shellEntry, release func(), ok bool) {
	l.mu.Lock()
	key := user + "\x00" + session
	old := l.conns[key]
	if old == nil {
		n := 0
		for _, c := range l.conns {
			if c.user == user {
				n++
			}
		}
		if n >= perUser || len(l.conns) >= total {
			l.mu.Unlock()
			return nil, nil, false
		}
	}
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	e = &shellEntry{user: user, id: hex.EncodeToString(b), at: time.Now(), cancel: cancel}
	l.conns[key] = e
	l.mu.Unlock()
	if old != nil {
		old.cancel("displaced")
	}
	var once sync.Once
	return e, func() {
		once.Do(func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			if l.conns[key] == e {
				delete(l.conns, key)
			}
		})
	}, true
}

// displace ends this process's socket for (user, session) when it is not the
// socket id and registered before at (a socket another replica announced). A
// socket that registered after the announcement is newer and stays.
func (l *shellLimits) displace(user, session, id string, at time.Time) {
	l.mu.Lock()
	e := l.conns[user+"\x00"+session]
	l.mu.Unlock()
	if e != nil && e.id != id && e.at.Before(at) {
		e.cancel("displaced")
	}
}

// shellDisplaceChannel is the NOTIFY channel on which a replica announces a
// new socket for a shell, so the replica holding the old one closes it
// ("one socket per shell" across replicas, IMM-3459). The payload names the
// socket and when it opened; the handler is idempotent, and a lost
// notification leaves two sockets until one ends (NOTIFY is lossy by design).
const shellDisplaceChannel = "shell_displace"

type shellDisplacePayload struct {
	User    string `json:"u"`
	Session string `json:"s"`
	ID      string `json:"i"`
	At      int64  `json:"t"` // unix nanoseconds
}

// shellListener is the process's one db.Listener as the route uses it.
type shellListener interface {
	Subscribe(channel string, h db.NotifyHandler)
	Notify(ctx context.Context, channel, payload string) error
}

// WithListener makes sockets displace across replicas over l, the process's
// shared LISTEN connection (it never opens one of its own). Call it before
// the listener runs.
func (s *SessionShellAPI) WithListener(l shellListener) *SessionShellAPI {
	s.notify = l
	l.Subscribe(shellDisplaceChannel, func(_ context.Context, payloads []string) error {
		for _, raw := range payloads {
			var p shellDisplacePayload
			if json.Unmarshal([]byte(raw), &p) == nil && p.User != "" && p.Session != "" {
				s.lim.displace(p.User, p.Session, p.ID, time.Unix(0, p.At))
			}
		}
		return nil
	})
	return s
}

// announce tells the other replicas that socket e now holds (user, session).
func (s *SessionShellAPI) announce(session string, e *shellEntry) {
	if s.notify == nil {
		return
	}
	b, _ := json.Marshal(shellDisplacePayload{User: e.user, Session: session, ID: e.id, At: e.at.UnixNano()})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := s.notify.Notify(ctx, shellDisplaceChannel, string(b)); err != nil {
		s.log.Warn("session shell displace notice failed", zap.String("scope", "session-shell"), zap.String("session_id", session), zap.Error(err))
	}
}

// shellHolder is the manager's socket heartbeat (kube.ShellManager.Hold).
type shellHolder interface {
	Hold(req shellpod.Request) func()
}

// SessionShellInput is the request of the shell route.
type SessionShellInput struct {
	ProjectID string `path:"projectID" doc:"The project's id or its slug."`
	SessionID string `path:"sessionID" format:"uuid" doc:"Session id."`
	Origin    string `header:"Origin" doc:"The page's origin; it must be this server's own or an allowed one (403 otherwise, and 403 without one)."`
	UserAgent string `header:"User-Agent"`

	host string // the request's Host, set by Resolve
}

// Resolve records the request's Host for the origin check.
func (i *SessionShellInput) Resolve(ctx huma.Context) []error {
	i.host = ctx.Host()
	return nil
}

// SessionShellOutput is the upgrade's (empty) response.
type SessionShellOutput struct{}

// originAllowed reports whether origin may open a shell on a server reached as
// host: the same host, or an allowed origin. An absent or malformed origin is
// refused (a browser always sends one on a WebSocket handshake).
func (s *SessionShellAPI) originAllowed(origin, host string) bool {
	u, err := url.Parse(origin)
	if err != nil || origin == "" || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || (u.Path != "" && u.Path != "/") {
		return false
	}
	if strings.EqualFold(u.Host, host) {
		return true
	}
	for _, a := range s.opt.AllowedOrigins {
		if strings.EqualFold(strings.TrimSuffix(a, "/"), u.Scheme+"://"+u.Host) {
			return true
		}
	}
	return false
}

// Open is GET .../sessions/{sessionID}/shell.
func (s *SessionShellAPI) Open(ctx context.Context, in *SessionShellInput) (*huma.StreamResponse, error) {
	if s.mgr == nil {
		return nil, huma.Error404NotFound("session shells are not enabled on this server")
	}
	// Never a token: the guard already refuses every token kind (no token role
	// holds SessionShell: Open); this is the second lock.
	if err := refuseToken(ctx, "a session shell"); err != nil {
		return nil, err
	}
	sess, ok := SessionFromContext(ctx)
	if !ok {
		return nil, huma.Error401Unauthorized("not signed in")
	}
	if !s.originAllowed(in.Origin, in.host) {
		return nil, huma.Error403Forbidden("the shell may only be opened from this site")
	}
	row, err := s.check(ctx, in.ProjectID, in.SessionID)
	if err != nil {
		return nil, err
	}
	if s.reauth == nil && s.recheckFor == nil {
		return nil, huma.Error503ServiceUnavailable("session shells are not configured on this server")
	}
	id := uuidString(row.ID)
	// ctl is what ends the connection from outside (displaced, shutdown).
	c := &shellConn{s: s, user: sess.UserID, project: uuidString(row.ProjectID), session: id, ua: in.UserAgent, done: make(chan struct{})}
	e, release, ok := s.lim.acquire(sess.UserID, id, s.opt.PerUser, s.opt.Total, c.finish)
	if !ok {
		return nil, huma.Error429TooManyRequests("too many open session shells; close one and retry")
	}
	s.announce(id, e)
	return &huma.StreamResponse{Body: func(hctx huma.Context) {
		defer release()
		r, w := humachi.Unwrap(hctx)
		c.run(r, w)
	}}, nil
}

// check is the authorization the route and its re-check share: the session in
// the project, AgentConversations: Read, and the session's write rule.
func (s *SessionShellAPI) check(ctx context.Context, project, session string) (sqlc.Session, error) {
	row, err := s.session(ctx, project, session)
	if err != nil {
		return row, err
	}
	if !s.may(ctx, row.ProjectID, sessionsReadPermission) {
		return row, huma.Error403Forbidden("a session shell needs " + sessionsReadPermission.String() + " in the project")
	}
	if err := s.participant(ctx, row); err != nil {
		return row, err
	}
	return row, nil
}

// shellConn is one browser connection.
type shellConn struct {
	s       *SessionShellAPI
	user    string
	project string
	session string
	ua      string

	wg       sync.WaitGroup
	once     sync.Once
	done     chan struct{}
	reason   string
	podFrame atomic.Value // string: the reason of a closed status the pod sent

	in, out atomic.Int64
}

// finish ends the connection once, with reason.
func (c *shellConn) finish(reason string) {
	c.once.Do(func() {
		c.reason = reason
		close(c.done)
	})
}

func (c *shellConn) client() string {
	ua := strings.ToLower(c.ua)
	for _, m := range []string{"mobi", "android", "iphone", "ipad"} {
		if strings.Contains(ua, m) {
			return "phone"
		}
	}
	return "desktop"
}

func statusFrame(state, reason string) []byte {
	m := map[string]string{"type": "status", "state": state}
	if reason != "" {
		m["reason"] = reason
	}
	b, _ := json.Marshal(m)
	return b
}

func (c *shellConn) run(r *http.Request, w http.ResponseWriter) {
	s := c.s
	// The origin was checked above; the library's own check would compare
	// only hosts, so it is off to avoid a second, different rule.
	bc, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	bc.SetReadLimit(shellMaxInputFrame)
	start := time.Now()
	// The Closed frame the route sends and the close code depend on who ended it.
	var pc *websocket.Conn
	opened := false
	defer func() {
		c.finish("client")
		reason := c.reason
		if pr, _ := c.podFrame.Load().(string); pr != "" {
			reason = pr
		} else {
			wctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = bc.Write(wctx, websocket.MessageText, statusFrame("closed", reason))
			cancel()
		}
		code := websocket.StatusNormalClosure
		if reason == "shutdown" {
			code = websocket.StatusGoingAway
		}
		_ = bc.Close(code, closeText(reason))
		if pc != nil {
			_ = pc.Close(websocket.StatusNormalClosure, "")
		}
		c.wg.Wait()
		if opened {
			c.auditClose(reason, time.Since(start))
		}
		s.log.Info("session shell closed", zap.String("scope", "session-shell"), zap.String("session_id", c.session),
			zap.String("user", c.user), zap.String("reason", reason), zap.Duration("duration", time.Since(start)),
			zap.Int64("bytes_in", c.in.Load()), zap.Int64("bytes_out", c.out.Load()))
	}()

	ctl := context.Background()
	_ = bc.Write(ctl, websocket.MessageText, statusFrame("starting", ""))

	ectx, cancel := context.WithTimeout(ctl, s.opt.Ensure)
	ep, err := s.mgr.Ensure(ectx, shellpod.Request{ProjectID: c.project, SessionID: c.session, UserID: c.user, OrgID: s.orgOf(ctl, c.project)})
	cancel()
	if err != nil {
		s.log.Warn("session shell unavailable", zap.String("scope", "session-shell"), zap.String("session_id", c.session), zap.Error(err))
		c.finish("unavailable")
		return
	}
	if h, ok := s.mgr.(shellHolder); ok {
		// The socket heartbeat: the pod's last-attached annotation is
		// refreshed while this socket is open, so no replica's idle sweep
		// reaps a shell someone is typing in.
		defer h.Hold(shellpod.Request{ProjectID: c.project, SessionID: c.session, UserID: c.user})()
	}
	dctx, cancel := context.WithTimeout(ctl, s.opt.Dial)
	pc, _, err = websocket.Dial(dctx, ep.URL, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + ep.Token}}})
	cancel()
	if err != nil {
		pc = nil
		s.log.Warn("session shell pod unreachable", zap.String("scope", "session-shell"), zap.String("session_id", c.session), zap.Error(err))
		c.finish("pod_unreachable")
		return
	}
	pc.SetReadLimit(shellMaxOutputFrame)
	if err := c.auditOpen(); err != nil {
		s.log.Error("session shell audit failed", zap.String("scope", "session-shell"), zap.String("session_id", c.session), zap.Error(err))
		c.finish("audit_failed")
		return
	}
	opened = true
	s.live.Add(1)
	defer s.live.Add(-1)
	s.log.Info("session shell opened", zap.String("scope", "session-shell"), zap.String("session_id", c.session),
		zap.String("user", c.user), zap.String("client", c.client()))

	recheck := s.recheckFor(r)
	c.wg.Add(3)
	go func() { defer c.wg.Done(); c.up(bc, pc) }()
	go func() { defer c.wg.Done(); c.down(bc, pc) }()
	go func() { defer c.wg.Done(); c.watch(bc, recheck) }()
	// The deferred close above ends both sockets, which unblocks the
	// readers, and then waits for them.
	<-c.done
}

// closeText is a WebSocket close reason (123 bytes at most).
func closeText(reason string) string {
	if len(reason) > 100 {
		return reason[:100]
	}
	return reason
}

// up relays the browser's frames to the pod: terminal input and control. A
// frame is read only after the last one was written.
func (c *shellConn) up(bc, pc *websocket.Conn) {
	for {
		typ, data, err := bc.Read(context.Background())
		if err != nil {
			c.finish("client")
			return
		}
		if typ == websocket.MessageText && len(data) > shellMaxControlFrame {
			c.finish("client")
			_ = bc.Close(websocket.StatusMessageTooBig, "control frame too large")
			return
		}
		if typ == websocket.MessageBinary {
			c.in.Add(int64(len(data)))
		}
		wctx, cancel := context.WithTimeout(context.Background(), c.s.opt.Write)
		err = pc.Write(wctx, typ, data)
		cancel()
		if err != nil {
			c.finish("pod_write_failed")
			return
		}
	}
}

// down relays the pod's frames to the browser, parsing only its small text
// frames (status, pong) to learn why the pod ended.
func (c *shellConn) down(bc, pc *websocket.Conn) {
	for {
		typ, data, err := pc.Read(context.Background())
		if err != nil {
			c.finish("pod_closed")
			return
		}
		if typ == websocket.MessageBinary {
			c.out.Add(int64(len(data)))
		} else if len(data) <= 512 {
			var f struct {
				Type, State, Reason string
			}
			if json.Unmarshal(data, &f) == nil && f.Type == "status" && f.State == "closed" {
				if f.Reason == "" {
					f.Reason = "closed"
				}
				c.podFrame.Store(f.Reason)
			}
		}
		wctx, cancel := context.WithTimeout(context.Background(), c.s.opt.Write)
		err = bc.Write(wctx, typ, data)
		cancel()
		if err != nil {
			c.finish("write_timeout")
			return
		}
	}
}

// watch pings the browser, re-checks the credentials and ends the shell at
// its maximum age or when the server shuts down.
func (c *shellConn) watch(bc *websocket.Conn, recheck func(context.Context) int) {
	s := c.s
	// replica-unsafe: IMM-3459 displacement and socket counts are per process, so one shell can have two attached sockets
	ping, rech := time.NewTicker(s.opt.Ping), time.NewTicker(s.opt.Recheck)
	defer ping.Stop()
	defer rech.Stop()
	age := time.NewTimer(s.opt.MaxAge)
	defer age.Stop()
	var stop <-chan struct{}
	if s.stop != nil {
		stop = s.stop()
	}
	bad := 0
	for {
		select {
		case <-c.done:
			return
		case <-stop:
			c.finish("shutdown")
			return
		case <-age.C:
			c.finish("max_age")
			return
		case <-ping.C:
			pctx, cancel := context.WithTimeout(context.Background(), s.opt.PingWait)
			err := bc.Ping(pctx)
			cancel()
			if err != nil {
				c.finish("keepalive")
				return
			}
		case <-rech.C:
			switch st := recheck(context.Background()); {
			case st == http.StatusOK:
				bad = 0
			case st == http.StatusUnauthorized || st == http.StatusForbidden:
				c.closePod("revoked")
				return
			case st == http.StatusNotFound:
				c.closePod("session_deleted")
				return
			default:
				if bad++; bad >= defaultShellRecheckOK {
					c.finish("recheck_failed")
					return
				}
			}
		}
	}
}

// closePod ends the connection and deletes the session's shell pod: the
// person lost the right to it, or the session is gone.
func (c *shellConn) closePod(reason string) {
	c.finish(reason)
	cctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := c.s.mgr.Close(cctx, c.session); err != nil {
		c.s.log.Warn("session shell pod close failed", zap.String("scope", "session-shell"), zap.String("session_id", c.session), zap.Error(err))
	}
}

func (c *shellConn) auditOpen() error {
	return c.writeAudit("open", fmt.Sprintf("session %s: %s", c.session, c.client()))
}

func (c *shellConn) auditClose(reason string, d time.Duration) {
	subject := fmt.Sprintf("session %s: %s, %ds, in %d, out %d", c.session, reason, int64(d.Seconds()), c.in.Load(), c.out.Load())
	if err := c.writeAudit("close", subject); err != nil {
		c.s.log.Warn("session shell close audit failed", zap.String("scope", "session-shell"), zap.String("session_id", c.session), zap.Error(err))
	}
}

func (c *shellConn) writeAudit(action, subject string) error {
	var project pgtype.UUID
	if err := project.Scan(c.project); err != nil {
		return err
	}
	id, err := newUUID()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if len(subject) > 200 {
		subject = subject[:200]
	}
	return c.s.audit(ctx, sqlc.InsertProjectAuditEventParams{ID: id, ProjectID: project, Actor: c.user, Kind: "session_shell", Action: action, Subject: subject})
}

// NewShellReauth gives s the handler its re-check replays the credentials
// through (the stream's pattern, NewStreamReauth): a router of its own over
// the same Access, with this route's path, permission and checks, whose
// handler answers 200 with nothing.
func NewShellReauth(a *Access, sessions SessionStore, s *SessionShellAPI) error {
	core := coreserver.NewRouter("reauth", "0").
		WithResources(resourceRegistry()).
		WithGuard(a.Guard()).
		WithMiddleware(a.Middleware()...)
	if sessions != nil {
		core = core.WithAuth(sessions, nil, SessionCookie)
	}
	r := Adopt(core, a)
	if err := Register(r, Operation{
		OperationID: "reauth-session-shell", Method: http.MethodGet, Path: SessionShellPath,
		Permission: sessionShellOpen,
	}, s.reauthHandler); err != nil {
		return err
	}
	h, err := r.Build(reauthLog(a.g.log))
	if err != nil {
		return err
	}
	s.reauth = h
	return nil
}

func (s *SessionShellAPI) reauthHandler(ctx context.Context, in *SessionShellInput) (*huma.StreamResponse, error) {
	if err := refuseToken(ctx, "a session shell"); err != nil {
		return nil, err
	}
	if _, err := s.check(ctx, in.ProjectID, in.SessionID); err != nil {
		return nil, err
	}
	return &huma.StreamResponse{Body: func(huma.Context) {}}, nil
}

// sessionShellOpen is the route's permission.
var sessionShellOpen = InProject(Permission{Resource: SessionShell, Verb: Open})
