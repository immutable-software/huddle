package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// Forwarding a run request to the replica that owns the run (IMM-3456, epic
// IMM-3447, docs/design/multiple-replicas.md part 1c, plan row P7a; owner
// decision 2026-12-16: forward, no ingress affinity).
//
// A run lives in one API process (A5). The session row names it
// (owner_boot_id, IMM-3450) and the replica registry says where it is
// (Replica.Address). A request that needs the run and lands on another
// replica is reverse proxied to the owner, which answers as it would have for
// a client that reached it directly. The forwarder is a plain HTTP
// middleware that runs before the route (so the body is still unread and
// streams through), and it only moves bytes: the request keeps its cookie and
// Authorization header, and the owner authenticates and authorizes it again,
// so forwarding grants nothing.
//
// Loop guard: the forwarded request carries HopHeader. A request that arrives
// with it is never forwarded again; if the session is not owned here either,
// the answer is 409 (the run moved; try again), never a second hop.
//
// A dead owner (no live registry row) is answered 409 with today's "try
// again" wording. Takeover of its sessions is the owner-scoped sweep of P6:
// within about 40 seconds the row is interrupted and the next message resumes
// it on a live replica.
//
// P7b converts the other callers by adding their routes to ForwardRoutes (a
// template per route, no handler change), or by calling Forward directly.

// HopHeader marks a request a replica already forwarded.
const HopHeader = "X-Huddle-Hop"

// PeerHeader carries the connection peer (host:port) the forwarding replica
// saw. The owner restores it as RemoteAddr, but only on a hop whose own peer
// is a live replica, so a client cannot set it.
const PeerHeader = "X-Huddle-Peer"

// ForwardRoutes are the routes the forwarder moves to the owning replica: the
// method and the path template, with the session id in a {conversationID} or
// {sessionID} segment. Each is served under /conversations and under the
// /sessions alias. P7a converted send message; P7b (IMM-3457) converts every
// route that acts on the run and used to answer 409 "on another server":
// stop, cancel turn, compact, agent dismiss, permission, always allow and
// question answers, permission mode, goal, the queued message actions, model
// and image changes, restart, delete, and the single session read.
var ForwardRoutes = forwardBoth(
	ForwardRoute{http.MethodPost, ConversationMessagesPath},
	ForwardRoute{http.MethodGet, ConversationPath},
	ForwardRoute{http.MethodDelete, ConversationPath},
	ForwardRoute{http.MethodPost, ConversationStopPath},
	ForwardRoute{http.MethodPost, ConversationResumePath},
	ForwardRoute{http.MethodPost, ConversationRestartPath},
	ForwardRoute{http.MethodPost, ConversationCancelTurnPath},
	ForwardRoute{http.MethodPost, ConversationCompactPath},
	ForwardRoute{http.MethodPost, ConversationAgentDismissPath},
	ForwardRoute{http.MethodPost, ConversationPermissionPath},
	ForwardRoute{http.MethodPost, ConversationAlwaysAllowPath},
	ForwardRoute{http.MethodPost, ConversationQuestionPath},
	ForwardRoute{http.MethodPut, ConversationPermissionModePath},
	ForwardRoute{http.MethodPut, ConversationGoalPath},
	ForwardRoute{http.MethodDelete, ConversationGoalPath},
	ForwardRoute{http.MethodPost, ConversationGoalProposalApprovePath},
	ForwardRoute{http.MethodPost, ConversationGoalProposalRejectPath},
	ForwardRoute{http.MethodPost, ConversationMessageProcessNextPath},
	ForwardRoute{http.MethodPost, ConversationMessageSendNowPath},
	ForwardRoute{http.MethodPost, ConversationMessageCancelPath},
	ForwardRoute{http.MethodPost, ConversationMessageRedirectPath},
	ForwardRoute{http.MethodPut, ConversationModelPath},
	ForwardRoute{http.MethodPut, ConversationImagePath},
)

// forwardBoth lists each route under /conversations and under /sessions.
func forwardBoth(rs ...ForwardRoute) []ForwardRoute {
	out := make([]ForwardRoute, 0, 2*len(rs))
	for _, r := range rs {
		out = append(out, r, ForwardRoute{r.Method, SessionsPathOf(r.Path)})
	}
	return out
}

// ForwardRoute is one route the forwarder serves.
type ForwardRoute struct {
	Method string
	// Path is a route template such as ConversationMessagesPath.
	Path string
}

// ownerSessionReader is the part of the store the forwarder reads.
type ownerSessionReader interface {
	GetSession(ctx context.Context, id pgtype.UUID) (sqlc.Session, error)
}

// replicaDirectory says which replicas are alive and where they are.
type replicaDirectory interface {
	Live(ctx context.Context) ([]Replica, error)
}

// Forwarder reverse proxies run requests to the owning replica.
type Forwarder struct {
	q      ownerSessionReader
	dir    replicaDirectory
	self   string
	local  func(sessionID string) bool
	routes []ForwardRoute
	proxy  *httputil.ReverseProxy
	log    *zap.Logger
}

// NewForwarder builds a forwarder. local says whether this process holds the
// session's run (SessionAPI.HasRun); a session with a run here is never
// forwarded, whatever its row says.
func NewForwarder(q ownerSessionReader, dir replicaDirectory, local func(sessionID string) bool, log *zap.Logger) *Forwarder {
	if log == nil {
		log = zap.NewNop()
	}
	f := &Forwarder{q: q, dir: dir, self: BootID(), local: local, routes: ForwardRoutes, log: log}
	f.proxy = &httputil.ReverseProxy{
		// The target is set per request in Forward, from the registry.
		Rewrite: func(pr *httputil.ProxyRequest) {
			target := pr.In.Context().Value(forwardTargetKey{}).(*url.URL)
			pr.Out.URL.Scheme = target.Scheme
			pr.Out.URL.Host = target.Host
			// The Host the client used stays, so origin checks match.
			pr.Out.Host = pr.In.Host
			// Rewrite drops the client's own forwarding headers (and a
			// ReverseProxy with Rewrite sets none), so carry them to the
			// owner: the proxy chain in front of this replica (ingress)
			// told it who the client is, and the owner must see the same.
			for _, h := range []string{"X-Forwarded-For", "X-Forwarded-Proto", "X-Forwarded-Host", "X-Real-Ip"} {
				if v := pr.In.Header.Values(h); len(v) > 0 {
					pr.Out.Header[http.CanonicalHeaderKey(h)] = append([]string(nil), v...)
				}
			}
			// SetXForwarded appends this replica's peer (the ingress) to
			// X-Forwarded-For and sets Proto and Host from this hop, which
			// would hide https and the public host: put those back.
			pr.SetXForwarded()
			for _, h := range []string{"X-Forwarded-Proto", "X-Forwarded-Host"} {
				if v := pr.In.Header.Get(h); v != "" {
					pr.Out.Header.Set(h, v)
				}
			}
			pr.Out.Header.Set(HopHeader, "1")
			// The connection peer is what the API logs and limits by (core
			// trusts no proxy header), so the owner restores it from here.
			pr.Out.Header.Set(PeerHeader, pr.In.RemoteAddr)
		},
		// Negative: flush after every write, so an SSE stream and a
		// streamed body pass through as they arrive.
		FlushInterval: -1,
		Transport: &http.Transport{
			DialContext:           (&net.Dialer{Timeout: 3 * time.Second}).DialContext,
			MaxIdleConnsPerHost:   16,
			IdleConnTimeout:       60 * time.Second,
			ResponseHeaderTimeout: 0, // a run request may legitimately wait
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if !errors.Is(err, context.Canceled) {
				f.log.Warn("forward to the owning replica failed", zap.Error(err))
			}
			writeProblem(w, http.StatusConflict, errOwnerGone)
		},
	}
	return f
}

type forwardTargetKey struct{}

const (
	errOwnerGone = "the conversation's run was on a replica that did not answer; it may have ended, try again"
	errOwnerDead = "the conversation's run was on a replica that is gone; the conversation is being interrupted, try again shortly"
	errOwnerMove = "the conversation's run is on another server; try again there"
)

// Middleware forwards the requests ForwardRoutes names whose session runs on
// another replica, and passes every other request on.
func (f *Forwarder) Middleware() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r = f.restorePeer(r)
			if id, ok := f.match(r); ok && hasCredentials(r) {
				if f.Forward(w, r, id) {
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// restorePeer gives a request another replica forwarded the client's
// connection address back as RemoteAddr, so the owner reports the same client
// IP as a direct request. It trusts PeerHeader only when HopHeader is set and
// the connection's peer is a live replica (by pod IP or advertised host).
func (f *Forwarder) restorePeer(r *http.Request) *http.Request {
	peer := r.Header.Get(PeerHeader)
	if peer == "" || r.Header.Get(HopHeader) == "" {
		return r
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	live, err := f.dir.Live(r.Context())
	if err != nil {
		return r
	}
	for _, rep := range live {
		ah, _, _ := net.SplitHostPort(rep.Address)
		if host != "" && (host == rep.PodIP || host == ah) {
			r2 := r.Clone(r.Context())
			r2.RemoteAddr = peer
			return r2
		}
	}
	return r
}

// Forward moves the request to the replica that owns session sessionID and
// reports whether it answered: true when the owner answered (its response was
// copied to w), or when the forwarder refused (a second hop, a dead owner, an
// owner that did not answer, each a 409 problem). False means the run is here
// or nowhere, the request was not touched and the caller handles it as it
// always has.
//
// It must be called before the body is read. A caller outside the middleware
// (P7b) calls it with the raw writer and request:
//
//	if f.Forward(w, r, sessionID) { return }
func (f *Forwarder) Forward(w http.ResponseWriter, r *http.Request, sessionID string) bool {
	id, err := parseUUID(sessionID)
	if err != nil {
		return false
	}
	row, err := f.q.GetSession(r.Context(), id)
	if err != nil || !sessionInFlightStatus(row.Status) {
		// Unknown, or not running: nothing to forward to. The handler
		// answers 404, or resumes it here.
		return false
	}
	owner := row.OwnerBootID.String
	if !row.OwnerBootID.Valid || owner == "" || owner == f.self || (f.local != nil && f.local(sessionID)) {
		return false
	}
	if r.Header.Get(HopHeader) != "" {
		// Already forwarded once, and the run is not here either: the
		// owner changed in between. Never a second hop.
		writeProblem(w, http.StatusConflict, errOwnerMove)
		return true
	}
	live, err := f.dir.Live(r.Context())
	if err != nil {
		f.log.Warn("forward: list the live replicas failed", zap.Error(err))
		return false
	}
	var target *url.URL
	for _, rep := range live {
		if rep.BootID == owner {
			if u := replicaURL(rep); u != nil {
				target = u
			}
			break
		}
	}
	if target == nil {
		// Dead or unreachable owner: today's 409. The owner-scoped
		// sweep (P6) interrupts the session; the next message resumes it.
		writeProblem(w, http.StatusConflict, errOwnerDead)
		return true
	}
	f.proxy.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), forwardTargetKey{}, target)))
	return true
}

// replicaURL is where a replica is reached, nil when it advertised nothing.
func replicaURL(r Replica) *url.URL {
	addr := r.Address
	if addr == "" {
		return nil
	}
	return &url.URL{Scheme: "http", Host: addr}
}

// hasCredentials is true when the request carries a cookie or an
// Authorization header. One with neither is answered 401 here, not sent
// across the cluster to be refused there.
func hasCredentials(r *http.Request) bool {
	return r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != ""
}

// match reports whether r is one of the forwarded routes and, if so, which
// session it names.
func (f *Forwarder) match(r *http.Request) (string, bool) {
	for _, rt := range f.routes {
		if rt.Method != r.Method {
			continue
		}
		if id, ok := matchSessionPath(rt.Path, r.URL.Path); ok {
			return id, true
		}
	}
	return "", false
}

// matchSessionPath matches path against a route template segment by segment.
// A {conversationID} or {sessionID} segment is the session id; any other
// {param} matches one non-empty segment.
func matchSessionPath(tmpl, path string) (string, bool) {
	t := strings.Split(strings.Trim(tmpl, "/"), "/")
	p := strings.Split(strings.Trim(path, "/"), "/")
	if len(t) != len(p) {
		return "", false
	}
	var id string
	for i, seg := range t {
		switch {
		case seg == "{conversationID}" || seg == "{sessionID}":
			if p[i] == "" {
				return "", false
			}
			id = p[i]
		case strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}"):
			if p[i] == "" {
				return "", false
			}
		case seg != p[i]:
			return "", false
		}
	}
	return id, id != ""
}

// HasRun reports whether this process holds the session's run, the forwarder's
// local test.
func (a *SessionAPI) HasRun(sessionID string) bool {
	return a.runner.activeSession(sessionID) != nil
}
