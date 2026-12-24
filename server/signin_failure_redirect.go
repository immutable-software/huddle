package server

import (
	"net/http"
)

// SignInFailedPath is where a failed Google sign-in lands (IMM-3616): the
// home page, whose sign-in screen reads the sign_in=failed flag and says
// Google did not finish signing the person in.
const SignInFailedPath = "/?sign_in=failed"

// signInFailureRedirect turns every failed answer of core's sign-in callback
// into a redirect to SignInFailedPath. Core answers a denied consent, a state
// mismatch, a token exchange error, a refused account or an unavailable
// store with a JSON problem (4xx or 5xx); a browser that Google just sent
// back would show that raw. Core logs the reason itself, without the code,
// state or tokens, and this wrapper reads and logs none of them.
//
// Only the status is looked at. The body is dropped and the headers core
// already set stay, notably the Set-Cookie that clears the state and
// session cookies. A success (core's 302 to AfterSignInPath) passes
// through untouched.
func signInFailureRedirect() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != AuthCallbackPath {
				next.ServeHTTP(w, r)
				return
			}
			next.ServeHTTP(&failureRedirectWriter{ResponseWriter: w}, r)
		})
	}
}

// failureRedirectWriter swaps a failure status for the redirect and drops
// the failure's body.
type failureRedirectWriter struct {
	http.ResponseWriter
	wrote    bool
	redirect bool
}

func (f *failureRedirectWriter) WriteHeader(code int) {
	if f.wrote {
		return
	}
	f.wrote = true
	if code < http.StatusBadRequest {
		f.ResponseWriter.WriteHeader(code)
		return
	}
	f.redirect = true
	h := f.Header()
	h.Del("Content-Type")
	h.Del("Content-Length")
	h.Set("Location", SignInFailedPath)
	h.Set("Cache-Control", "no-store")
	f.ResponseWriter.WriteHeader(http.StatusFound)
}

func (f *failureRedirectWriter) Write(b []byte) (int, error) {
	if !f.wrote {
		f.WriteHeader(http.StatusOK)
	}
	if f.redirect {
		return len(b), nil
	}
	return f.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the real writer.
func (f *failureRedirectWriter) Unwrap() http.ResponseWriter { return f.ResponseWriter }
