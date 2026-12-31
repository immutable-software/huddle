package server

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
)

// The Admin's live agent pods (IMM-3737): GET /api/v1/admin/directory/pods/stream is a server-sent event stream that
// sends `event: pods` with {"reason":"structure"} at once and whenever the pods list may have changed: a run started
// (its pod launched) or ended, a session's state changed (running, waiting, idle, stopping, lost), a pod was
// released, or a sub-agent started or ended. It rides the listing broker (listingbroker.go), so a change on any
// replica wakes every replica's streams over Postgres LISTEN/NOTIFY (IMM-3449). The event carries no content: the
// client reads GET /admin/directory/pods?live=true again (IMM-3738: permission-checked, not audited), so a busy install writes no audit row per signal. Global Admin only
// (InstallDirectory: Read, refused to every token), re-authorized on each heartbeat.

// adminPodsStreamPermission is what the stream needs, as the pods list does.
var adminPodsStreamPermission = Permission{Resource: InstallDirectory, Verb: Read}

const (
	// adminPodsEvent names the SSE event.
	adminPodsEvent = "pods"
	// adminPodsGap is the least time between two signals: the client reads the driver and writes an audit event on
	// each, so a busy install is told once per burst, not once per message.
	adminPodsGap = 2 * time.Second
)

// StreamPods is GET /api/v1/admin/directory/pods/stream.
func (a *DirectoryPodsAPI) StreamPods(ctx context.Context, _ *StreamListingInput) (*huma.StreamResponse, error) {
	s, ok := SessionFromContext(ctx)
	if !ok {
		// A token is refused by the permission already; this is a caller the guard let through without a person.
		return nil, huma.Error401Unauthorized("not signed in")
	}
	c := a.sessions
	if c == nil || c.runner == nil || c.listingReauth == nil {
		return nil, huma.Error503ServiceUnavailable("listing streams are not configured on this server")
	}
	limit := c.streamsPerActor
	if limit <= 0 {
		limit = defaultStreamsPerActor
	}
	release, ok := c.runner.broker.acquire("pods:"+s.UserID, limit)
	if !ok {
		return nil, huma.Error429TooManyRequests("too many open pod streams; close one and retry")
	}
	all := func(context.Context) (listingScope, error) { return scopeOf(true, nil, nil), nil }
	return &huma.StreamResponse{Body: func(hctx huma.Context) {
		defer release()
		hctx.SetHeader("Content-Type", "text/event-stream")
		hctx.SetHeader("Cache-Control", "no-cache, no-transform")
		hctx.SetHeader("X-Accel-Buffering", "no")
		w := hctx.BodyWriter()
		flush := func() {}
		if f, ok := w.(http.Flusher); ok {
			flush = f.Flush
		}
		r, _ := humachi.Unwrap(hctx)
		sc, _ := all(ctx)
		c.serveListingWith(hctx.Context(), w, flush, s.UserID, sc, recheckWith(r, c.listingReauth), listingServeOpts{
			scopeOf: all, structureOnly: true, event: adminPodsEvent, gap: adminPodsGap,
		})
	}}, nil
}
