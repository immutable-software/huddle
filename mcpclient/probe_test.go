package mcpclient

import (
	"context"
	"crypto/x509"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestProbeListsAndForgetsTheSession(t *testing.T) {
	f := newFake(t, func(f *fake) { f.token = "" })
	c := newClient(Options{})
	defer c.Close()
	tools, err := c.Probe(context.Background(), Target{URL: f.srv.URL, Transport: TransportHTTP})
	if err != nil || len(tools) == 0 {
		t.Fatalf("probe: %v %s", err, tools)
	}
	if n := c.Sessions(); n != 0 {
		t.Fatalf("a probe left %d cached sessions", n)
	}
	c.mu.Lock()
	n := len(c.entries)
	c.mu.Unlock()
	if n != 0 {
		t.Fatalf("a probe left %d entries", n)
	}
}

func TestProbeStatusIsTyped(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "secret-body", http.StatusForbidden)
	}))
	defer srv.Close()
	c := newClient(Options{})
	defer c.Close()
	_, err := c.Probe(context.Background(), Target{URL: srv.URL})
	var se *StatusError
	if !errors.As(err, &se) || se.Code != 403 || !errors.Is(err, ErrUnreachable) {
		t.Fatalf("want a 403 StatusError that is an ErrUnreachable, got %v", err)
	}
	if got := err.Error(); got != "mcpclient: server unreachable: status 403" {
		t.Fatalf("text changed: %q", got)
	}
}

func TestProbeNotMCP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html>hi</html>"))
	}))
	defer srv.Close()
	c := newClient(Options{})
	defer c.Close()
	_, err := c.Probe(context.Background(), Target{URL: srv.URL})
	if !errors.Is(err, ErrNotMCP) || !errors.Is(err, ErrUnreachable) {
		t.Fatalf("want ErrNotMCP and ErrUnreachable, got %v", err)
	}
}

func TestProbeTLSErrorIsReachableByErrorsAs(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	c := newClient(Options{})
	defer c.Close()
	_, err := c.Probe(context.Background(), Target{URL: srv.URL})
	var ua x509.UnknownAuthorityError
	if !errors.As(err, &ua) || !errors.Is(err, ErrUnreachable) {
		t.Fatalf("want an unknown authority error inside ErrUnreachable, got %v", err)
	}
}
