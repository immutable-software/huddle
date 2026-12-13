package main

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testKey(t *testing.T) (*rsa.PrivateKey, string) {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)})
	return k, string(p)
}

// TestRunRequestsANarrowToken checks the JWT is signed by the App key with the
// client ID as issuer, and that the token is asked for one repository with
// contents: write only.
func TestRunRequestsANarrowToken(t *testing.T) {
	key, keyPEM := testKey(t)
	now := time.Unix(1_800_000_000, 0)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/app/installations/42/access_tokens" {
			t.Errorf("request %s %s", r.Method, r.URL.Path)
		}
		jwt := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		parts := strings.Split(jwt, ".")
		if len(parts) != 3 {
			t.Fatalf("jwt %q", jwt)
		}
		sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
		sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
		if err := rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, sum[:], sig); err != nil {
			t.Errorf("jwt signature: %v", err)
		}
		var claims struct {
			Iss      string
			Iat, Exp int64
		}
		raw, _ := base64.RawURLEncoding.DecodeString(parts[1])
		_ = json.Unmarshal(raw, &claims)
		if claims.Iss != "Iv-client" || claims.Iat != now.Unix()-60 || claims.Exp != now.Unix()+540 {
			t.Errorf("claims %+v", claims)
		}
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Repositories []string
			Permissions  map[string]string
		}
		_ = json.Unmarshal(body, &req)
		if len(req.Repositories) != 1 || req.Repositories[0] != "huddle" || len(req.Permissions) != 1 || req.Permissions["contents"] != "write" {
			t.Errorf("token request %s", body)
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"token":"ghs_test"}`))
	}))
	defer srv.Close()
	old := apiBase
	apiBase = srv.URL
	t.Cleanup(func() { apiBase = old })
	env := map[string]string{
		"PINS_APP_CLIENT_ID": "Iv-client", "PINS_APP_INSTALLATION_ID": "42",
		"PINS_APP_KEY": keyPEM, "PINS_REPO": "immutable-software/huddle",
	}
	env["PINS_APP_INSTALLATION_ID"] += "\n" // a pasted secret's newline is trimmed
	tok, err := run(func(k string) string { return env[k] }, now)
	if err != nil || tok != "ghs_test" {
		t.Fatalf("run = %q, %v", tok, err)
	}
}

func TestRunRejectsBadInput(t *testing.T) {
	_, keyPEM := testKey(t)
	base := map[string]string{
		"PINS_APP_CLIENT_ID": "Iv-client", "PINS_APP_INSTALLATION_ID": "42",
		"PINS_APP_KEY": keyPEM, "PINS_REPO": "immutable-software/huddle",
	}
	for name, change := range map[string][2]string{
		"missing key":   {"PINS_APP_KEY", ""},
		"not a pem":     {"PINS_APP_KEY", "nope"},
		"missing id":    {"PINS_APP_INSTALLATION_ID", ""},
		"bare repo":     {"PINS_REPO", "huddle"},
		"nested repo":   {"PINS_REPO", "a/b/c"},
		"missing owner": {"PINS_REPO", "/huddle"},
		"id not number": {"PINS_APP_INSTALLATION_ID", "42/x"},
	} {
		env := map[string]string{}
		for k, v := range base {
			env[k] = v
		}
		env[change[0]] = change[1]
		if _, err := run(func(k string) string { return env[k] }, time.Now()); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestRunReportsRefusal(t *testing.T) {
	_, keyPEM := testKey(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"message":"There is at least one repository that does not exist"}`))
	}))
	defer srv.Close()
	old := apiBase
	apiBase = srv.URL
	t.Cleanup(func() { apiBase = old })
	env := map[string]string{
		"PINS_APP_CLIENT_ID": "Iv-client", "PINS_APP_INSTALLATION_ID": "42",
		"PINS_APP_KEY": keyPEM, "PINS_REPO": "immutable-software/huddle",
	}
	_, err := run(func(k string) string { return env[k] }, time.Now())
	if err == nil || !strings.Contains(err.Error(), "HTTP 422") || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("err = %v", err)
	}
}
