package server

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FlogFr/bosun/internal/config"
	"github.com/FlogFr/bosun/internal/oidctest"
	"github.com/FlogFr/bosun/internal/testpki"
)

// recordingAfter records the delays background loops ask for; its timers
// never fire, so each loop runs exactly once.
type recordingAfter struct{ calls chan time.Duration }

func (r *recordingAfter) After(d time.Duration) <-chan time.Time {
	r.calls <- d
	return make(chan time.Time)
}

// waitFor returns once some loop asked for delay d.
func (r *recordingAfter) waitFor(d time.Duration) {
	for got := range r.calls {
		if got == d {
			return
		}
	}
}

// logSink keeps log lines and signals when a given message is logged.
type logSink struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	seen  map[string]chan struct{}
	inner slog.Handler
}

func newLogSink() *logSink {
	s := &logSink{seen: map[string]chan struct{}{}}
	s.inner = slog.NewJSONHandler(writerFunc(func(p []byte) (int, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.buf.Write(p)
	}), nil)
	return s
}

func (s *logSink) logger() *slog.Logger { return slog.New(s) }

// wait returns a channel closed once msg has been logged.
func (s *logSink) wait(msg string) <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.channelLocked(msg)
}

func (s *logSink) channelLocked(msg string) chan struct{} {
	if s.seen[msg] == nil {
		s.seen[msg] = make(chan struct{})
	}
	return s.seen[msg]
}

func (s *logSink) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.buf.String() }

func (s *logSink) Enabled(ctx context.Context, l slog.Level) bool { return s.inner.Enabled(ctx, l) }
func (s *logSink) WithAttrs(a []slog.Attr) slog.Handler {
	return &logSinkChild{sink: s, inner: s.inner.WithAttrs(a)}
}
func (s *logSink) WithGroup(n string) slog.Handler {
	return &logSinkChild{sink: s, inner: s.inner.WithGroup(n)}
}
func (s *logSink) Handle(ctx context.Context, r slog.Record) error {
	return s.handle(ctx, s.inner, r)
}

func (s *logSink) handle(ctx context.Context, h slog.Handler, r slog.Record) error {
	err := h.Handle(ctx, r)
	s.mu.Lock()
	ch := s.channelLocked(r.Message)
	select {
	case <-ch:
	default:
		close(ch)
	}
	s.mu.Unlock()
	return err
}

type logSinkChild struct {
	sink  *logSink
	inner slog.Handler
}

func (c *logSinkChild) Enabled(ctx context.Context, l slog.Level) bool {
	return c.inner.Enabled(ctx, l)
}
func (c *logSinkChild) WithAttrs(a []slog.Attr) slog.Handler {
	return &logSinkChild{sink: c.sink, inner: c.inner.WithAttrs(a)}
}
func (c *logSinkChild) WithGroup(n string) slog.Handler {
	return &logSinkChild{sink: c.sink, inner: c.inner.WithGroup(n)}
}
func (c *logSinkChild) Handle(ctx context.Context, r slog.Record) error {
	return c.sink.handle(ctx, c.inner, r)
}

// bosun is a running Bosun with a fake IdP and a fake API server.
type bosun struct {
	idp      *oidctest.IdP
	client   *http.Client
	gateway  string
	health   string
	logs     *logSink
	done     chan error
	cancel   context.CancelFunc
	release  chan struct{}
	entered  chan struct{}
	upstream *httptest.Server
}

func startBosun(t *testing.T, shutdownTimeout time.Duration) *bosun {
	t.Helper()
	dir := t.TempDir()
	b := &bosun{idp: oidctest.New(t), logs: newLogSink(), done: make(chan error, 1),
		release: make(chan struct{}), entered: make(chan struct{}, 1)}

	apiCA := testpki.NewCA(t, "api-ca")
	b.upstream = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			b.entered <- struct{}{}
			select {
			case <-b.release:
			case <-r.Context().Done():
			}
		}
		_, _ = fmt.Fprintf(w, "user=%s", r.Header.Get("Impersonate-User")) // #nosec G705 -- test server, plain text.
	}))
	b.upstream.Config.ErrorLog = log.New(io.Discard, "", 0)
	apiCert, apiKey := apiCA.IssueServer(t, "127.0.0.1")
	pair, err := tls.X509KeyPair(apiCert, apiKey)
	if err != nil {
		t.Fatal(err)
	}
	b.upstream.TLS = &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12}
	b.upstream.StartTLS()
	t.Cleanup(b.upstream.Close)

	gwCA := testpki.NewCA(t, "gateway-ca")
	gwCert, gwKey := gwCA.IssueServer(t, "127.0.0.1")
	cfg, err := config.Parse(fmt.Appendf(nil, `
listen: {address: "127.0.0.1:0", tlsCertFile: %s, tlsKeyFile: %s}
health: {address: "127.0.0.1:0"}
identityProviders:
  - {name: keycloak, issuerURL: %s, clientID: kubernetes, caFile: %s}
upstream: {server: %s, caFile: %s, tokenFile: %s}
`, testpki.WriteFile(t, dir, "tls.crt", gwCert), testpki.WriteFile(t, dir, "tls.key", gwKey),
		b.idp.Issuer, b.idp.CAFile(t), b.upstream.URL, testpki.WriteFile(t, dir, "api-ca.crt", apiCA.PEM),
		testpki.WriteFile(t, dir, "token", []byte("bosun-sa-token"))))
	if err != nil {
		t.Fatal(err)
	}

	pool := x509.NewCertPool()
	pool.AddCert(gwCA.Cert)
	b.client = &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}}
	t.Cleanup(b.client.CloseIdleConnections)

	after := &recordingAfter{calls: make(chan time.Duration, 100)}
	ctx, cancel := context.WithCancel(context.Background())
	b.cancel = cancel
	t.Cleanup(cancel)
	addrs := make(chan [2]net.Addr, 1)
	go func() {
		b.done <- Run(ctx, cfg, Options{
			Version: "v0.0.0-test", Logger: b.logs.logger(), After: after.After,
			ShutdownTimeout: shutdownTimeout,
			Listening:       func(g, h net.Addr) { addrs <- [2]net.Addr{g, h} },
		})
	}()
	a := <-addrs
	b.gateway, b.health = "https://"+a[0].String(), "http://"+a[1].String()
	after.waitFor(time.Hour) // the IdP's keys are loaded: next refresh in 1 h
	return b
}

// result is a response read in full.
type result struct {
	StatusCode int
	TLS        bool
}

func (b *bosun) get(t *testing.T, url, token string) (result, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	client := b.client
	if strings.HasPrefix(url, "http://") {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	return result{StatusCode: resp.StatusCode, TLS: resp.TLS != nil}, string(body)
}

func (b *bosun) token(t *testing.T) string {
	return b.idp.Sign(t, b.idp.Claims(time.Now()))
}

// Verifies: PROXY-001, PROXY-018, PROXY-019, LOG-007
func TestRun_ServesAuthenticatedRequests(t *testing.T) {
	b := startBosun(t, time.Second)

	resp, body := b.get(t, b.gateway+"/api", b.token(t))
	if resp.StatusCode != http.StatusOK || body != "user=keycloak:alice@example.com" {
		t.Fatalf("GET /api = %d %q", resp.StatusCode, body)
	}
	if !resp.TLS {
		t.Error("the gateway answered without TLS")
	}
	// PROXY-001: plain HTTP is refused on the gateway listener.
	resp, _ = b.get(t, strings.Replace(b.gateway, "https://", "http://", 1)+"/api", b.token(t))
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("plain HTTP = %d, want 400", resp.StatusCode)
	}
	// PROXY-018, PROXY-019
	if resp, _ := b.get(t, b.health+"/healthz", ""); resp.StatusCode != http.StatusOK {
		t.Errorf("healthz = %d", resp.StatusCode)
	}
	if resp, body := b.get(t, b.health+"/readyz", ""); resp.StatusCode != http.StatusOK {
		t.Errorf("readyz = %d %q", resp.StatusCode, body)
	}

	// LOG-007
	var started map[string]any
	for _, line := range strings.Split(b.logs.String(), "\n") {
		if strings.Contains(line, `"msg":"Bosun started"`) {
			if err := json.Unmarshal([]byte(line), &started); err != nil {
				t.Fatal(err)
			}
		}
	}
	if started == nil {
		t.Fatalf("no start-up line in %s", b.logs)
	}
	if started["version"] != "v0.0.0-test" || started["upstream"] != b.upstream.URL ||
		started["gateway_address"] != strings.TrimPrefix(b.gateway, "https://") ||
		started["health_address"] != strings.TrimPrefix(b.health, "http://") {
		t.Errorf("start-up line = %v", started)
	}
	if iss, _ := json.Marshal(started["issuers"]); string(iss) != fmt.Sprintf("[%q]", b.idp.Issuer) {
		t.Errorf("issuers = %s", iss)
	}
}

// Verifies: PROXY-019
func TestHealthHandler_Readiness(t *testing.T) {
	tests := []struct {
		name           string
		draining       bool
		authn, up      bool
		want           int
		wantReasonPart string
	}{
		{"ready", false, true, true, 200, ""},
		{"idp keys missing", false, false, true, 503, "signing keys"},
		{"no upstream credential", false, true, false, 503, "no upstream credential"},
		{"shutting down", true, true, true, 503, "shutting down"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var draining atomic.Bool
			draining.Store(tt.draining)
			h := healthHandler(&draining, ready(tt.authn), ready(tt.up))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/readyz", nil))
			if rec.Code != tt.want || !strings.Contains(rec.Body.String(), tt.wantReasonPart) {
				t.Errorf("readyz = %d %q", rec.Code, rec.Body.String())
			}
			rec = httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/healthz", nil))
			if rec.Code != http.StatusOK {
				t.Errorf("healthz = %d", rec.Code)
			}
		})
	}
}

type ready bool

func (r ready) Ready() bool { return bool(r) }

// startSlow sends a request that the fake API server holds until release
// is closed, and returns its final status code on the channel.
func (b *bosun) startSlow(t *testing.T) <-chan int {
	t.Helper()
	token := b.token(t)
	done := make(chan int, 1)
	go func() {
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, b.gateway+"/slow", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := b.client.Do(req)
		if err != nil {
			done <- 0
			return
		}
		_, _ = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		done <- resp.StatusCode
	}()
	<-b.entered
	return done
}

// Verifies: PROXY-020
func TestRun_GracefulShutdown(t *testing.T) {
	b := startBosun(t, 10*time.Second)
	slow := b.startSlow(t)

	b.cancel() // SIGTERM
	<-b.logs.wait("Bosun is shutting down")
	if resp, body := b.get(t, b.health+"/readyz", ""); resp.StatusCode != http.StatusServiceUnavailable ||
		!strings.Contains(body, "shutting down") {
		t.Errorf("readyz while draining = %d %q, want 503", resp.StatusCode, body)
	}
	select {
	case err := <-b.done:
		t.Fatalf("Run returned with a request in flight: %v", err)
	default:
	}

	close(b.release)
	if code := <-slow; code != http.StatusOK {
		t.Errorf("in-flight request = %d, want 200", code)
	}
	if err := <-b.done; err != nil {
		t.Fatalf("Run = %v", err)
	}
}

// Verifies: PROXY-020
func TestRun_ShutdownTimeout(t *testing.T) {
	b := startBosun(t, 100*time.Millisecond)
	_ = b.startSlow(t)
	defer close(b.release)

	b.cancel()
	if err := <-b.done; err != nil {
		t.Fatalf("Run = %v", err)
	}
	if !strings.Contains(b.logs.String(), "closing requests still in progress") {
		t.Errorf("no warning about the requests cut at the timeout: %s", b.logs)
	}
}

// gatewayFor starts newGatewayServer with handler and returns its address and
// a client pool that trusts it.
func gatewayFor(t *testing.T, handler http.Handler, tweak func(*http.Server)) (string, *x509.CertPool, *certSource) {
	t.Helper()
	dir := t.TempDir()
	ca := testpki.NewCA(t, "gateway-ca")
	certPEM, keyPEM := ca.IssueServer(t, "127.0.0.1")
	certs, err := newCertSource(testpki.WriteFile(t, dir, "tls.crt", certPEM), testpki.WriteFile(t, dir, "tls.key", keyPEM))
	if err != nil {
		t.Fatal(err)
	}
	srv := newGatewayServer(handler, certs, slog.New(slog.DiscardHandler))
	if tweak != nil {
		tweak(srv)
	}
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.ServeTLS(ln, "", "") }()
	t.Cleanup(func() { _ = srv.Close() })
	pool := x509.NewCertPool()
	pool.AddCert(ca.Cert)
	return ln.Addr().String(), pool, certs
}

var okHandler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") })

// Verifies: PROXY-002
func TestGateway_RefusesOldTLS(t *testing.T) {
	addr, pool, _ := gatewayFor(t, okHandler, nil)
	for _, v := range []uint16{tls.VersionTLS10, tls.VersionTLS11} {
		conn, err := dialTLS(addr, &tls.Config{RootCAs: pool, MinVersion: v, MaxVersion: v}) // #nosec G402 -- old TLS versions must be refused.
		if err == nil {
			_ = conn.Close()
			t.Errorf("TLS version %x was accepted", v)
		}
	}
	conn, err := dialTLS(addr, &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12, MaxVersion: tls.VersionTLS12}) // #nosec G402 -- TLS 1.2 exactly.
	if err != nil {
		t.Fatalf("TLS 1.2 refused: %v", err)
	}
	_ = conn.Close()
}

// Verifies: PROXY-003
func TestCertSource_Reloads(t *testing.T) {
	dir := t.TempDir()
	ca := testpki.NewCA(t, "gateway-ca")
	c1, k1 := ca.IssueServer(t, "old.example.com")
	certFile, keyFile := testpki.WriteFile(t, dir, "tls.crt", c1), testpki.WriteFile(t, dir, "tls.key", k1)
	certs, err := newCertSource(certFile, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	calls, fire := make(chan time.Duration), make(chan time.Time)
	after := func(d time.Duration) <-chan time.Time { calls <- d; return fire }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go certs.run(ctx, after, slog.New(slog.DiscardHandler))

	if d := <-calls; d > 60*time.Second {
		t.Fatalf("reload interval = %v, want at most 60s", d)
	}
	c2, k2 := ca.IssueServer(t, "new.example.com")
	testpki.WriteFile(t, dir, "tls.crt", c2)
	testpki.WriteFile(t, dir, "tls.key", k2)
	fire <- time.Now()
	<-calls // reloaded

	got, _ := certs.get(nil)
	leaf, err := x509.ParseCertificate(got.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != "new.example.com" {
		t.Errorf("served certificate is for %v, want new.example.com", leaf.DNSNames)
	}

	// A certificate without its matching key keeps the previous one.
	c3, _ := ca.IssueServer(t, "third.example.com")
	testpki.WriteFile(t, dir, "tls.crt", c3)
	fire <- time.Now()
	<-calls
	got, _ = certs.get(nil)
	leaf, _ = x509.ParseCertificate(got.Certificate[0])
	if leaf.DNSNames[0] != "new.example.com" {
		t.Errorf("served certificate is for %v after a bad pair, want new.example.com", leaf.DNSNames)
	}
}

// Verifies: PROXY-015
func TestGateway_ReadHeaderTimeout(t *testing.T) {
	srv := newGatewayServer(okHandler, &certSource{}, slog.New(slog.DiscardHandler))
	if srv.ReadHeaderTimeout != 10*time.Second {
		t.Errorf("ReadHeaderTimeout = %v, want 10s", srv.ReadHeaderTimeout)
	}
	// The same server, with a shorter timeout, closes a slow client.
	addr, pool, _ := gatewayFor(t, okHandler, func(s *http.Server) { s.ReadHeaderTimeout = 50 * time.Millisecond })
	conn, err := dialTLS(addr, &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12, NextProtos: []string{"http/1.1"}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_, _ = io.WriteString(conn, "GET /api HTTP/1.1\r\nHost: bosun\r\n") // headers never end
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	_, err = conn.Read(make([]byte, 1))
	var netErr net.Error
	if err == nil || (errors.As(err, &netErr) && netErr.Timeout()) {
		t.Fatalf("read = %v, want the server to close the connection", err)
	}
}

// Verifies: PROXY-016
func TestGateway_HeaderSizeLimit(t *testing.T) {
	addr, pool, _ := gatewayFor(t, okHandler, nil)
	conn, err := dialTLS(addr, &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12, NextProtos: []string{"http/1.1"}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	big := strings.Repeat("a", 1<<20+8192)
	_, _ = fmt.Fprintf(conn, "GET /api HTTP/1.1\r\nHost: bosun\r\nX-Big: %s\r\n\r\n", big)
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusRequestHeaderFieldsTooLarge {
		t.Errorf("status = %d, want 431", resp.StatusCode)
	}
}

func dialTLS(addr string, cfg *tls.Config) (net.Conn, error) {
	return (&tls.Dialer{Config: cfg}).DialContext(context.Background(), "tcp", addr)
}
