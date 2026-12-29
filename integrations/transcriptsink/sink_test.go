package transcriptsink

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andrewmyhre/huddle/integrations"
)

const (
	testPassword = "pw-do-not-leak-0123"
	testToken    = "tok-do-not-leak-4567"
)

func cfg(pub map[string]any, sec map[string]string) integrations.Config {
	return integrations.Config{Public: pub, Secrets: sec}
}

func TestRegistersAndCompiles(t *testing.T) {
	reg := integrations.NewRegistry()
	if err := reg.Register(New()); err != nil {
		t.Fatal(err)
	}
	if _, ok := reg.Schema(Kind, integrations.LevelGlobal); !ok {
		t.Fatal("no global schema")
	}
	if _, ok := reg.Schema(Kind, integrations.LevelOrg); ok {
		t.Error("the sink must be install-level only")
	}
}

func TestSchemaMarksCredentialsWriteOnly(t *testing.T) {
	var s struct {
		Properties map[string]struct {
			WriteOnly bool `json:"writeOnly"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(New().Schema(integrations.LevelGlobal), &s); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"password", "token"} {
		if !s.Properties[n].WriteOnly {
			t.Errorf("%s is not writeOnly", n)
		}
	}
	for _, n := range []string{"url", "username", "tenant"} {
		if s.Properties[n].WriteOnly {
			t.Errorf("%s should be public", n)
		}
	}
}

func TestValidate(t *testing.T) {
	ok := map[string]any{"destination": "loki", "url": "https://loki.example.com/loki/api/v1/push"}
	cases := map[string]struct {
		pub  map[string]any
		sec  map[string]string
		want string
	}{
		"loki without auth":     {ok, nil, ""},
		"otlp":                  {map[string]any{"destination": "otlp", "url": "http://c:4318/v1/logs"}, nil, ""},
		"basic complete":        {with(ok, "auth", "basic", "username", "u"), map[string]string{"password": testPassword}, ""},
		"basic without secret":  {with(ok, "auth", "basic", "username", "u"), nil, "username and a password"},
		"basic without user":    {with(ok, "auth", "basic"), map[string]string{"password": testPassword}, "username and a password"},
		"bearer complete":       {with(ok, "auth", "bearer"), map[string]string{"token": testToken}, ""},
		"bearer without token":  {with(ok, "auth", "bearer"), nil, "needs a token"},
		"bearer with a space":   {with(ok, "auth", "bearer"), map[string]string{"token": "a b"}, "one word"},
		"bad destination":       {map[string]any{"destination": "syslog", "url": "https://x"}, nil, "destination"},
		"ftp url":               {map[string]any{"destination": "loki", "url": "ftp://x/y"}, nil, "http or https"},
		"no host":               {map[string]any{"destination": "loki", "url": "https:///push"}, nil, "http or https"},
		"credentials in url":    {map[string]any{"destination": "loki", "url": "https://u:p@x/y"}, nil, "must not carry"},
		"bad environment":       {with(ok, "environment", "a b"), nil, "environment"},
		"tenant with a newline": {with(ok, "tenant", "a\nb"), nil, "one line"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			err := New().Validate(context.Background(), integrations.LevelGlobal, cfg(c.pub, c.sec))
			switch {
			case c.want == "" && err != nil:
				t.Fatalf("unexpected: %v", err)
			case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
				t.Fatalf("err = %v, want %q", err, c.want)
			}
			if err != nil && (strings.Contains(err.Error(), testPassword) || strings.Contains(err.Error(), testToken)) {
				t.Errorf("error carries a secret: %v", err)
			}
		})
	}
}

func with(m map[string]any, kv ...string) map[string]any {
	out := map[string]any{}
	for k, v := range m {
		out[k] = v
	}
	for i := 0; i+1 < len(kv); i += 2 {
		out[kv[i]] = kv[i+1]
	}
	return out
}

type captured struct {
	method, path, ctype, auth, tenant, ua string
	body                                  []byte
}

func fake(t *testing.T, status int, reply string) (*httptest.Server, func() []captured) {
	t.Helper()
	var mu sync.Mutex
	var got []captured
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = append(got, captured{r.Method, r.URL.Path, r.Header.Get("Content-Type"), r.Header.Get("Authorization"), r.Header.Get("X-Scope-OrgID"), r.UserAgent(), b})
		mu.Unlock()
		w.WriteHeader(status)
		_, _ = io.WriteString(w, reply)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []captured { mu.Lock(); defer mu.Unlock(); return append([]captured(nil), got...) }
}

func settings(t *testing.T, pub map[string]any, sec map[string]string) Settings {
	t.Helper()
	s, err := ParseSettings(cfg(pub, sec))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestLokiRequest(t *testing.T) {
	srv, calls := fake(t, http.StatusNoContent, "")
	s := settings(t, map[string]any{"destination": "loki", "url": srv.URL + "/loki/api/v1/push", "tenant": "huddle", "environment": "dev", "auth": "basic", "username": "svc"}, map[string]string{"password": testPassword})
	at := time.Unix(1700000000, 123)
	status, err := NewClient(s, srv.Client()).Send(context.Background(), Batch{
		Labels:  map[string]string{"organization": "acme", "kind-x": "y"},
		Entries: []Entry{{Time: at, Line: `{"a":1}`}, {Time: at.Add(time.Second), Line: `{"a":2}`}},
	})
	if err != nil || status != http.StatusNoContent {
		t.Fatalf("send = %d %v", status, err)
	}
	c := calls()
	if len(c) != 1 || c[0].method != http.MethodPost || c[0].path != "/loki/api/v1/push" || c[0].ctype != "application/json" || c[0].tenant != "huddle" {
		t.Fatalf("request = %+v", c)
	}
	if want := "Basic " + base64.StdEncoding.EncodeToString([]byte("svc:"+testPassword)); c[0].auth != want {
		t.Errorf("authorization = %q", c[0].auth)
	}
	var body struct {
		Streams []struct {
			Stream map[string]string `json:"stream"`
			Values [][2]string       `json:"values"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(c[0].body, &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Streams) != 1 || len(body.Streams[0].Values) != 2 {
		t.Fatalf("body = %s", c[0].body)
	}
	st := body.Streams[0]
	if st.Stream["organization"] != "acme" || st.Stream["environment"] != "dev" || st.Stream["kind_x"] != "y" {
		t.Errorf("labels = %v", st.Stream)
	}
	if st.Values[0] != [2]string{"1700000000000000123", `{"a":1}`} {
		t.Errorf("first value = %v", st.Values[0])
	}
	if strings.Contains(string(c[0].body), testPassword) {
		t.Error("the body carries the password")
	}
}

func TestOTLPRequestWithBearer(t *testing.T) {
	srv, calls := fake(t, http.StatusOK, "{}")
	s := settings(t, map[string]any{"destination": "otlp", "url": srv.URL + "/v1/logs", "environment": "prod", "auth": "bearer"}, map[string]string{"token": testToken})
	at := time.Unix(1700000000, 5)
	if _, err := NewClient(s, srv.Client()).Send(context.Background(), Batch{Labels: map[string]string{"organization": "acme"}, Entries: []Entry{{Time: at, Line: "hello"}}}); err != nil {
		t.Fatal(err)
	}
	c := calls()
	if len(c) != 1 || c[0].path != "/v1/logs" || c[0].auth != "Bearer "+testToken {
		t.Fatalf("request = %+v", c)
	}
	var body struct {
		ResourceLogs []struct {
			Resource struct {
				Attributes []struct {
					Key   string            `json:"key"`
					Value map[string]string `json:"value"`
				} `json:"attributes"`
			} `json:"resource"`
			ScopeLogs []struct {
				LogRecords []struct {
					TimeUnixNano string            `json:"timeUnixNano"`
					Body         map[string]string `json:"body"`
				} `json:"logRecords"`
			} `json:"scopeLogs"`
		} `json:"resourceLogs"`
	}
	if err := json.Unmarshal(c[0].body, &body); err != nil {
		t.Fatal(err)
	}
	attrs := map[string]string{}
	for _, a := range body.ResourceLogs[0].Resource.Attributes {
		attrs[a.Key] = a.Value["stringValue"]
	}
	if attrs["service.name"] != "huddle" || attrs["organization"] != "acme" || attrs["environment"] != "prod" {
		t.Errorf("attributes = %v", attrs)
	}
	rec := body.ResourceLogs[0].ScopeLogs[0].LogRecords[0]
	if rec.TimeUnixNano != "1700000000000000005" || rec.Body["stringValue"] != "hello" {
		t.Errorf("record = %+v", rec)
	}
}

func TestRefusalIsReportedWithoutCredentials(t *testing.T) {
	cases := []struct {
		status    int
		retryable bool
	}{{http.StatusUnauthorized, false}, {http.StatusBadRequest, false}, {http.StatusTooManyRequests, true}, {http.StatusBadGateway, true}}
	for _, c := range cases {
		// A destination that echoes the credential must not get it back out.
		srv, _ := fake(t, c.status, "denied for "+testToken)
		s := settings(t, map[string]any{"destination": "loki", "url": srv.URL, "auth": "bearer"}, map[string]string{"token": testToken})
		_, err := NewClient(s, srv.Client()).Send(context.Background(), Batch{Entries: []Entry{{Time: time.Now(), Line: "x"}}})
		se, ok := err.(*SendError)
		if !ok || se.Status != c.status || se.Retryable != c.retryable {
			t.Fatalf("status %d: err = %#v", c.status, err)
		}
		if strings.Contains(err.Error(), testToken) || !strings.Contains(err.Error(), "[redacted]") {
			t.Errorf("status %d: error = %q", c.status, err)
		}
	}
}

func TestUnreachableIsRetryable(t *testing.T) {
	srv, _ := fake(t, 204, "")
	url := srv.URL
	srv.Close()
	s := settings(t, map[string]any{"destination": "loki", "url": url}, nil)
	_, err := NewClient(s, nil).Send(context.Background(), Batch{Entries: []Entry{{Time: time.Now(), Line: "x"}}})
	if se, ok := err.(*SendError); !ok || !se.Retryable {
		t.Fatalf("err = %#v", err)
	}
}

func TestEmptyAndOversizedBatches(t *testing.T) {
	s := settings(t, map[string]any{"destination": "loki", "url": "http://127.0.0.1:1/x"}, nil)
	c := NewClient(s, nil)
	if _, err := c.Send(context.Background(), Batch{}); err == nil {
		t.Error("an empty batch was sent")
	}
	big := strings.Repeat("x", MaxBodyBytes)
	if _, err := c.Send(context.Background(), Batch{Entries: []Entry{{Time: time.Now(), Line: big}}}); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Errorf("an oversized batch: %v", err)
	}
}

func TestTestSendsOneLine(t *testing.T) {
	srv, calls := fake(t, http.StatusNoContent, "")
	host := hostStub{hc: srv.Client()}
	res, err := New().Test(context.Background(), host, cfg(map[string]any{"destination": "loki", "url": srv.URL + "/loki/api/v1/push"}, nil))
	if err != nil || !res.OK || !strings.Contains(res.Message, "HTTP 204") {
		t.Fatalf("result = %+v %v", res, err)
	}
	c := calls()
	if len(c) != 1 || !strings.Contains(string(c[0].body), "Huddle transcript sink test") {
		t.Fatalf("calls = %+v", c)
	}
	srv2, _ := fake(t, http.StatusForbidden, "no")
	res, err = New().Test(context.Background(), hostStub{hc: srv2.Client()}, cfg(map[string]any{"destination": "otlp", "url": srv2.URL}, nil))
	if err != nil || res.OK || !strings.Contains(res.Message, "HTTP 403") {
		t.Fatalf("refused result = %+v %v", res, err)
	}
}

type hostStub struct{ hc *http.Client }

func (hostStub) Open([]byte) (map[string]string, error) { return nil, nil }
func (hostStub) Audit(string, string) error             { return nil }
func (h hostStub) HTTP() *http.Client                   { return h.hc }
