package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// coreLike answers like core's callback: it clears a cookie, then writes a
// JSON problem with status, or a 302 to the app when status is 302.
func coreLike(status int) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: StateCookie, Value: "", Path: AuthStartPath, MaxAge: -1})
		if status == http.StatusFound {
			http.SetCookie(w, &http.Cookie{Name: SessionCookie, Value: "sid", Path: "/"})
			http.Redirect(w, r, AfterSignInPath, http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"title":"x","detail":"secret-code-123"}`))
	})
}

func TestSignInFailureRedirect(t *testing.T) {
	t.Parallel()
	// Each failure kind core's callback has: Google's error, state mismatch
	// and malformed state (400), a refused account (403), a store error
	// (503) and a failed exchange (502).
	for _, status := range []int{400, 403, 502, 503} {
		rec := httptest.NewRecorder()
		SignInFailureRedirect()(coreLike(status)).ServeHTTP(rec,
			httptest.NewRequest(http.MethodGet, AuthCallbackPath+"?error=access_denied&code=secret-code-123", nil))
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/?sign_in=failed" {
			t.Fatalf("status %d: got %d to %q", status, rec.Code, rec.Header().Get("Location"))
		}
		if rec.Body.Len() != 0 || strings.Contains(rec.Header().Get("Content-Type"), "json") {
			t.Fatalf("status %d: failure body leaked: %q %q", status, rec.Body.String(), rec.Header().Get("Content-Type"))
		}
		if len(rec.Result().Cookies()) != 1 || rec.Result().Cookies()[0].MaxAge >= 0 {
			t.Fatalf("status %d: the state cookie clearing was lost: %v", status, rec.Result().Cookies())
		}
	}
}

func TestSignInSuccessUnchanged(t *testing.T) {
	t.Parallel()
	rec := httptest.NewRecorder()
	SignInFailureRedirect()(coreLike(http.StatusFound)).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, AuthCallbackPath, nil))
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != AfterSignInPath {
		t.Fatalf("success became %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	if len(rec.Result().Cookies()) != 2 {
		t.Fatalf("success cookies = %v", rec.Result().Cookies())
	}
}

func TestSignInFailureRedirectOnlyTheCallback(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, AuthStartPath},
		{http.MethodGet, "/api/v1/me"},
		{http.MethodPost, AuthCallbackPath},
	} {
		rec := httptest.NewRecorder()
		SignInFailureRedirect()(coreLike(503)).ServeHTTP(rec, httptest.NewRequest(c.method, c.path, nil))
		if rec.Code != 503 {
			t.Fatalf("%s %s was rewritten to %d", c.method, c.path, rec.Code)
		}
	}
}

// TestSignInFailureRedirectOverTheRealCallback runs core's callback itself
// (the sign-in rig) behind the middleware: each failure kind redirects, the
// code and state never reach the redirect, and a success is core's own.
func TestSignInFailureRedirectOverTheRealCallback(t *testing.T) {
	t.Parallel()
	t.Run("google error", func(t *testing.T) {
		t.Parallel()
		rig := newSignInRig(t)
		rig.h = SignInFailureRedirect()(rig.h)
		rec := rig.do(http.MethodGet, AuthCallbackPath+"?error=access_denied")
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != SignInFailedPath {
			t.Fatalf("denied consent = %d to %q", rec.Code, rec.Header().Get("Location"))
		}
	})
	t.Run("state mismatch", func(t *testing.T) {
		t.Parallel()
		rig := newSignInRig(t)
		rig.h = SignInFailureRedirect()(rig.h)
		callback, _ := rig.start(t)
		rec := rig.do(http.MethodGet, callback) // no state cookie
		loc := rec.Header().Get("Location")
		if rec.Code != http.StatusFound || loc != SignInFailedPath || rec.Body.Len() != 0 {
			t.Fatalf("state mismatch = %d to %q, body %q", rec.Code, loc, rec.Body.String())
		}
		if strings.Contains(loc, "state") || strings.Contains(loc, "code") {
			t.Fatalf("the redirect carries sign-in values: %q", loc)
		}
	})
	t.Run("exchange error", func(t *testing.T) {
		t.Parallel()
		rig := newSignInRig(t)
		rig.h = SignInFailureRedirect()(rig.h)
		callback, stateCookie := rig.start(t)
		rig.google.tokenBody = `{"error":"invalid_client"}`
		rec := rig.do(http.MethodGet, callback, stateCookie)
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != SignInFailedPath {
			t.Fatalf("exchange error = %d to %q", rec.Code, rec.Header().Get("Location"))
		}
		if cookieNamed(rec, SessionCookie) != nil {
			t.Fatal("a failed sign-in set a session cookie")
		}
	})
	t.Run("success", func(t *testing.T) {
		t.Parallel()
		rig := newSignInRig(t)
		rig.h = SignInFailureRedirect()(rig.h)
		callback, stateCookie := rig.start(t)
		rec := rig.do(http.MethodGet, callback, stateCookie)
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != AfterSignInPath || cookieNamed(rec, SessionCookie) == nil {
			t.Fatalf("success = %d to %q", rec.Code, rec.Header().Get("Location"))
		}
	})
}
