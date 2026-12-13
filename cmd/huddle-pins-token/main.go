// Command huddle-pins-token prints a short-lived GitHub App installation token
// that can write the contents of one repository and nothing else. The manual
// bump-prod-pins pipeline step uses it to push the `deploy` branch
// (docs/deploy-config.md, "Deploying prod"). It replaces a write deploy key,
// which an organization on GitHub's free plan cannot enable.
//
// Inputs come from the environment, never from flags, so the private key does
// not appear in a process listing:
//
//	PINS_APP_CLIENT_ID        the App's client ID (the JWT issuer)
//	PINS_APP_INSTALLATION_ID  the App's installation on the repository owner
//	PINS_APP_KEY              the App's private key, PEM (PKCS#1 or PKCS#8)
//	PINS_REPO                 owner/name of the one repository the token may write
//
// It uses only the standard library, so `go run` compiles it in seconds.
package main

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// apiBase is GitHub's REST API; tests point it at a fake.
var apiBase = "https://api.github.com"

func main() {
	tok, err := run(os.Getenv, time.Now())
	if err != nil {
		fmt.Fprintln(os.Stderr, "huddle-pins-token:", err)
		os.Exit(1)
	}
	fmt.Println(tok)
}

func run(getenv func(string) string, now time.Time) (string, error) {
	// Trim what a pasted secret may carry; the PEM is left as it is.
	clientID := strings.TrimSpace(getenv("PINS_APP_CLIENT_ID"))
	installation := strings.TrimSpace(getenv("PINS_APP_INSTALLATION_ID"))
	keyPEM := getenv("PINS_APP_KEY")
	repo := strings.TrimSpace(getenv("PINS_REPO"))
	for _, v := range []struct{ name, val string }{
		{"PINS_APP_CLIENT_ID", clientID}, {"PINS_APP_INSTALLATION_ID", installation},
		{"PINS_APP_KEY", keyPEM}, {"PINS_REPO", repo},
	} {
		if strings.TrimSpace(v.val) == "" {
			return "", fmt.Errorf("%s is empty or missing", v.name)
		}
	}
	if strings.Trim(installation, "0123456789") != "" {
		return "", fmt.Errorf("PINS_APP_INSTALLATION_ID %q is not a number", installation)
	}
	owner, name, ok := strings.Cut(repo, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return "", fmt.Errorf("PINS_REPO %q is not owner/name", repo)
	}
	key, err := parseKey(keyPEM)
	if err != nil {
		return "", err
	}
	jwt, err := appJWT(clientID, key, now)
	if err != nil {
		return "", err
	}
	return installationToken(jwt, installation, name)
}

func parseKey(s string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(s))
	if block == nil {
		return nil, errors.New("PINS_APP_KEY is not a PEM private key")
	}
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return k, nil
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, errors.New("PINS_APP_KEY is not an RSA private key")
	}
	rk, ok := k.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("PINS_APP_KEY is not an RSA private key")
	}
	return rk, nil
}

// appJWT signs the App JWT GitHub expects: RS256, issued a minute in the past
// to allow for clock drift, valid for nine minutes (GitHub's limit is ten).
func appJWT(clientID string, key *rsa.PrivateKey, now time.Time) (string, error) {
	enc := base64.RawURLEncoding
	header := enc.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claims, err := json.Marshal(map[string]any{
		"iat": now.Add(-time.Minute).Unix(),
		"exp": now.Add(9 * time.Minute).Unix(),
		"iss": clientID,
	})
	if err != nil {
		return "", err
	}
	signing := header + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return signing + "." + enc.EncodeToString(sig), nil
}

// installationToken asks for a token narrowed to one repository and to
// contents: write, whatever else the App's installation may grant.
func installationToken(jwt, installation, repoName string) (string, error) {
	body, _ := json.Marshal(map[string]any{
		"repositories": []string{repoName},
		"permissions":  map[string]string{"contents": "write"},
	})
	req, err := http.NewRequest(http.MethodPost, apiBase+"/app/installations/"+installation+"/access_tokens", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+jwt)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusCreated {
		var e struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(raw, &e)
		return "", fmt.Errorf("GitHub refused the installation token: HTTP %d: %s", resp.StatusCode, e.Message)
	}
	var out struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.Token == "" {
		return "", errors.New("GitHub returned no installation token")
	}
	return out.Token, nil
}
