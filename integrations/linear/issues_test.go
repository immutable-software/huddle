package linear

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The issue state query (IMM-3370) against the fake Linear.

const issuesJS = `{"data":{"issues":{"nodes":[` +
	`{"id":"i-1","identifier":"IMM-1","url":"https://linear.app/acme/issue/IMM-1/slug","updatedAt":"2026-12-14T11:00:00.000Z","team":{"id":"` + teamA + `","key":"IMM"},"state":{"id":"s-1","name":"In Review","type":"started"}},` +
	`{"id":"i-2","identifier":"OPS-2","url":"https://linear.app/acme/issue/OPS-2","updatedAt":"2026-12-14T11:00:00.000Z","team":{"id":"` + teamB + `","key":"OPS"},"state":{"id":"s-2","name":"Todo","type":"unstarted"}},` +
	`{"id":"i-3","identifier":"IMM-3","url":"https://evil.example/IMM-3","updatedAt":"2026-12-14T11:00:00.000Z","team":{"id":"` + teamA + `","key":"IMM"},"state":{"id":"s-1","name":"Todo","type":"unstarted"}},` +
	`{"id":"i-4","identifier":"IMM-4","url":"https://linear.app/acme/issue/IMM-4","updatedAt":"2026-12-14T11:00:00.000Z","team":{"id":"` + teamA + `","key":"IMM"},"state":{"id":"s-1","name":"Odd","type":"weird"}}` +
	`]}}}`

func TestIssuesQuery(t *testing.T) {
	f := newFakeLinear(t)
	f.workspace = issuesJS
	got, rl, err := NewClient(testApp, f.client()).Issues(context.Background(), "tok", teamA, []int{1, 3, 4})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("issues = %+v, want only IMM-1 (another team's, a foreign URL and an unknown state type are dropped)", got)
	}
	i := got[0]
	if i.Identifier != "IMM-1" || i.TeamKey != "IMM" || i.StateName != "In Review" || i.StateType != "started" || i.URL != "https://linear.app/acme/issue/IMM-1/slug" ||
		!i.UpdatedAt.Equal(time.Date(2026, 12, 14, 11, 0, 0, 0, time.UTC)) {
		t.Errorf("issue = %+v", i)
	}
	if rl.Remaining != -1 {
		t.Errorf("no headers: remaining = %d, want -1", rl.Remaining)
	}
	if f.auth[0] != "Bearer tok" || f.hosts[0] != "https://api.linear.app" {
		t.Errorf("auth %v hosts %v", f.auth, f.hosts)
	}
	for _, bad := range [][]int{nil, make([]int, MaxIssuesPerQuery+1)} {
		if _, _, err := NewClient(testApp, f.client()).Issues(context.Background(), "tok", teamA, bad); err == nil {
			t.Errorf("%d numbers were accepted", len(bad))
		}
	}
	if _, _, err := NewClient(testApp, f.client()).Issues(context.Background(), "tok", "not-a-team", []int{1}); err == nil {
		t.Error("a bad team id was accepted")
	}
}

func TestIssuesRefusedAndRateLimited(t *testing.T) {
	cases := []struct {
		status int
		body   string
		hdr    map[string]string
		check  func(t *testing.T, err error)
	}{
		{401, ``, nil, func(t *testing.T, err error) {
			if !errors.Is(err, ErrRefused) {
				t.Errorf("401: %v", err)
			}
		}},
		{200, `{"errors":[{"extensions":{"code":"AUTHENTICATION_ERROR"}}]}`, nil, func(t *testing.T, err error) {
			if !errors.Is(err, ErrRefused) {
				t.Errorf("auth error: %v", err)
			}
		}},
		{400, `{"errors":[{"message":"Rate limit exceeded","extensions":{"code":"RATELIMITED"}}]}`,
			map[string]string{"X-RateLimit-Requests-Remaining": "0", "X-RateLimit-Requests-Reset": "1797249600000"}, func(t *testing.T, err error) {
				var rl *RateLimitedError
				if !errors.As(err, &rl) || !rl.Reset.Equal(time.UnixMilli(1797249600000)) {
					t.Errorf("RATELIMITED: %v", err)
				}
			}},
		{429, ``, map[string]string{"Retry-After": "90"}, func(t *testing.T, err error) {
			var rl *RateLimitedError
			if !errors.As(err, &rl) || rl.Reset.IsZero() {
				t.Errorf("429: %v", err)
			}
		}},
		{500, `oops`, nil, func(t *testing.T, err error) {
			var api *APIError
			if !errors.As(err, &api) || api.Status != 500 {
				t.Errorf("500: %v", err)
			}
		}},
	}
	for _, c := range cases {
		f := newFakeLinear(t)
		f.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for k, v := range c.hdr {
				w.Header().Set(k, v)
			}
			w.WriteHeader(c.status)
			_, _ = w.Write([]byte(c.body))
		})
		_, _, err := NewClient(testApp, f.client()).Issues(context.Background(), "tok", teamA, []int{1})
		c.check(t, err)
	}
}

func TestRateLimitOf(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	h := http.Header{}
	h.Set("X-RateLimit-Requests-Remaining", "40")
	h.Set("X-RateLimit-Requests-Reset", "1797249600000")
	h.Set("X-RateLimit-Complexity-Remaining", "9000")
	if rl := rateLimitOf(h, now); rl.Remaining != 40 || !rl.Reset.Equal(time.UnixMilli(1797249600000)) {
		t.Errorf("requests budget: %+v", rl)
	}
	// An empty complexity budget wins over a request budget left.
	h.Set("X-RateLimit-Complexity-Remaining", "0")
	h.Set("X-RateLimit-Complexity-Reset", "1797249700000")
	if rl := rateLimitOf(h, now); rl.Remaining != 0 || !rl.Reset.Equal(time.UnixMilli(1797249700000)) {
		t.Errorf("complexity spent: %+v", rl)
	}
	if rl := rateLimitOf(http.Header{"Retry-After": {"60"}}, now); rl.Remaining != -1 || !rl.Reset.Equal(now.Add(time.Minute)) {
		t.Errorf("retry-after: %+v", rl)
	}
}

func TestParseIssueKey(t *testing.T) {
	for in, want := range map[string]string{"IMM-1234": "IMM 1234", "A1-9": "A1 9", "imm-1": "", "IMM-0": "", "IMM-": "", "IMM": "", "JIRA_1-2": "",
		strings.Repeat("A", 17) + "-1": "", "IMM-1234567890": ""} {
		k, n, ok := ParseIssueKey(in)
		got := ""
		if ok {
			got = k + " " + strconv.Itoa(n)
		}
		if got != want {
			t.Errorf("ParseIssueKey(%q) = %q, want %q", in, got, want)
		}
	}
}
