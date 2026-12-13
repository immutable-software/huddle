package egressproxy

import (
	"context"
	"encoding/base64"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Proxy is the forward proxy: CONNECT for HTTPS and absolute-URI requests
// for plain HTTP, each only under a valid Proxy-Authorization token and only
// to a destination the token lists. It never follows a redirect (a 3xx goes
// back to the client untouched) and keeps no state.
type Proxy struct {
	Key    []byte
	Dialer *Dialer
	Log    *slog.Logger
	// Now is the clock; nil is time.Now.
	Now func() time.Time
	// MaxTunnel caps one CONNECT tunnel's life; zero is one hour.
	MaxTunnel time.Duration

	once sync.Once
	rt   *http.Transport
}

func (p *Proxy) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

func (p *Proxy) log() *slog.Logger {
	if p.Log != nil {
		return p.Log
	}
	return slog.Default()
}

// tokenFrom reads the token from Proxy-Authorization: either "Bearer <token>"
// or Basic with the token as the password (what an HTTP client sends for a
// proxy URL carrying credentials).
func tokenFrom(h string) (string, bool) {
	scheme, rest, ok := strings.Cut(strings.TrimSpace(h), " ")
	if !ok {
		return "", false
	}
	rest = strings.TrimSpace(rest)
	switch strings.ToLower(scheme) {
	case "bearer":
		return rest, rest != ""
	case "basic":
		raw, err := base64.StdEncoding.DecodeString(rest)
		if err != nil {
			return "", false
		}
		_, pw, ok := strings.Cut(string(raw), ":")
		return pw, ok && pw != ""
	}
	return "", false
}

// authorize verifies the token and that dest (host:port) is listed.
func (p *Proxy) authorize(r *http.Request, dest string) (Claims, []netip.Prefix, int, string) {
	tok, ok := tokenFrom(r.Header.Get("Proxy-Authorization"))
	if !ok {
		return Claims{}, nil, http.StatusProxyAuthRequired, "proxy authorization required"
	}
	c, err := Verify(p.Key, tok, p.now())
	if err != nil {
		return Claims{}, nil, http.StatusProxyAuthRequired, err.Error()
	}
	host, port, err := splitHostPort(dest)
	if err != nil {
		return Claims{}, nil, http.StatusBadRequest, "bad destination"
	}
	want := net.JoinHostPort(host, itoa(port))
	listed := false
	for _, h := range c.Hosts {
		lh, lp, err := splitHostPort(h)
		if err == nil && net.JoinHostPort(lh, itoa(lp)) == want {
			listed = true
			break
		}
	}
	if !listed {
		return Claims{}, nil, http.StatusForbidden, "destination not allowed by the token"
	}
	allow, err := ParseCIDRs(strings.Join(c.PrivateCIDRs, ","))
	if err != nil {
		return Claims{}, nil, http.StatusProxyAuthRequired, ErrToken.Error()
	}
	return c, allow, 0, ""
}

func itoa(n uint16) string { return strconv.Itoa(int(n)) }

func deny(w http.ResponseWriter, status int, msg string) {
	if status == http.StatusProxyAuthRequired {
		w.Header().Set("Proxy-Authenticate", "Bearer")
	}
	http.Error(w, msg, status)
}

// ServeHTTP implements http.Handler.
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodConnect:
		p.connect(w, r)
	case r.URL.IsAbs():
		p.forward(w, r)
	case r.URL.Path == "/healthz":
		io.WriteString(w, "ok\n")
	default:
		http.Error(w, "this is a forward proxy", http.StatusBadRequest)
	}
}

func (p *Proxy) connect(w http.ResponseWriter, r *http.Request) {
	dest := r.Host
	_, allow, status, msg := p.authorize(r, dest)
	if status != 0 {
		p.log().Info("refused", "method", "CONNECT", "dest", dest, "status", status, "reason", msg)
		deny(w, status, msg)
		return
	}
	up, err := p.Dialer.DialChecked(r.Context(), dest, allow)
	if err != nil {
		p.log().Info("refused", "method", "CONNECT", "dest", dest, "reason", err.Error())
		http.Error(w, "destination refused", http.StatusForbidden)
		return
	}
	defer up.Close()
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "cannot hijack", http.StatusInternalServerError)
		return
	}
	cl, buf, err := hj.Hijack()
	if err != nil {
		return
	}
	defer cl.Close()
	max := p.MaxTunnel
	if max <= 0 {
		max = time.Hour
	}
	dl := time.Now().Add(max)
	cl.SetDeadline(dl)
	up.SetDeadline(dl)
	io.WriteString(cl, "HTTP/1.1 200 Connection Established\r\n\r\n")
	done := make(chan struct{}, 2)
	go func() { io.Copy(up, buf); closeWrite(up); done <- struct{}{} }()
	go func() { io.Copy(cl, up); closeWrite(cl); done <- struct{}{} }()
	<-done
	<-done
}

func closeWrite(c net.Conn) {
	if cw, ok := c.(interface{ CloseWrite() error }); ok {
		cw.CloseWrite()
	}
}

var hopHeaders = []string{"Connection", "Proxy-Connection", "Proxy-Authorization", "Proxy-Authenticate", "Keep-Alive", "Te", "Trailer", "Transfer-Encoding", "Upgrade"}

func (p *Proxy) transport() *http.Transport {
	p.once.Do(func() {
		p.rt = &http.Transport{
			// The destination was authorized before this runs; the dial
			// re-checks the resolved address and dials the checked IP.
			DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
				allow, _ := ctx.Value(allowKey{}).([]netip.Prefix)
				return p.Dialer.DialChecked(ctx, addr, allow)
			},
			Proxy:                 nil,
			DisableKeepAlives:     true,
			ResponseHeaderTimeout: 5 * time.Minute,
		}
	})
	return p.rt
}

type allowKey struct{}

func (p *Proxy) forward(w http.ResponseWriter, r *http.Request) {
	if r.URL.Scheme != "http" {
		http.Error(w, "only http URLs are forwarded; use CONNECT for https", http.StatusBadRequest)
		return
	}
	host := r.URL.Host
	if r.URL.Port() == "" {
		host = net.JoinHostPort(strings.Trim(r.URL.Hostname(), "[]"), "80")
	}
	_, allow, status, msg := p.authorize(r, host)
	if status != 0 {
		p.log().Info("refused", "method", r.Method, "dest", host, "status", status, "reason", msg)
		deny(w, status, msg)
		return
	}
	out := r.Clone(context.WithValue(r.Context(), allowKey{}, allow))
	out.RequestURI = ""
	out.URL.Host = host
	out.Host = r.Host
	for _, h := range hopHeaders {
		out.Header.Del(h)
	}
	resp, err := p.transport().RoundTrip(out)
	if err != nil {
		p.log().Info("refused or failed", "method", r.Method, "dest", host, "reason", err.Error())
		http.Error(w, "destination refused or unreachable", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for _, h := range hopHeaders {
		resp.Header.Del(h)
	}
	for k, v := range resp.Header {
		w.Header()[k] = v
	}
	w.WriteHeader(resp.StatusCode)
	io.Copy(w, resp.Body)
}
