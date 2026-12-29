package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/andrewmyhre/huddle/integrations"
	"github.com/andrewmyhre/huddle/integrations/transcriptsink"
)

// shipSink is a fake Loki: it records every pushed line and answers with the
// status it is told.
type shipSink struct {
	mu     sync.Mutex
	status int
	pushes int
	lines  []string
	labels []map[string]string
	srv    *httptest.Server
}

func newShipSink(t *testing.T) *shipSink {
	t.Helper()
	s := &shipSink{status: http.StatusNoContent}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.pushes++
		if s.status >= 300 {
			w.WriteHeader(s.status)
			return
		}
		var doc struct {
			Streams []struct {
				Stream map[string]string `json:"stream"`
				Values [][2]string       `json:"values"`
			} `json:"streams"`
		}
		if err := json.Unmarshal(b, &doc); err != nil {
			t.Errorf("push body: %v", err)
		}
		for _, st := range doc.Streams {
			s.labels = append(s.labels, st.Stream)
			for _, v := range st.Values {
				s.lines = append(s.lines, v[1])
			}
		}
		w.WriteHeader(s.status)
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *shipSink) set(status int) { s.mu.Lock(); s.status = status; s.mu.Unlock() }
func (s *shipSink) got() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.lines...)
}

func shipGlobal(t *testing.T, url string) func() *integrations.GlobalConfig {
	t.Helper()
	reg := integrations.NewRegistry()
	if err := reg.Register(transcriptsink.New()); err != nil {
		t.Fatal(err)
	}
	g := integrations.LoadGlobal(context.Background(), reg, func(string) string { return "" }, nil)
	if url != "" {
		if err := g.SetStored(context.Background(), reg, integrations.KindTranscriptSink,
			map[string]any{"destination": "loki", "url": url, "environment": "dev"}, nil); err != nil {
			t.Fatal(err)
		}
	}
	return func() *integrations.GlobalConfig { return g }
}

func newTestShipper(t *testing.T, url string) *TranscriptShipper {
	t.Helper()
	s := NewTranscriptShipper(shipGlobal(t, url), func() *http.Client { return http.DefaultClient }, zap.NewNop())
	s.sleep = func(context.Context, time.Duration) {}
	return s
}

func shipEvent(seq int64, kind, body string) TranscriptEvent {
	return TranscriptEvent{At: time.Unix(1700000000+seq, 0), Seq: seq, Kind: kind, Event: []byte(body),
		SessionID: "s1", ProjectID: "p1", Project: "huddle", OrgSlug: "acme", User: "u1", Model: "m1", Generation: 2}
}

func TestTranscriptShipperOneLinePerEvent(t *testing.T) {
	sink := newShipSink(t)
	s := newTestShipper(t, sink.srv.URL)
	s.Enqueue(shipEvent(1, "message", `{"agent_event":{"message":{"text":"hi"}}}`))
	s.Enqueue(shipEvent(2, "tool_started", `{"agent_event":{"tool_started":{"name":"Bash"}}}`))
	s.Enqueue(shipEvent(3, "heartbeat", `{}`))
	for s.flushOnce(context.Background()) {
	}
	lines := sink.got()
	if len(lines) != 2 {
		t.Fatalf("lines = %d, want 2 (a heartbeat is not shipped): %v", len(lines), lines)
	}
	var l map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &l); err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]any{"session_id": "s1", "project_id": "p1", "user": "u1", "model": "m1", "organization": "acme", "kind": "message", "seq": float64(1)} {
		if l[k] != want {
			t.Errorf("%s = %v, want %v", k, l[k], want)
		}
	}
	if _, ok := l["event"].(map[string]any); !ok {
		t.Errorf("event is not nested JSON: %v", l["event"])
	}
	// Labels stay low-cardinality: environment and organization, no session or user.
	lab := sink.labels[0]
	if lab["environment"] != "dev" || lab["organization"] != "acme" || lab["session_id"] != "" || lab["user"] != "" {
		t.Errorf("labels = %v", lab)
	}
	st := s.Status()
	if st.Sent != 2 || st.Queued != 0 || st.LastSuccess == nil || st.Dropped != 0 {
		t.Errorf("status = %+v", st)
	}
}

func TestTranscriptShipperScrubs(t *testing.T) {
	sink := newShipSink(t)
	s := newTestShipper(t, sink.srv.URL)
	e := shipEvent(1, "message", `{"text":"the key is hunter2hunter2 ok"}`)
	e.Scrub = newLabScrubber([]byte("hunter2hunter2")).json
	s.Enqueue(e)
	for s.flushOnce(context.Background()) {
	}
	lines := sink.got()
	if len(lines) != 1 || strings.Contains(lines[0], "hunter2hunter2") {
		t.Fatalf("secret reached the sink: %v", lines)
	}
}

func TestTranscriptShipperOffWithoutSink(t *testing.T) {
	s := newTestShipper(t, "")
	s.Enqueue(shipEvent(1, "message", `{}`))
	if s.Enabled() || s.Status().Queued != 0 {
		t.Fatalf("a shipper with no sink buffered %+v", s.Status())
	}
	var nilShipper *TranscriptShipper
	nilShipper.Enqueue(shipEvent(1, "message", `{}`)) // must not panic
}

func TestTranscriptShipperBuffersWhileDownThenSends(t *testing.T) {
	sink := newShipSink(t)
	sink.set(http.StatusServiceUnavailable)
	s := newTestShipper(t, sink.srv.URL)
	s.Enqueue(shipEvent(1, "message", `{"a":1}`))
	s.Enqueue(shipEvent(2, "message", `{"a":2}`))
	s.flushOnce(context.Background())
	st := s.Status()
	if st.Queued != 2 || st.Sent != 0 || st.LastError == "" || st.LastSuccess != nil || st.LagSeconds <= 0 {
		t.Fatalf("status while down = %+v", st)
	}
	sink.set(http.StatusNoContent)
	for s.flushOnce(context.Background()) {
	}
	st = s.Status()
	if st.Queued != 0 || st.Sent != 2 || st.LastError != "" || st.LastSuccess == nil || st.Dropped != 0 {
		t.Fatalf("status after recovery = %+v", st)
	}
	if n := len(sink.got()); n != 2 {
		t.Fatalf("lines sent = %d, want 2 (none lost, none twice)", n)
	}
}

func TestTranscriptShipperDropsOldestWhenFull(t *testing.T) {
	sink := newShipSink(t)
	sink.set(http.StatusServiceUnavailable)
	s := newTestShipper(t, sink.srv.URL)
	s.maxLines = 3
	for i := int64(1); i <= 5; i++ {
		s.Enqueue(shipEvent(i, "message", `{}`))
	}
	st := s.Status()
	if st.Queued != 3 || st.Dropped != 2 {
		t.Fatalf("status = %+v, want 3 queued and 2 dropped", st)
	}
	sink.set(http.StatusNoContent)
	for s.flushOnce(context.Background()) {
	}
	lines := sink.got()
	if len(lines) != 3 || !strings.Contains(lines[0], `"seq":3`) {
		t.Fatalf("kept the wrong lines (want the newest three): %v", lines)
	}
}

func TestTranscriptShipperBoundsBytes(t *testing.T) {
	sink := newShipSink(t)
	sink.set(http.StatusServiceUnavailable)
	s := newTestShipper(t, sink.srv.URL)
	s.maxBytes = 600
	for i := int64(1); i <= 10; i++ {
		s.Enqueue(shipEvent(i, "message", `{"x":"`+strings.Repeat("a", 100)+`"}`))
	}
	if st := s.Status(); st.Dropped == 0 || st.Queued >= 10 {
		t.Fatalf("byte bound did not drop: %+v", st)
	}
}

func TestTranscriptShipperDropsARefusedBatchButKeepsOnBadCredentials(t *testing.T) {
	sink := newShipSink(t)
	s := newTestShipper(t, sink.srv.URL)
	sink.set(http.StatusUnauthorized)
	s.Enqueue(shipEvent(1, "message", `{}`))
	s.flushOnce(context.Background())
	if st := s.Status(); st.Queued != 1 || st.Dropped != 0 {
		t.Fatalf("401 must keep the line: %+v", st)
	}
	sink.set(http.StatusBadRequest)
	s.flushOnce(context.Background())
	if st := s.Status(); st.Queued != 0 || st.Dropped != 1 {
		t.Fatalf("400 must drop the batch and count it: %+v", st)
	}
}

func TestTranscriptShipperStopsWhenSinkRemoved(t *testing.T) {
	sink := newShipSink(t)
	s := newTestShipper(t, sink.srv.URL)
	s.Enqueue(shipEvent(1, "message", `{}`))
	g := s.global()
	// Remove the config: nothing is sent and the buffer is emptied.
	reg := integrations.NewRegistry()
	_ = reg.Register(transcriptsink.New())
	if err := g.ClearStored(reg, integrations.KindTranscriptSink); err != nil {
		t.Fatal(err)
	}
	s.flushOnce(context.Background())
	if len(sink.got()) != 0 || s.Status().Queued != 0 || s.Enabled() {
		t.Fatalf("shipping continued after the sink was removed")
	}
}

func TestInstallIntegrationShowsTranscriptStatus(t *testing.T) {
	// answer() adds the shipper's status for a configured transcript_sink only.
	sink := newShipSink(t)
	s := newTestShipper(t, sink.srv.URL)
	s.Enqueue(shipEvent(1, "message", `{}`))
	for s.flushOnce(context.Background()) {
	}
	reg := integrations.NewRegistry()
	_ = reg.Register(transcriptsink.New())
	a := NewInstallIntegrationsAPI(nil, nil, reg, s.global(), "", nil)
	a.shipper = s
	out, err := a.answer(integrations.KindTranscriptSink, nil)
	if err != nil {
		t.Fatal(err)
	}
	if out.Transcript == nil || out.Transcript.Sent != 1 || out.Transcript.LastSuccess == nil {
		t.Fatalf("transcript status = %+v", out.Transcript)
	}
}

func TestSessionRunShipsStoredEventsWithItsIdentity(t *testing.T) {
	sink := newShipSink(t)
	s := newTestShipper(t, sink.srv.URL)
	r := &sessionRun{c: &sessionRunner{ship: s}, idStr: "sess-1", projectID: "proj-1", model: "claude-x", starter: "andrew", gen: 4,
		scrub: newLabScrubber([]byte("topsecretvalue"))}
	r.facts.OrgSlug, r.facts.ProjectSlug = "acme", "huddle"
	r.shipEvents([]sessionEvent{
		{seq: 7, receivedAt: time.Unix(1700000000, 0), kind: "message", event: []byte(`{"t":"topsecretvalue"}`)},
		{seq: 8, receivedAt: time.Unix(1700000001, 0), kind: "notice", event: []byte(`{"notice":{"code":"x"}}`)},
	})
	for s.flushOnce(context.Background()) {
	}
	lines := sink.got()
	if len(lines) != 2 || strings.Contains(strings.Join(lines, ""), "topsecretvalue") {
		t.Fatalf("lines = %v", lines)
	}
	for _, want := range []string{`"session_id":"sess-1"`, `"project_id":"proj-1"`, `"user":"andrew"`, `"model":"claude-x"`, `"organization":"acme"`, `"seq":7`} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("line lacks %s: %s", want, lines[0])
		}
	}
	// No shipper: nothing happens.
	(&sessionRun{c: &sessionRunner{}}).shipEvents([]sessionEvent{{seq: 1}})
}
