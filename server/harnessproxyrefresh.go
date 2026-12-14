package server

import (
	"context"

	"go.uber.org/zap"

	harnessv1 "github.com/andrewmyhre/huddle/harness/gen/harnessv1"
)

// Fixed texts of a refused proxy token request.
const (
	proxyTokenStoppedText = "the session is stopping or has stopped, so no token is issued"
	proxyTokenFailedText  = "a proxy token could not be issued"
)

// proxyTokenResponder is a session that can answer a ProxyTokenRequest; the
// hub's Session does.
type proxyTokenResponder interface {
	RespondProxyToken(ctx context.Context, result *harnessv1.ProxyToken) error
}

// proxyLive reports whether the run may still be given egress: its context is
// open and no stop, end or supersession has been accepted.
func (r *sessionRun) proxyLive() bool {
	if r.ctx.Err() != nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return !r.stopping && !r.closing && !r.userStopped
}

// serveProxyToken handles a ProxyTokenRequest of the run's harness (IMM-3319),
// reporting whether m was one. A token is issued only for a run launched with
// the proxy and still live; a stopped run gets an error and nothing, so the
// last token it held is good for at most one TTL.
func (r *sessionRun) serveProxyToken(sess LabSession, m *harnessv1.FromHarness) bool {
	q := m.GetProxyTokenRequest()
	if q == nil {
		return false
	}
	rid := q.GetRequestId()
	if rid == "" {
		r.log.Warn("session: a proxy token request with no request id was ignored")
		return true
	}
	rs, ok := sess.(proxyTokenResponder)
	if !ok {
		r.log.Warn("session: the harness session cannot be sent a proxy token", zap.String("request_id", rid))
		return true
	}
	res := &harnessv1.ProxyToken{RequestId: rid}
	switch {
	case r.proxy == nil || r.proxy.Reissue == nil:
		res.Error = proxyTokenFailedText
	case !r.proxyLive():
		res.Error = proxyTokenStoppedText
	default:
		tok, ttl, err := r.proxy.Reissue()
		if err != nil {
			r.log.Warn("session: a proxy token could not be minted", zap.String("request_id", rid), zap.Error(err))
			res.Error = proxyTokenFailedText
		} else {
			res.Token, res.TtlSeconds = tok, int64(ttl.Seconds())
		}
	}
	sctx, cancel := context.WithTimeout(context.WithoutCancel(r.ctx), labWriteTimeout)
	defer cancel()
	if err := rs.RespondProxyToken(sctx, res); err != nil {
		r.log.Warn("session: a proxy token was not delivered", zap.String("request_id", rid), zap.Error(err))
	}
	return true
}
