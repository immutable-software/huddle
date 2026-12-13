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
	"sync/atomic"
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
	// IdleTunnel closes a CONNECT tunnel after this long without a byte in
	// either direction; zero is five minutes.
	IdleTunnel time.Duration
	// MaxBody caps a plain-HTTP request body in bytes; zero is 32 MiB.
	MaxBody int64
	// RequestTimeout bounds one plain-HTTP exchange end to end; zero is ten
	// minutes.
	RequestTimeout time.Duration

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
	p.log().Info("allowed", "method", "CONNECT", "dest", dest, "ip", up.RemoteAddr().String())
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
	idle := p.IdleTunnel
	if idle <= 0 {
		idle = 5 * time.Minute
	}
	dl := time.Now().Add(max)
	cl.SetDeadline(dl)
	up.SetDeadline(dl)
	io.WriteString(cl, "HTTP/1.1 200 Connection Established\r\n\r\n")
	// Each side's deadline is the earlier of the absolute one and idle after
	// the last byte moved in either direction.
	var last atomic.Int64
	last.Store(time.Now().UnixNano())
	touch := func() {
		now := time.Now()
		last.Store(now.UnixNano())
		d := now.Add(idle)
		if d.After(dl) {
			d = dl
		}
		cl.SetDeadline(d)
		up.SetDeadline(d)
	}
	touch()
	done := make(chan struct{}, 2)
	go func() { io.Copy(&touchWriter{up, touch}, buf); closeWrite(up); done <- struct{}{} }()
	go func() { io.Copy(&touchWriter{cl, touch}, up); closeWrite(cl); done <- struct{}{} }()
	<-done
	<-done
}

// touchWriter calls touch after every write that moved bytes.
type touchWriter struct {
	w     io.Writer
	touch func()
}

func (t *touchWriter) Write(b []byte) (int, error) {
	n, err := t.w.Write(b)
	if n > 0 {
		t.touch()
	}
	return n, err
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
				c, err := p.Dialer.DialChecked(ctx, addr, allow)
				if err == nil {
					p.log().Info("allowed", "method", "HTTP", "dest", addr, "ip", c.RemoteAddr().String())
				}
				return c, err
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
	// The token authorized r.URL.Host, so that is the upstream's Host. Go's
	// server already drops a differing Host header for an absolute-form
	// request; if one is still present it must agree, or the request could
	// reach another virtual host on the allowed address.
	if hh := r.Header.Get("Host"); hh != "" && !sameAuthority(hh, r.URL.Host) {
		http.Error(w, "Host header disagrees with the request URL", http.StatusBadRequest)
		return
	}
	timeout := p.RequestTimeout
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}
	maxBody := p.MaxBody
	if maxBody <= 0 {
		maxBody = 32 << 20
	}
	ctx, cancel := context.WithTimeout(context.WithValue(r.Context(), allowKey{}, allow), timeout)
	defer cancel()
	out := r.Clone(ctx)
	out.RequestURI = ""
	out.URL.Host = host
	out.Host = r.URL.Host
	out.Header.Del("Host")
	if r.Body != nil && r.Body != http.NoBody {
		out.Body = http.MaxBytesReader(w, r.Body, maxBody)
	}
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

// sameAuthority compares two host[:port] strings, case-insensitively and
// treating a missing port as 80 (only http is forwarded).
func sameAuthority(a, b string) bool {
	norm := func(s string) string {
		s = strings.ToLower(s)
		h, port, err := net.SplitHostPort(s)
		if err != nil {
			h, port = strings.Trim(s, "[]"), "80"
		}
		return net.JoinHostPort(strings.TrimSuffix(h, "."), port)
	}
	return norm(a) == norm(b)
}
