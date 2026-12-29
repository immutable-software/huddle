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

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/andrewmyhre/huddle/integrations"
	"github.com/andrewmyhre/huddle/integrations/github"
	"github.com/andrewmyhre/huddle/integrations/transcriptsink"
	"github.com/andrewmyhre/huddle/secretbox"
)

// The Transcript sink install integration (IMM-3673) over the real test
// Postgres and a fake Loki (httptest). Never a real destination.

const sinkPassword = "sink-pw-do-not-leak-9f3a"

type sinkRig struct {
	t    *testing.T
	api  *InstallIntegrationsAPI
	logs *observer.ObservedLogs
	srv  *httptest.Server

	mu     sync.Mutex
	hits   []string
	tenant string
	auth   string
	status int
}

func newSinkRig(t *testing.T) *sinkRig {
	t.Helper()
	pool := testDBPool(t)
	box, err := secretbox.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	reg := integrations.NewRegistry()
	for _, k := range []integrations.Integration{github.New(), transcriptsink.New()} {
		if err := reg.Register(k); err != nil {
			t.Fatal(err)
		}
	}
	global := integrations.LoadGlobal(context.Background(), reg, func(string) string { return "" }, func(string) ([]byte, error) { return nil, http.ErrMissingFile })
	core, logs := observer.New(zapcore.DebugLevel)
	r := &sinkRig{t: t, logs: logs, status: http.StatusNoContent}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.hits = append(r.hits, req.URL.Path+" "+string(b))
		r.tenant, r.auth = req.Header.Get("X-Scope-OrgID"), req.Header.Get("Authorization")
		st := r.status
		r.mu.Unlock()
		w.WriteHeader(st)
	}))
	t.Cleanup(r.srv.Close)
	r.api = NewInstallIntegrationsAPI(pool, box, reg, global, instPublicURL, zap.New(core)).WithTestClient(r.srv.Client())
	return r
}

func (r *sinkRig) put() *SetInstallIntegrationInput {
	in := &SetInstallIntegrationInput{Kind: integrations.KindTranscriptSink}
	in.Body.Config = map[string]any{"destination": "loki", "url": r.srv.URL + "/loki/api/v1/push", "tenant": "huddle", "environment": "dev", "auth": "basic", "username": "svc"}
	in.Body.Secrets = map[string]string{"password": sinkPassword}
	return in
}

func (r *sinkRig) ctx() context.Context {
	return noteRequestSession(context.Background(), &Session{UserID: instAdmin, Email: instAdmin + "@example.com"})
}

func TestTranscriptSinkSavesSealedAndNeverReturnsTheCredential(t *testing.T) {
	t.Parallel()
	r := newSinkRig(t)
	ctx := r.ctx()
	out, err := r.api.Set(ctx, r.put())
	if err != nil {
		t.Fatalf("set: %v", err)
	}
	if out.Body.Status.State != "configured" || !out.Body.CanTest || strings.Join(out.Body.SecretsSet, ",") != "password" {
		t.Fatalf("answer = %+v", out.Body)
	}
	list, err := r.api.List(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	answers, _ := json.Marshal([]any{out, list})
	row, err := r.api.q.GetInstallIntegration(ctx, integrations.KindTranscriptSink)
	if err != nil {
		t.Fatal(err)
	}
	var audit string
	if err := r.api.pool.QueryRow(ctx, `SELECT string_agg(detail, ';') FROM instance_audit_events WHERE subject = 'transcript_sink'`).Scan(&audit); err != nil {
		t.Fatal(err)
	}
	var logged strings.Builder
	for _, e := range r.logs.All() {
		logged.WriteString(e.Message)
		for _, f := range e.Context {
			logged.WriteString(" " + f.Key + "=" + f.String)
		}
	}
	for where, text := range map[string]string{"answers": string(answers), "row": string(row.Config) + string(row.SecretsCiphertext), "audit": audit, "logs": logged.String()} {
		if strings.Contains(text, sinkPassword) {
			t.Errorf("%s hold the password", where)
		}
	}
	// A save without the secret keeps it; a Test then still authenticates.
	in := r.put()
	in.Body.Secrets = nil
	if _, err := r.api.Set(ctx, in); err != nil {
		t.Fatalf("set without the secret: %v", err)
	}
	res, err := r.api.Test(ctx, &InstallIntegrationInput{Kind: integrations.KindTranscriptSink})
	if err != nil || !res.Body.OK {
		t.Fatalf("test = %+v %v", res, err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.hits) != 1 || !strings.HasPrefix(r.hits[0], "/loki/api/v1/push ") || !strings.Contains(r.hits[0], "Huddle transcript sink test") || !strings.Contains(r.hits[0], `"environment":"dev"`) {
		t.Errorf("fake Loki saw %v", r.hits)
	}
	if r.tenant != "huddle" || !strings.HasPrefix(r.auth, "Basic ") {
		t.Errorf("tenant %q auth %q", r.tenant, r.auth)
	}
	if strings.Contains(res.Body.Message, sinkPassword) {
		t.Error("the test message carries the password")
	}
}

func TestTranscriptSinkSaveRefusesBadConfig(t *testing.T) {
	t.Parallel()
	r := newSinkRig(t)
	in := r.put()
	in.Body.Secrets = nil // basic auth without a password
	if _, err := r.api.Set(r.ctx(), in); err == nil || strings.Contains(err.Error(), sinkPassword) {
		t.Fatalf("a basic-auth config without a password was accepted: %v", err)
	}
	if _, err := r.api.Test(r.ctx(), &InstallIntegrationInput{Kind: integrations.KindTranscriptSink}); err == nil || !strings.Contains(err.Error(), "no valid install-level config") {
		t.Errorf("test with nothing configured: %v", err)
	}
}

func TestTranscriptSinkTestReportsARefusal(t *testing.T) {
	t.Parallel()
	r := newSinkRig(t)
	if _, err := r.api.Set(r.ctx(), r.put()); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	r.status = http.StatusUnauthorized
	r.mu.Unlock()
	res, err := r.api.Test(r.ctx(), &InstallIntegrationInput{Kind: integrations.KindTranscriptSink})
	if err != nil || res.Body.OK || !strings.Contains(res.Body.Message, "HTTP 401") {
		t.Fatalf("test = %+v %v", res, err)
	}
}

func TestInstallTestRefusesAKindWithoutOne(t *testing.T) {
	t.Parallel()
	r := newSinkRig(t)
	if _, err := r.api.Test(r.ctx(), &InstallIntegrationInput{Kind: integrations.KindGitHub}); err == nil || !strings.Contains(err.Error(), "no install-level test") {
		t.Errorf("github: %v", err)
	}
	if _, err := r.api.Test(r.ctx(), &InstallIntegrationInput{Kind: "nope"}); err == nil {
		t.Error("an unknown kind was tested")
	}
}

