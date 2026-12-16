package server

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/andrewmyhre/huddle/db/sqlc"
)

// fwdStore is the one database both replicas read.
type fwdStore struct{ rows map[string]sqlc.Session }

func (s *fwdStore) GetSession(_ context.Context, id pgtype.UUID) (sqlc.Session, error) {
	if r, ok := s.rows[uuidString(id)]; ok {
		return r, nil
	}
	return sqlc.Session{}, context.Canceled
}

type fwdDir struct{ live []Replica }

func (d *fwdDir) Live(context.Context) ([]Replica, error) { return d.live, nil }

const fwdSession = "11111111-1111-1111-1111-111111111111"
const fwdPath = "/api/v1/projects/p/sessions/" + fwdSession + "/messages"

// replica builds one API stand-in: the forwarder middleware in front of a
// handler that records what it served.
func fwdReplica(boot string, store *fwdStore, dir *fwdDir, hits *atomic.Int32, last *http.Request, lastBody *string) (*httptest.Server, *Forwarder) {
	f := NewForwarder(store, dir, func(string) bool { return false }, nil)
	f.self = boot
	h := f.Middleware()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if last != nil {
			*last = *r.Clone(context.Background())
		}
		b, _ := io.ReadAll(r.Body)
		if lastBody != nil {
			*lastBody = string(b)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, "served-by-"+boot)
	}))
	return httptest.NewServer(h), f
}

func fwdRow(owner string) sqlc.Session {
	var id pgtype.UUID
	_ = id.Scan(fwdSession)
	return sqlc.Session{ID: id, Status: SessionRunning, OwnerBootID: pgtype.Text{String: owner, Valid: owner != ""}}
}

func fwdPost(t *testing.T, url string, hdr map[string]string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, url+fwdPath, strings.NewReader(`{"message":"hi"}`))
	req.Header.Set("Cookie", "huddle_session=abc")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestForwardSendsToTheOwningReplica(t *testing.T) {
	t.Parallel()
	store := &fwdStore{rows: map[string]sqlc.Session{fwdSession: fwdRow("boot-a")}}
	dir := &fwdDir{}
	var aHits, bHits atomic.Int32
	var aReq http.Request
	var aBody string
	a, _ := fwdReplica("boot-a", store, dir, &aHits, &aReq, &aBody)
	defer a.Close()
	b, _ := fwdReplica("boot-b", store, dir, &bHits, nil, nil)
	defer b.Close()
	dir.live = []Replica{{BootID: "boot-a", Address: strings.TrimPrefix(a.URL, "http://")}, {BootID: "boot-b", Address: strings.TrimPrefix(b.URL, "http://")}}

	code, body := fwdPost(t, b.URL, map[string]string{"Authorization": "Bearer hgo_x"})
	if code != http.StatusAccepted || body != "served-by-boot-a" {
		t.Fatalf("via B: %d %q, want 202 served by A", code, body)
	}
	if aHits.Load() != 1 || bHits.Load() != 0 {
		t.Fatalf("hits A=%d B=%d, want 1 and 0", aHits.Load(), bHits.Load())
	}
	if aBody != `{"message":"hi"}` {
		t.Fatalf("body at A = %q", aBody)
	}
	if aReq.Header.Get(HopHeader) == "" || aReq.Header.Get("Authorization") != "Bearer hgo_x" || aReq.Header.Get("Cookie") != "huddle_session=abc" {
		t.Fatalf("A saw hop %q auth %q cookie %q", aReq.Header.Get(HopHeader), aReq.Header.Get("Authorization"), aReq.Header.Get("Cookie"))
	}
	// Sent to the owner directly, nothing is forwarded.
	if code, body := fwdPost(t, a.URL, nil); code != http.StatusAccepted || body != "served-by-boot-a" {
		t.Fatalf("direct to A: %d %q", code, body)
	}
}

func TestForwardRefusesASecondHop(t *testing.T) {
	t.Parallel()
	// The row names boot-a, but B is asked with a hop already on the
	// request: B must refuse, not forward again.
	store := &fwdStore{rows: map[string]sqlc.Session{fwdSession: fwdRow("boot-a")}}
	var aHits, bHits atomic.Int32
	dir := &fwdDir{}
	a, _ := fwdReplica("boot-a", store, dir, &aHits, nil, nil)
	defer a.Close()
	b, _ := fwdReplica("boot-b", store, dir, &bHits, nil, nil)
	defer b.Close()
	dir.live = []Replica{{BootID: "boot-a", Address: strings.TrimPrefix(a.URL, "http://")}}
	code, _ := fwdPost(t, b.URL, map[string]string{HopHeader: "1"})
	if code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", code)
	}
	if aHits.Load() != 0 || bHits.Load() != 0 {
		t.Fatalf("a handler ran: A=%d B=%d", aHits.Load(), bHits.Load())
	}
}

func TestForwardDeadOwnerAnswers409(t *testing.T) {
	t.Parallel()
	store := &fwdStore{rows: map[string]sqlc.Session{fwdSession: fwdRow("boot-gone")}}
	var bHits atomic.Int32
	dir := &fwdDir{live: []Replica{{BootID: "boot-b"}}}
	b, _ := fwdReplica("boot-b", store, dir, &bHits, nil, nil)
	defer b.Close()
	code, body := fwdPost(t, b.URL, nil)
	if code != http.StatusConflict || !strings.Contains(body, "gone") {
		t.Fatalf("dead owner: %d %q, want 409 naming a gone replica", code, body)
	}
	// An owner that is registered but refuses the connection.
	dir.live = []Replica{{BootID: "boot-gone", Address: "127.0.0.1:1"}}
	code, body = fwdPost(t, b.URL, nil)
	if code != http.StatusConflict || !strings.Contains(body, "try again") {
		t.Fatalf("unreachable owner: %d %q, want 409", code, body)
	}
	if bHits.Load() != 0 {
		t.Fatal("the local handler ran")
	}
}

func TestForwardLeavesOtherRequestsAlone(t *testing.T) {
	t.Parallel()
	owned := fwdRow("boot-a")
	idle := fwdRow("boot-a")
	idle.Status = SessionIdle
	cases := map[string]struct {
		row  sqlc.Session
		hdr  map[string]string
		path string
		meth string
	}{
		"owned here":     {row: fwdRow("boot-b"), path: fwdPath, meth: http.MethodPost},
		"not in flight":  {row: idle, path: fwdPath, meth: http.MethodPost},
		"no owner":       {row: fwdRow(""), path: fwdPath, meth: http.MethodPost},
		"another route":  {row: owned, path: strings.TrimSuffix(fwdPath, "/messages"), meth: http.MethodPost},
		"another method": {row: owned, path: fwdPath, meth: http.MethodGet},
		"no credentials": {row: owned, path: fwdPath, meth: http.MethodPost, hdr: map[string]string{"-Cookie": ""}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			store := &fwdStore{rows: map[string]sqlc.Session{fwdSession: c.row}}
			var hits atomic.Int32
			b, _ := fwdReplica("boot-b", store, &fwdDir{}, &hits, nil, nil)
			defer b.Close()
			req, _ := http.NewRequest(c.meth, b.URL+c.path, nil)
			if _, drop := c.hdr["-Cookie"]; !drop {
				req.Header.Set("Cookie", "x=y")
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if hits.Load() != 1 || resp.StatusCode != http.StatusAccepted {
				t.Fatalf("local handler hits=%d status=%d, want it served here", hits.Load(), resp.StatusCode)
			}
		})
	}
}

func TestMatchSessionPath(t *testing.T) {
	t.Parallel()
	for path, want := range map[string]string{
		"/api/v1/projects/p/conversations/" + fwdSession + "/messages": fwdSession,
		"/api/v1/projects/p/sessions/" + fwdSession + "/messages":      fwdSession,
	} {
		f := NewForwarder(nil, nil, nil, nil)
		r := httptest.NewRequest(http.MethodPost, path, nil)
		if id, _, ok := f.match(r); !ok || id != want {
			t.Errorf("%s: %q %v", path, id, ok)
		}
	}
	if _, ok := matchSessionPath(ConversationMessagesPath, "/api/v1/projects/p/conversations/x/messages/3/cancel"); ok {
		t.Error("a longer path matched")
	}
}

func TestReplicaIdentityRegistersTheAPIAddress(t *testing.T) {
	t.Parallel()
	if got := replicaIdentity("api-0", "10.1.2.3", ":8080").Address; got != "10.1.2.3:8080" {
		t.Errorf("address = %q", got)
	}
	if got := replicaIdentity("api-0", "10.1.2.3", "").Address; got != "10.1.2.3:8080" {
		t.Errorf("default port: %q", got)
	}
	if got := replicaIdentity("api-0", "fd00::1", ":9000").Address; got != "[fd00::1]:9000" {
		t.Errorf("v6: %q", got)
	}
	if got := replicaIdentity("api-0", "", ":8080").Address; got != "" {
		t.Errorf("no pod ip: %q", got)
	}
}
