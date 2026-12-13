package egressproxy

import (
	"errors"
	"strings"
	"testing"
	"time"
)

var (
	testKey = []byte(strings.Repeat("k", 32))
	t0      = time.Unix(1_800_000_000, 0)
)

func TestTokenRoundTrip(t *testing.T) {
	in := Claims{Hosts: []string{"api.example.com:443", "10.1.2.3:9100"}, PrivateCIDRs: []string{"10.1.2.0/24"}}
	tok, err := Mint(testKey, in, time.Minute, t0)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Verify(testKey, tok, t0.Add(30*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Hosts) != 2 || got.PrivateCIDRs[0] != "10.1.2.0/24" || got.Expires != t0.Add(time.Minute).Unix() {
		t.Fatalf("%+v", got)
	}
}

func TestTokenExpiry(t *testing.T) {
	tok, _ := Mint(testKey, Claims{Hosts: []string{"a.example:443"}}, time.Minute, t0)
	if _, err := Verify(testKey, tok, t0.Add(time.Minute-time.Second)); err != nil {
		t.Fatal(err)
	}
	for _, at := range []time.Duration{time.Minute, time.Hour} {
		if _, err := Verify(testKey, tok, t0.Add(at)); !errors.Is(err, ErrExpired) {
			t.Fatalf("at %v: %v", at, err)
		}
	}
}

func TestTokenTamperAndWrongKey(t *testing.T) {
	tok, _ := Mint(testKey, Claims{Hosts: []string{"a.example:443"}}, time.Minute, t0)
	payload, mac, _ := strings.Cut(tok, ".")
	forged, _ := Mint(testKey, Claims{Hosts: []string{"evil.example:443"}}, time.Minute, t0)
	forgedPayload, _, _ := strings.Cut(forged, ".")
	flip := func(s string) string {
		b := []byte(s)
		if b[0] == 'A' {
			b[0] = 'B'
		} else {
			b[0] = 'A'
		}
		return string(b)
	}
	cases := map[string]string{
		"payload swapped": forgedPayload + "." + mac,
		"payload flipped": flip(payload) + "." + mac,
		"mac flipped":     payload + "." + flip(mac),
		"no mac":          payload,
		"empty mac":       payload + ".",
		"extra part":      tok + ".x",
		"empty":           "",
		"huge":            strings.Repeat("a", MaxTokenLen+1),
	}
	for name, c := range cases {
		if _, err := Verify(testKey, c, t0); !errors.Is(err, ErrToken) {
			t.Errorf("%s: got %v, want ErrToken", name, err)
		}
	}
	other := []byte(strings.Repeat("z", 32))
	if _, err := Verify(other, tok, t0); !errors.Is(err, ErrToken) {
		t.Errorf("wrong key: %v", err)
	}
	if _, err := Verify([]byte("short"), tok, t0); !errors.Is(err, ErrKey) {
		t.Errorf("short key: %v", err)
	}
}

func TestMintRefusesBadInput(t *testing.T) {
	for name, c := range map[string]Claims{
		"no hosts":      {},
		"no port":       {Hosts: []string{"a.example"}},
		"decimal ip":    {Hosts: []string{"2130706433:80"}},
		"octal ip":      {Hosts: []string{"0177.0.0.1:80"}},
		"mapped v6":     {Hosts: []string{"[::ffff:127.0.0.1]:80"}},
		"bad cidr":      {Hosts: []string{"a.example:80"}, PrivateCIDRs: []string{"10.0.0.0/33"}},
		"port zero":     {Hosts: []string{"a.example:0"}},
		"port too high": {Hosts: []string{"a.example:65536"}},
	} {
		if _, err := Mint(testKey, c, time.Minute, t0); err == nil {
			t.Errorf("%s: minted", name)
		}
	}
	if _, err := Mint([]byte("short"), Claims{Hosts: []string{"a.example:80"}}, time.Minute, t0); err == nil {
		t.Error("short key minted")
	}
	if _, err := Mint(testKey, Claims{Hosts: []string{"a.example:80"}}, 0, t0); err == nil {
		t.Error("zero ttl minted")
	}
}

// The Secret value usually ends in a newline. CheckKey trims it, and Mint and
// Verify must agree with that however the key reaches them.
func TestKeyWhitespaceIsNormalised(t *testing.T) {
	raw := string(testKey) + "\n"
	trimmed, err := CheckKey(raw)
	if err != nil {
		t.Fatal(err)
	}
	c := Claims{Hosts: []string{"provider.example:443"}}
	tok, err := Mint([]byte(raw), c, time.Hour, t0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(trimmed, tok, t0); err != nil {
		t.Fatalf("token minted with a newline-terminated key does not verify with the trimmed key: %v", err)
	}
	if _, err := Verify([]byte(" "+raw), tok, t0); err != nil {
		t.Fatalf("verify with a padded key: %v", err)
	}
	short := strings.Repeat("k", MinKeyLen-1) + "\n"
	if _, err := Mint([]byte(short), c, time.Hour, t0); err == nil {
		t.Fatal("a key short once trimmed was accepted")
	}
}
