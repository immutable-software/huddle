package server

import (
	"context"
	"encoding/json"
	"math/rand/v2"
	"net/http"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/andrewmyhre/go-web-base/core/logging"
	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/db/sqlc"
	"github.com/andrewmyhre/huddle/integrations"
	"github.com/andrewmyhre/huddle/integrations/transcriptsink"
)

// The transcript shipper (IMM-3674, epic IMM-3670). Every session event the
// server stores is also offered to the shipper, which sends it as one JSON log
// line through the Transcript sink integration (IMM-3673). It is off, and
// buffers nothing, while the install has no valid sink config.
//
// replica-safe: each replica ships the events its own runs store (a session's
// run lives on one replica), so no coordination is needed and nothing is
// shipped twice. The buffer and the status are per replica.

const (
	// shipMaxBuffered bounds the buffer by lines, and shipMaxBufferedBytes by
	// size; past either the oldest lines are dropped and counted.
	shipMaxBuffered      = 20000
	shipMaxBufferedBytes = 64 << 20
	// shipMaxLine caps one line; a larger event is replaced by a stub line.
	shipMaxLine = 1 << 20
	// shipBatchLines and shipBatchBytes cap one push.
	shipBatchLines = 500
	shipBatchBytes = 2 << 20
	// shipFlushEvery is how often the worker looks for lines, shipSettingsEvery
	// how stale the cached destination may be.
	shipFlushEvery    = time.Second
	shipSettingsEvery = 2 * time.Second
	shipSendTimeout   = 20 * time.Second
	shipBackoffMin    = time.Second
	shipBackoffMax    = time.Minute
	// shipErrMax caps the last error text shown on the page.
	shipErrMax = 300
)

// TranscriptEvent is one stored session event, as the run that stored it knows
// it.
type TranscriptEvent struct {
	At         time.Time
	Seq        int64
	Kind       string
	Event      []byte
	SessionID  string
	ProjectID  string
	Project    string
	OrgSlug    string
	User       string
	Model      string
	Generation int64
	// Scrub removes the session's secrets from the finished line; nil scrubs
	// patterns only.
	Scrub func([]byte) []byte
}

// TranscriptShipStatus is what the integration page shows of the shipper, for
// the replica that answers.
type TranscriptShipStatus struct {
	LastSuccess *time.Time `json:"last_success,omitempty" doc:"When a push last succeeded on this replica."`
	LagSeconds  float64    `json:"lag_seconds" doc:"How old the oldest line still waiting is, 0 when nothing waits."`
	Queued      int        `json:"queued" doc:"Lines waiting to be sent."`
	Sent        int64      `json:"sent" doc:"Lines the destination has accepted since this replica started."`
	Dropped     int64      `json:"dropped" doc:"Lines dropped since this replica started: the buffer was full while the destination was down (oldest first), or the destination refused the batch for good."`
	LastError   string     `json:"last_error,omitempty" doc:"The latest failed push, never carrying a credential. Cleared by a success."`
	LastErrorAt *time.Time `json:"last_error_at,omitempty"`
}

type shipLine struct {
	at    time.Time
	org   string
	line  string
	bytes int
}

// TranscriptShipper buffers and sends transcript lines. Build it with
// NewTranscriptShipper and run it with Start.
type TranscriptShipper struct {
	global func() *integrations.GlobalConfig
	hc     func() *http.Client
	log    *zap.Logger
	now    func() time.Time

	// maxLines and maxBytes bound the buffer; tests set them small.
	maxLines, maxBytes int

	settings    atomic.Pointer[transcriptsink.Settings]
	lastRefresh atomic.Int64

	mu      sync.Mutex
	buf     []shipLine
	bytes   int
	wake    chan struct{}
	started bool

	sent, dropped atomic.Int64
	smu           sync.Mutex
	lastSuccess   time.Time
	lastErr       string
	lastErrAt     time.Time

	// failures counts consecutive failed pushes, for the backoff, and
	// sleep waits (a test replaces it).
	failures int
	sleep    func(ctx context.Context, d time.Duration)
}

// NewTranscriptShipper returns a shipper reading the sink config from global
// and sending through hc (which supplies the address rules; nil is the public
// client). It sends nothing until Start.
func NewTranscriptShipper(global func() *integrations.GlobalConfig, hc func() *http.Client, log *zap.Logger) *TranscriptShipper {
	if log == nil {
		log = zap.NewNop()
	}
	return &TranscriptShipper{global: global, hc: hc, now: time.Now,
		log:      log.With(zap.String("scope", logging.ScopeAPI), zap.String("component", "transcript_shipper")),
		maxLines: shipMaxBuffered, maxBytes: shipMaxBufferedBytes, wake: make(chan struct{}, 1), sleep: shipSleep}
}

func shipSleep(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

// refresh reads the destination from the live config, at most every
// shipSettingsEvery, and reports it (nil when off or invalid).
func (s *TranscriptShipper) refresh(force bool) *transcriptsink.Settings {
	nowNs := s.now().UnixNano()
	if last := s.lastRefresh.Load(); !force && last != 0 && nowNs-last < int64(shipSettingsEvery) {
		return s.settings.Load()
	}
	s.lastRefresh.Store(nowNs)
	var cur *transcriptsink.Settings
	if g := s.global(); g != nil {
		if cfg, ok := g.Config(integrations.KindTranscriptSink); ok {
			if st, err := transcriptsink.ParseSettings(cfg); err == nil {
				cur = &st
			}
		}
	}
	s.settings.Store(cur)
	return cur
}

// Enabled is whether a valid sink is configured.
func (s *TranscriptShipper) Enabled() bool { return s != nil && s.refresh(false) != nil }

// Enqueue offers one stored event. It never blocks and does nothing while no
// sink is configured. A nil shipper is off.
func (s *TranscriptShipper) Enqueue(e TranscriptEvent) {
	if s == nil || e.Kind == "heartbeat" || !s.Enabled() {
		return
	}
	line := s.encode(e)
	s.mu.Lock()
	s.buf = append(s.buf, shipLine{at: e.At, org: e.OrgSlug, line: line, bytes: len(line)})
	s.bytes += len(line)
	for len(s.buf) > s.maxLines || s.bytes > s.maxBytes {
		s.bytes -= s.buf[0].bytes
		s.buf[0] = shipLine{}
		s.buf = s.buf[1:]
		s.dropped.Add(1)
	}
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// encode is the line: the event's own JSON under "event", with the identifying
// fields beside it, then scrubbed once more with the session's scrubber.
func (s *TranscriptShipper) encode(e TranscriptEvent) string {
	doc := map[string]any{
		"type": "session_event", "kind": e.Kind, "seq": e.Seq, "time": e.At.UTC().Format(time.RFC3339Nano),
		"session_id": e.SessionID, "project_id": e.ProjectID, "project": e.Project,
		"organization": e.OrgSlug, "user": e.User, "model": e.Model, "generation": e.Generation,
	}
	if json.Valid(e.Event) {
		doc["event"] = json.RawMessage(e.Event)
	} else {
		doc["event"] = string(e.Event)
	}
	b, err := json.Marshal(doc)
	if err == nil && len(b) > shipMaxLine {
		doc["event"] = map[string]any{"truncated": true, "bytes": len(e.Event)}
		b, err = json.Marshal(doc)
	}
	if err != nil {
		b = []byte(`{"type":"session_event","error":"the event could not be encoded"}`)
	}
	scrub := e.Scrub
	if scrub == nil {
		scrub = labScrubber{}.json
	}
	return string(scrub(b))
}

// Status is the shipper's state for the integration page.
func (s *TranscriptShipper) Status() TranscriptShipStatus {
	out := TranscriptShipStatus{Sent: s.sent.Load(), Dropped: s.dropped.Load()}
	s.mu.Lock()
	out.Queued = len(s.buf)
	if len(s.buf) > 0 {
		out.LagSeconds = max(0, s.now().Sub(s.buf[0].at).Seconds())
	}
	s.mu.Unlock()
	s.smu.Lock()
	if !s.lastSuccess.IsZero() {
		t := s.lastSuccess
		out.LastSuccess = &t
	}
	out.LastError = s.lastErr
	if !s.lastErrAt.IsZero() {
		t := s.lastErrAt
		out.LastErrorAt = &t
	}
	s.smu.Unlock()
	return out
}

// Start runs the worker until ctx ends. It is safe to call once.
func (s *TranscriptShipper) Start(ctx context.Context) {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return
	}
	s.started = true
	s.mu.Unlock()
	go s.run(ctx)
}

func (s *TranscriptShipper) run(ctx context.Context) {
	// replica-safe: ships only the events this replica's own runs stored; no state is shared
	t := time.NewTicker(shipFlushEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			// One last try for what is waiting, without the backoff.
			fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			s.sleep = func(context.Context, time.Duration) {}
			for i := 0; i < 20 && s.flushOnce(fctx); i++ {
			}
			cancel()
			return
		case <-t.C:
		case <-s.wake:
		}
		for s.flushOnce(ctx) {
		}
	}
}

// takeBatch copies the oldest lines of one organization (a stream), up to the
// batch caps, without removing them.
func (s *TranscriptShipper) takeBatch() (org string, lines []shipLine) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.buf) == 0 {
		return "", nil
	}
	org = s.buf[0].org
	size := 0
	for _, l := range s.buf {
		if l.org != org {
			continue
		}
		if len(lines) >= shipBatchLines || (len(lines) > 0 && size+l.bytes > shipBatchBytes) {
			break
		}
		lines = append(lines, l)
		size += l.bytes
	}
	return org, lines
}

// remove takes the sent lines (the first n of the organization) out of the
// buffer. Lines dropped meanwhile are not removed twice: it matches by
// position among that organization's oldest lines.
func (s *TranscriptShipper) remove(org string, n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := s.buf[:0:0]
	removed := 0
	for _, l := range s.buf {
		if l.org == org && removed < n {
			removed++
			s.bytes -= l.bytes
			continue
		}
		kept = append(kept, l)
	}
	s.buf = kept
}

// flushOnce sends one batch. It reports true when more may be sent at once.
func (s *TranscriptShipper) flushOnce(ctx context.Context) bool {
	if ctx.Err() != nil {
		return false
	}
	st := s.refresh(true)
	if st == nil {
		// Switched off: nothing waits for a destination that is gone.
		s.mu.Lock()
		s.buf, s.bytes = nil, 0
		s.mu.Unlock()
		return false
	}
	org, lines := s.takeBatch()
	if len(lines) == 0 {
		return false
	}
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].at.Before(lines[j].at) })
	entries := make([]transcriptsink.Entry, len(lines))
	for i, l := range lines {
		entries[i] = transcriptsink.Entry{Time: l.at, Line: l.line}
	}
	labels := map[string]string{"app": "huddle", "stream": "transcript"}
	if org != "" {
		labels["organization"] = org
	}
	var hc *http.Client
	if s.hc != nil {
		hc = s.hc()
	}
	sctx, cancel := context.WithTimeout(ctx, shipSendTimeout)
	_, err := transcriptsink.NewClient(*st, hc).Send(sctx, transcriptsink.Batch{Labels: labels, Entries: entries})
	cancel()
	if err == nil {
		s.remove(org, len(lines))
		s.sent.Add(int64(len(lines)))
		s.failures = 0
		s.smu.Lock()
		s.lastSuccess, s.lastErr, s.lastErrAt = s.now(), "", time.Time{}
		s.smu.Unlock()
		return true
	}
	msg := err.Error()
	if len(msg) > shipErrMax {
		msg = msg[:shipErrMax]
	}
	s.smu.Lock()
	s.lastErr, s.lastErrAt = msg, s.now()
	s.smu.Unlock()
	s.failures++
	se, _ := err.(*transcriptsink.SendError)
	// A refusal the destination means about the batch itself (a bad request, a
	// batch too large) would repeat forever: drop the batch and count it.
	// Credentials (401, 403) and everything retryable stay buffered.
	if se != nil && !se.Retryable && se.Status != 401 && se.Status != 403 && se.Status != 407 {
		s.remove(org, len(lines))
		s.dropped.Add(int64(len(lines)))
		s.log.Warn("transcript sink refused a batch; it was dropped", zap.Int("lines", len(lines)), zap.Int("status", se.Status))
		return true
	}
	wait := min(shipBackoffMax, shipBackoffMin<<min(s.failures-1, 6))
	wait = wait/2 + time.Duration(rand.Int64N(int64(wait/2)+1))
	s.log.Warn("transcript sink push failed; will retry", zap.Int("queued", len(lines)), zap.Duration("retry_in", wait), zap.String("error", msg))
	s.sleep(ctx, wait)
	return false
}

// shipEvents offers the events a flush just stored to the transcript sink.
func (r *sessionRun) shipEvents(batch []sessionEvent) {
	if !r.c.ship.Enabled() {
		return
	}
	r.factsMu.Lock()
	org, project := r.facts.OrgSlug, r.facts.ProjectSlug
	r.factsMu.Unlock()
	r.mu.Lock()
	user, model := r.starter, r.model
	r.mu.Unlock()
	for _, e := range batch {
		r.c.ship.Enqueue(TranscriptEvent{
			At: e.receivedAt, Seq: e.seq, Kind: e.kind, Event: e.event, SessionID: r.idStr, ProjectID: r.projectID,
			Project: project, OrgSlug: org, User: user, Model: model, Generation: r.gen, Scrub: r.scrub.json,
		})
	}
}

// shipStoredNotice offers a notice stored for a session with no run here.
func (a *SessionAPI) shipStoredNotice(ctx context.Context, row sqlc.Session, seq int64, at time.Time, body []byte) {
	if !a.runner.ship.Enabled() {
		return
	}
	var org, project string
	if p, err := a.q.GetProject(ctx, row.ProjectID); err == nil {
		project = p.Slug
		org, _ = a.organizationSlug(ctx, p.OrganizationID)
	}
	a.runner.ship.Enqueue(TranscriptEvent{
		At: at, Seq: seq, Kind: noticeEventKind, Event: body, SessionID: uuidString(row.ID), ProjectID: uuidString(row.ProjectID),
		Project: project, OrgSlug: org, User: row.CreatedBy, Model: row.Model, Generation: row.Generation,
	})
}
