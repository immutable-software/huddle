// Package egressproxy is the provider egress proxy's shared code (IMM-3317):
// the HMAC-signed token the API mints (and the proxy verifies), the address
// guard that decides which resolved IPs the proxy will dial, and the proxy
// handler itself. The API imports only the token half (Mint, Claims).
//
// A token names the destinations (host:port) one provider request may reach,
// the private CIDRs that request may reach, and an expiry. The proxy holds
// the shared key and nothing else: no database, no Kubernetes API.
package egressproxy

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"
)

// MinKeyLen is the shortest shared key accepted, in bytes.
const MinKeyLen = 32

// MaxTokenLen bounds what Verify parses, so a header cannot cost much.
const MaxTokenLen = 8 << 10

// Claims is what a token grants.
type Claims struct {
	// Hosts are the allowed destinations as host:port, compared
	// case-insensitively and exactly. A host is a DNS name or a canonical
	// IP literal (IPv6 in brackets).
	Hosts []string `json:"h"`
	// PrivateCIDRs are the private ranges the destination's resolved address
	// may fall in. Empty means no private address is reachable.
	PrivateCIDRs []string `json:"p,omitempty"`
	// Expires is the Unix time after which the token is refused.
	Expires int64 `json:"e"`
}

// Token errors. Verify returns one of these (wrapped) and nothing finer, so a
// caller cannot tell a tamper from a bad key.
var (
	ErrKey     = fmt.Errorf("egress proxy key must be at least %d bytes", MinKeyLen)
	ErrToken   = errors.New("malformed or forged egress proxy token")
	ErrExpired = errors.New("egress proxy token expired")
)

const macDomain = "huddle-egress-proxy-v1."

func sign(key []byte, payload string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(macDomain))
	m.Write([]byte(payload))
	return m.Sum(nil)
}

// normKey applies CheckKey's normalisation (surrounding whitespace trimmed) to
// a key already held as bytes, so Mint and Verify agree with CheckKey even when
// a caller passes the raw Secret value with a trailing newline.
func normKey(key []byte) []byte { return []byte(strings.TrimSpace(string(key))) }

// CheckKey trims surrounding whitespace and requires MinKeyLen bytes.
func CheckKey(key string) ([]byte, error) {
	k := strings.TrimSpace(key)
	if len(k) < MinKeyLen {
		return nil, ErrKey
	}
	return []byte(k), nil
}

// validate checks the shape of c; it does not check the expiry.
func (c Claims) validate() error {
	if len(c.Hosts) == 0 {
		return errors.New("no destination hosts")
	}
	for _, h := range c.Hosts {
		if _, _, err := splitHostPort(h); err != nil {
			return fmt.Errorf("destination %q: %w", h, err)
		}
	}
	for _, p := range c.PrivateCIDRs {
		if _, err := netip.ParsePrefix(p); err != nil {
			return fmt.Errorf("private CIDR %q: %w", p, err)
		}
	}
	return nil
}

// Mint signs claims with key and returns the token, valid for ttl from now.
// Expires in c is ignored.
func Mint(key []byte, c Claims, ttl time.Duration, now time.Time) (string, error) {
	key = normKey(key)
	if len(key) < MinKeyLen {
		return "", ErrKey
	}
	if ttl <= 0 {
		return "", errors.New("ttl must be positive")
	}
	c.Expires = now.Add(ttl).Unix()
	if err := c.validate(); err != nil {
		return "", err
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(raw)
	return payload + "." + base64.RawURLEncoding.EncodeToString(sign(key, payload)), nil
}

// Verify checks the signature, then the expiry, then the claims' shape.
func Verify(key []byte, token string, now time.Time) (Claims, error) {
	var c Claims
	key = normKey(key)
	if len(key) < MinKeyLen {
		return c, ErrKey
	}
	if len(token) > MaxTokenLen {
		return c, ErrToken
	}
	payload, mac, ok := strings.Cut(token, ".")
	if !ok || strings.Contains(mac, ".") {
		return c, ErrToken
	}
	got, err := base64.RawURLEncoding.DecodeString(mac)
	if err != nil || !hmac.Equal(got, sign(key, payload)) {
		return c, ErrToken
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return c, ErrToken
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		return Claims{}, ErrToken
	}
	if now.Unix() >= c.Expires {
		return Claims{}, ErrExpired
	}
	if err := c.validate(); err != nil {
		return Claims{}, fmt.Errorf("%w: %v", ErrToken, err)
	}
	return c, nil
}
