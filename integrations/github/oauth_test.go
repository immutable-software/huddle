package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/andrewmyhre/huddle/integrations"
)

func TestWebBaseDerivation(t *testing.T) {
	for _, c := range []struct{ explicit, api, want string }{
		{"", DefaultAPIBase, "https://github.com"},
		{"", "https://ghe.example.com/api/v3", "https://ghe.example.com"},
		{"", "http://127.0.0.1:9", "http://127.0.0.1:9"},
		{"https://web.example.com/", DefaultAPIBase, "https://web.example.com"},
	} {
		got, err := webBase(c.explicit, c.api)
		if err != nil || got != c.want {
			t.Errorf("webBase(%q, %q) = %q, %v, want %q", c.explicit, c.api, got, err, c.want)
		}
	}
	for _, bad := range []string{"ftp://x", "https://u:p@x", "https://x?q=1", "https://x#f", "notaurl"} {
		if _, err := webBase(bad, DefaultAPIBase); err == nil {
			t.Errorf("webBase(%q) accepted", bad)
		}
	}
}

func TestClientIDAndSecretComeTogether(t *testing.T) {
	cfg := globalCfg(t, "")
	cfg.Public["client_id"] = "Iv1.abc"
	if _, err := ParseGlobal(cfg); err == nil {
		t.Error("client_id without client_secret accepted")
	}
	cfg.Secrets["client_secret"] = "s3cret-value"
	app, err := ParseGlobal(cfg)
	if err != nil || !app.OAuthConfigured() {
		t.Errorf("both set = %v, configured %v", err, app.OAuthConfigured())
	}
	if strings.Contains(fmt.Sprintf("%v %+v %#v", app, app, app), "s3cret-value") {
		t.Error("the client secret is printed")
	}
}

func oauthApp(t *testing.T, base string) AppConfig {
	cfg := globalCfg(t, base)
	cfg.Public["client_id"] = "Iv1.abc"
	cfg.Secrets["client_secret"] = "s3cret-value"
	app, err := ParseGlobal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return app
}

func TestExchangeCodeAndListing(t *testing.T) {
	var pages int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login/oauth/access_token":
			_ = r.ParseForm()
			if r.PostForm.Get("code") == "good" {
				fmt.Fprint(w, `{"access_token":"ghu_tok"}`)
				return
			}
			fmt.Fprint(w, `{"error":"bad_verification_code"}`)
		case "/user/installations":
			atomic.AddInt32(&pages, 1)
			if r.Header.Get("Authorization") != "Bearer ghu_tok" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			// Always a full page: the client must stop at its cap.
			var b strings.Builder
			b.WriteString(`{"installations":[`)
			for i := 0; i < 100; i++ {
				if i > 0 {
					b.WriteString(",")
				}
				fmt.Fprintf(&b, `{"id":%d,"app_id":5,"account":{"login":"acct-%d","type":"Organization"}}`, i+1, i+1)
			}
			b.WriteString(`]}`)
			fmt.Fprint(w, b.String())
		}
	}))
	defer srv.Close()
	c := NewClient(oauthApp(t, srv.URL), srv.Client())
	ctx := context.Background()
	if _, err := c.ExchangeCode(ctx, "nope"); !errors.Is(err, ErrOAuthRefused) {
		t.Errorf("bad code = %v", err)
	}
	if _, err := c.ExchangeCode(ctx, ""); !errors.Is(err, ErrOAuthRefused) {
		t.Errorf("empty code = %v", err)
	}
	tok, err := c.ExchangeCode(ctx, "good")
	if err != nil || tok.Reveal() != "ghu_tok" || strings.Contains(fmt.Sprint(tok), "ghu_tok") {
		t.Fatalf("exchange = %v, %v", tok, err)
	}
	list, err := c.UserInstallations(ctx, tok)
	if err != nil || len(list) != 100*maxUserInstallationPages || atomic.LoadInt32(&pages) != int32(maxUserInstallationPages) {
		t.Errorf("listing = %d rows over %d pages, %v", len(list), pages, err)
	} else if first := list[0]; first.ID != 1 || first.AppID != 5 || first.AccountLogin != "acct-1" || first.AccountType != "Organization" {
		t.Errorf("first installation = %+v", first)
	}
	if _, err := c.UserInstallations(ctx, Token{value: "other"}); !errors.Is(err, ErrOAuthRefused) {
		t.Errorf("a refused token = %v", err)
	}
	if _, err := NewClient(oauthApp(t, srv.URL), nil).ExchangeCode(ctx, "good"); err == nil {
		t.Error("a nil client reached GitHub")
	}
	_ = integrations.Config{}
}

// The link flow's authorize URL (IMM-3417) carries the client id, the state
// and the Setup URL as redirect_uri, all escaped; without a redirect URI it is
// left out so GitHub uses the App's registered callback URL.
func TestAuthorizeURL(t *testing.T) {
	app := oauthApp(t, "")
	got, err := url.Parse(app.AuthorizeURL("https://huddle.example.com/api/v1/integrations/github/setup", "a b&c=d"))
	if err != nil || got.Scheme != "https" || got.Host != "github.com" || got.Path != "/login/oauth/authorize" {
		t.Fatalf("authorize url = %v (%v)", got, err)
	}
	q := got.Query()
	if q.Get("client_id") != "Iv1.abc" || q.Get("state") != "a b&c=d" || q.Get("redirect_uri") != "https://huddle.example.com/api/v1/integrations/github/setup" {
		t.Errorf("query = %v", q)
	}
	if strings.Contains(got.String(), "s3cret-value") {
		t.Error("the client secret is in the authorize URL")
	}
	bare, _ := url.Parse(app.AuthorizeURL("", "s"))
	if _, ok := bare.Query()["redirect_uri"]; ok {
		t.Errorf("an empty redirect URI was sent: %v", bare)
	}
}
