package transcriptsink

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Entry is one log line: a time and the line itself (a JSON document).
type Entry struct {
	Time time.Time
	Line string
}

// Batch is lines that share their labels. Keep label values low-cardinality
// (environment, organization slug); session and user belong in the line.
type Batch struct {
	Labels  map[string]string
	Entries []Entry
}

// MaxBodyBytes caps a request body; Send refuses a larger batch so the shipper
// can split it (a destination refuses a very large push anyway).
const MaxBodyBytes = 4 << 20

const maxErrBody = 300

// SendError is a refused or failed send. Retryable is true for a transport
// failure, a 429 and a 5xx; a 4xx the destination means (bad credentials,
// bad request) is not worth retrying until the settings change.
type SendError struct {
	Status    int
	Retryable bool
	Msg       string
}

func (e *SendError) Error() string { return e.Msg }

// Client sends batches to the configured destination.
type Client struct {
	s  Settings
	hc *http.Client
}

// NewClient returns a client over hc, which supplies the address rules.
func NewClient(s Settings, hc *http.Client) *Client {
	if hc == nil {
		hc = http.DefaultClient
	}
	return &Client{s: s, hc: hc}
}

var labelNameFix = strings.NewReplacer("-", "_", ".", "_", " ", "_")

func (c *Client) labels(b Batch) map[string]string {
	out := map[string]string{}
	for k, v := range b.Labels {
		out[labelNameFix.Replace(k)] = v
	}
	if c.s.Environment != "" {
		out["environment"] = c.s.Environment
	}
	return out
}

// body encodes the batch for the destination.
func (c *Client) body(b Batch) ([]byte, error) {
	labels := c.labels(b)
	if c.s.Destination == DestOTLP {
		return otlpBody(labels, b.Entries)
	}
	values := make([][2]string, 0, len(b.Entries))
	for _, e := range b.Entries {
		values = append(values, [2]string{strconv.FormatInt(e.Time.UnixNano(), 10), e.Line})
	}
	return json.Marshal(map[string]any{"streams": []any{map[string]any{"stream": labels, "values": values}}})
}

func otlpBody(labels map[string]string, entries []Entry) ([]byte, error) {
	type kv = map[string]any
	str := func(v string) kv { return kv{"stringValue": v} }
	names := make([]string, 0, len(labels))
	for k := range labels {
		names = append(names, k)
	}
	sort.Strings(names)
	attrs := []kv{{"key": "service.name", "value": str("huddle")}}
	for _, k := range names {
		attrs = append(attrs, kv{"key": k, "value": str(labels[k])})
	}
	recs := make([]kv, 0, len(entries))
	for _, e := range entries {
		ns := strconv.FormatInt(e.Time.UnixNano(), 10)
		recs = append(recs, kv{"timeUnixNano": ns, "observedTimeUnixNano": ns, "severityNumber": 9, "severityText": "INFO", "body": str(e.Line)})
	}
	return json.Marshal(kv{"resourceLogs": []kv{{
		"resource":  kv{"attributes": attrs},
		"scopeLogs": []kv{{"scope": kv{"name": "huddle.transcript"}, "logRecords": recs}},
	}}})
}

// Send posts the batch. It returns the HTTP status of an accepted push. The
// error never carries a credential.
func (c *Client) Send(ctx context.Context, b Batch) (int, error) {
	if len(b.Entries) == 0 {
		return 0, &SendError{Msg: "nothing to send"}
	}
	body, err := c.body(b)
	if err != nil {
		return 0, &SendError{Msg: "encode the batch: " + c.redact(err.Error())}
	}
	if len(body) > MaxBodyBytes {
		return 0, &SendError{Msg: fmt.Sprintf("the batch is %d bytes, over the %d byte limit", len(body), MaxBodyBytes)}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.s.URL, bytes.NewReader(body))
	if err != nil {
		return 0, &SendError{Msg: "build the request: " + c.redact(err.Error())}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "huddle-transcript-sink")
	if c.s.Tenant != "" {
		req.Header.Set("X-Scope-OrgID", c.s.Tenant)
	}
	switch c.s.Auth {
	case AuthBasic:
		req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(c.s.Username+":"+c.s.Password)))
	case AuthBearer:
		req.Header.Set("Authorization", "Bearer "+c.s.Token)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
			return 0, &SendError{Retryable: true, Msg: "the destination did not answer in time"}
		}
		return 0, &SendError{Retryable: true, Msg: "the destination could not be reached: " + c.redact(errText(err))}
	}
	defer resp.Body.Close()
	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrBody))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return resp.StatusCode, nil
	}
	msg := fmt.Sprintf("the destination answered HTTP %d", resp.StatusCode)
	if t := strings.TrimSpace(c.redact(string(snippet))); t != "" {
		msg += ": " + t
	}
	return resp.StatusCode, &SendError{Status: resp.StatusCode, Retryable: resp.StatusCode == 429 || resp.StatusCode >= 500, Msg: msg}
}

// errText is the cause of a transport error without the request URL the net/http
// wrapper adds (the URL is the Admin's own, but a query string may hold a key).
func errText(err error) string {
	var ue interface{ Unwrap() error }
	if errors.As(err, &ue) && ue.Unwrap() != nil {
		return ue.Unwrap().Error()
	}
	return err.Error()
}

// redact removes every credential value from s.
func (c *Client) redact(s string) string {
	for _, sec := range c.s.secrets() {
		s = strings.ReplaceAll(s, sec, "[redacted]")
	}
	if c.s.Auth == AuthBasic {
		s = strings.ReplaceAll(s, base64.StdEncoding.EncodeToString([]byte(c.s.Username+":"+c.s.Password)), "[redacted]")
	}
	return s
}
