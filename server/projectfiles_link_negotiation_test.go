package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// One file URL for people and tools (IMM-3480).
func TestLinkNegotiation(t *testing.T) {
	t.Parallel()
	rig := newViewRig(t)
	const u = "/files/" + readProject + "/docs/index.html"
	cases := []struct {
		name    string
		query   string
		headers map[string]string
		view    bool
	}{
		{"navigate", "", map[string]string{"Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"}, true},
		{"dest document only", "", map[string]string{"Sec-Fetch-Dest": "document"}, true},
		{"accept html", "", map[string]string{"Accept": "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"}, true},
		{"curl", "", map[string]string{"Accept": "*/*"}, false},
		{"no headers", "", nil, false},
		{"json", "", map[string]string{"Accept": "application/json"}, false},
		{"wildcard preferred", "", map[string]string{"Accept": "*/*,text/html;q=0.5"}, false},
		{"image subresource", "", map[string]string{"Sec-Fetch-Mode": "no-cors", "Sec-Fetch-Dest": "image", "Accept": "text/html"}, false},
		{"iframe navigation", "", map[string]string{"Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "iframe"}, false},
		{"raw wins over navigation", "?raw=1", map[string]string{"Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"}, false},
		{"view wins over curl", "?view=1", map[string]string{"Accept": "*/*"}, true},
		{"view wins over no headers", "?view=1", nil, true},
	}
	for _, c := range cases {
		req := httptest.NewRequest(http.MethodGet, u+c.query, nil)
		req.AddCookie(&http.Cookie{Name: SessionCookie, Value: testSessionID})
		for k, v := range c.headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		rig.h.ServeHTTP(rec, req)
		if c.view {
			if rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), "/view/") {
				t.Errorf("%s: = %d, Location %q, want a view redirect", c.name, rec.Code, rec.Header().Get("Location"))
			}
			assertViewHeaders(t, c.name, rec)
		} else if rec.Code != http.StatusOK || rec.Body.String() != "BODY" || rec.Header().Get("Location") != "" {
			t.Errorf("%s: = %d %q, want the raw bytes", c.name, rec.Code, rec.Body)
		}
		if got := rec.Header().Get("Vary"); got != "Accept, Sec-Fetch-Mode, Sec-Fetch-Dest" {
			t.Errorf("%s: Vary = %q", c.name, got)
		}
	}
}

// A bearer request (a personal token acts as its user) is a tool: it is never
// sent a view token, whatever its headers say.
func TestLinkNegotiationBearerIsRaw(t *testing.T) {
	t.Parallel()
	nav := map[string]string{"Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document", "Accept": "text/html"}
	for _, auth := range []string{"Bearer abc", "bearer abc"} {
		req := httptest.NewRequest(http.MethodGet, "/files/p/docs/index.html", nil)
		req.Header.Set("Authorization", auth)
		for k, v := range nav {
			req.Header.Set(k, v)
		}
		ctx := noteRequestSession(req.Context(), &Session{UserID: testSub})
		if wantsView(req.WithContext(ctx)) {
			t.Errorf("%q: wanted a view", auth)
		}
	}
	// The same headers from a signed-in browser are a view.
	req := httptest.NewRequest(http.MethodGet, "/files/p/docs/index.html", nil)
	for k, v := range nav {
		req.Header.Set(k, v)
	}
	if !wantsView(req.WithContext(noteRequestSession(req.Context(), &Session{UserID: testSub}))) {
		t.Error("a browser navigation was not a view")
	}
}

func TestAcceptPrefersHTML(t *testing.T) {
	t.Parallel()
	for accept, want := range map[string]bool{
		"": false, "*/*": false, "text/html": true, "TEXT/HTML; q=0.9": true, "text/html;q=0": false,
		"text/html,*/*;q=0.8": true, "text/html;q=0.5,*/*": false, "application/json": false, "text/plain,text/html": true,
	} {
		if got := acceptPrefersHTML(accept); got != want {
			t.Errorf("%q = %v, want %v", accept, got, want)
		}
	}
}
