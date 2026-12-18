package proxy

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/FlogFr/bosun/internal/authn"
	"github.com/FlogFr/bosun/internal/upstream"
)

// Fake credentials, searched for in the logs by TestProxy_NeverLogsCredentials.
const (
	userToken     = "user-token-secret"     // #nosec G101 -- test value.
	upstreamToken = "upstream-token-secret" // #nosec G101 -- test value.
)

// fakeAuthn accepts userToken as alice, in admins and dev.
type fakeAuthn struct{ err error }

func (f fakeAuthn) Authenticate(_ context.Context, h string) (*authn.Identity, error) {
	if f.err != nil {
		return nil, f.err
	}
	if h != "Bearer "+userToken {
		return nil, &authn.Error{Code: http.StatusUnauthorized, Reason: "missing bearer token"}
	}
	return &authn.Identity{IdP: "keycloak", Username: "keycloak:alice@example.com",
		Groups: []string{"keycloak:admins", "keycloak:dev"}}, nil
}

// fakeUpstream forwards to a test server with a fixed credential.
type fakeUpstream struct {
	http.RoundTripper
	token string
	err   error
}

func (f fakeUpstream) Credential() (string, error) { return f.token, f.err }

type env struct {
	gateway *httptest.Server
	handler *Handler
	logs    *syncBuffer
}

// syncBuffer is a bytes.Buffer safe for concurrent use.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// lines decodes the JSON log lines.
func (s *syncBuffer) lines(t *testing.T) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(s.String()), "\n") {
		if l == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("log line %q is not JSON: %v", l, err)
		}
		out = append(out, m)
	}
	return out
}

type setup struct {
	authn       Authenticator
	up          *fakeUpstream
	maxInFlight int
}

// newEnv starts an upstream with handler h and a gateway in front of it.
func newEnv(t *testing.T, h http.Handler, s setup) *env {
	t.Helper()
	up := httptest.NewServer(h)
	t.Cleanup(up.Close)
	target, _ := url.Parse(up.URL)
	if s.authn == nil {
		s.authn = fakeAuthn{}
	}
	if s.up == nil {
		s.up = &fakeUpstream{token: upstreamToken}
	}
	if s.up.RoundTripper == nil {
		s.up.RoundTripper = up.Client().Transport
	}
	if s.maxInFlight == 0 {
		s.maxInFlight = 100
	}
	logs := &syncBuffer{}
	handler := New(s.authn, s.up, target, Options{
		MaxInFlight: s.maxInFlight,
		Logger:      slog.New(slog.NewJSONHandler(logs, nil)),
	})
	gw := httptest.NewServer(handler)
	t.Cleanup(gw.Close)
	return &env{gateway: gw, handler: handler, logs: logs}
}

// response is a response read in full, so that no test leaks a body.
type response struct {
	StatusCode int
	Header     http.Header
	Body       []byte
}

// request sends a request as alice; headers with an empty value are removed.
func (e *env) request(t *testing.T, method, path string, body io.Reader, headers map[string]string) *response {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), method, e.gateway.URL+path, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+userToken)
	for k, v := range headers {
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	resp, err := e.gateway.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return &response{StatusCode: resp.StatusCode, Header: resp.Header, Body: b}
}

// recordHeaders is an upstream that records the last request it got.
type recordHeaders struct {
	mu     sync.Mutex
	header http.Header
	method string
	uri    string
	body   string
	calls  int
}

func (rh *recordHeaders) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	rh.mu.Lock()
	rh.header, rh.method, rh.uri, rh.body = r.Header.Clone(), r.Method, r.RequestURI, string(b)
	rh.calls++
	rh.mu.Unlock()
	w.Header().Set("X-Upstream", "yes")
	w.WriteHeader(http.StatusCreated)
	_, _ = io.WriteString(w, `{"kind":"ConfigMap"}`)
}

func (rh *recordHeaders) got() (http.Header, int) {
	rh.mu.Lock()
	defer rh.mu.Unlock()
	return rh.header, rh.calls
}

// decodeStatus reads a Kubernetes Status answer.
func decodeStatus(t *testing.T, resp *response) status {
	t.Helper()
	if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	var s status
	if err := json.Unmarshal(resp.Body, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

// Verifies: PROXY-004
func TestProxy_ForwardsRequestAndResponse(t *testing.T) {
	rh := &recordHeaders{}
	e := newEnv(t, rh, setup{})
	resp := e.request(t, http.MethodPost, "/api/v1/namespaces/dev/configmaps?fieldManager=kubectl&dryRun=All",
		strings.NewReader(`{"data":{}}`), map[string]string{"Content-Type": "application/json", "X-Custom": "kept"})

	if resp.StatusCode != http.StatusCreated || string(resp.Body) != `{"kind":"ConfigMap"}` || resp.Header.Get("X-Upstream") != "yes" {
		t.Fatalf("response = %d %q %v", resp.StatusCode, resp.Body, resp.Header)
	}
	h, _ := rh.got()
	if rh.method != http.MethodPost || rh.uri != "/api/v1/namespaces/dev/configmaps?fieldManager=kubectl&dryRun=All" || rh.body != `{"data":{}}` {
		t.Errorf("upstream got %s %s %q", rh.method, rh.uri, rh.body)
	}
	if h.Get("Content-Type") != "application/json" || h.Get("X-Custom") != "kept" {
		t.Errorf("upstream headers = %v", h)
	}
}

// Verifies: PROXY-005, PROXY-006, PROXY-008, PROXY-009
func TestProxy_IdentityAndCredentialHeaders(t *testing.T) {
	rh := &recordHeaders{}
	e := newEnv(t, rh, setup{})
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, e.gateway.URL+"/api", nil)
	req.Header.Set("Authorization", "Bearer "+userToken)
	req.Header.Set("Proxy-Authorization", "Basic c2VjcmV0")
	req.Header.Set("Cookie", "session=secret")
	req.Header.Add("Sec-WebSocket-Protocol", "base64url.bearer.authorization.k8s.io.c2VjcmV0, v5.channel.k8s.io")
	req.Header.Add("Sec-WebSocket-Protocol", "v4.channel.k8s.io")
	req.Header.Set("X-Remote-User", "admin")
	req.Header.Set("X-Remote-Group", "system:masters")
	req.Header.Set("X-Remote-Extra-Scopes", "all")
	req.Header.Set("X-Remote-Other", "kept")
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	resp, err := e.gateway.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	h, _ := rh.got()
	// PROXY-005
	if got := h.Values("Impersonate-User"); len(got) != 1 || got[0] != "keycloak:alice@example.com" {
		t.Errorf("Impersonate-User = %q", got)
	}
	if got := h.Values("Impersonate-Group"); strings.Join(got, ",") != "keycloak:admins,keycloak:dev" {
		t.Errorf("Impersonate-Group = %q", got)
	}
	// PROXY-006
	if got := h.Values("Authorization"); len(got) != 1 || got[0] != "Bearer "+upstreamToken {
		t.Errorf("Authorization = %q, want the upstream credential only", got)
	}
	for _, k := range []string{"Proxy-Authorization", "Cookie"} {
		if h.Get(k) != "" {
			t.Errorf("%s was forwarded", k)
		}
	}
	if got := h.Values("Sec-WebSocket-Protocol"); strings.Join(got, "|") != "v5.channel.k8s.io, v4.channel.k8s.io" {
		t.Errorf("Sec-WebSocket-Protocol = %q", got)
	}
	// PROXY-008
	for _, k := range []string{"X-Remote-User", "X-Remote-Group", "X-Remote-Extra-Scopes"} {
		if h.Get(k) != "" {
			t.Errorf("%s was forwarded", k)
		}
	}
	if h.Get("X-Remote-Other") != "kept" {
		t.Error("X-Remote-Other was removed")
	}
	// PROXY-009
	if got := h.Get("X-Forwarded-For"); got != "127.0.0.1" {
		t.Errorf("X-Forwarded-For = %q, want 127.0.0.1", got)
	}
}

// Verifies: PROXY-005, PROXY-006
func TestProxy_NoGroupsAndClientCertificate(t *testing.T) {
	rh := &recordHeaders{}
	a := authFunc(func(string) (*authn.Identity, error) {
		return &authn.Identity{IdP: "google", Username: "google:bob@example.com"}, nil
	})
	// A client certificate upstream: no bearer token to send.
	e := newEnv(t, rh, setup{authn: a, up: &fakeUpstream{token: ""}})
	_ = e.request(t, http.MethodGet, "/api", nil, nil)
	h, _ := rh.got()
	if _, ok := h["Impersonate-Group"]; ok {
		t.Errorf("Impersonate-Group = %q, want none", h.Values("Impersonate-Group"))
	}
	if h.Get("Impersonate-User") != "google:bob@example.com" {
		t.Errorf("Impersonate-User = %q", h.Get("Impersonate-User"))
	}
	if h.Get("Authorization") != "" {
		t.Errorf("Authorization = %q, want none", h.Get("Authorization"))
	}
}

type authFunc func(string) (*authn.Identity, error)

func (f authFunc) Authenticate(_ context.Context, h string) (*authn.Identity, error) { return f(h) }

// Verifies: PROXY-007
func TestProxy_RejectsClientImpersonation(t *testing.T) {
	for _, header := range []string{"Impersonate-User", "impersonate-group", "Impersonate-Uid", "Impersonate-Extra-Scopes"} {
		t.Run(header, func(t *testing.T) {
			rh := &recordHeaders{}
			e := newEnv(t, rh, setup{})
			resp := e.request(t, http.MethodGet, "/api/v1/secrets", nil, map[string]string{header: "system:admin"})
			if resp.StatusCode != http.StatusForbidden {
				t.Fatalf("status = %d, want 403", resp.StatusCode)
			}
			s := decodeStatus(t, resp)
			if s.Reason != "Forbidden" || !strings.Contains(s.Message, "impersonation") {
				t.Errorf("status = %+v", s)
			}
			if _, calls := rh.got(); calls != 0 {
				t.Error("the request reached the upstream")
			}
		})
	}
}

// Verifies: PROXY-013, AUTHN-001
func TestProxy_ErrorsAreKubernetesStatus(t *testing.T) {
	rh := &recordHeaders{}
	e := newEnv(t, rh, setup{})
	resp := e.request(t, http.MethodGet, "/api", nil, map[string]string{"Authorization": ""})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	s := decodeStatus(t, resp)
	want := status{Kind: "Status", APIVersion: "v1", Status: "Failure", Message: "Bosun: missing bearer token",
		Reason: "Unauthorized", Code: 401}
	if s != want {
		t.Errorf("status = %+v\nwant %+v", s, want)
	}
	if _, calls := rh.got(); calls != 0 {
		t.Error("an unauthenticated request reached the upstream")
	}
}

// Verifies: AUTHN-020
func TestProxy_AuthenticationUnavailable(t *testing.T) {
	e := newEnv(t, &recordHeaders{}, setup{authn: fakeAuthn{err: &authn.Error{Code: 503, Reason: "keys not available"}}})
	resp := e.request(t, http.MethodGet, "/api", nil, nil)
	if resp.StatusCode != http.StatusServiceUnavailable || decodeStatus(t, resp).Reason != "ServiceUnavailable" {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}

// Verifies: UPSTR-013
func TestProxy_NoUpstreamCredential(t *testing.T) {
	rh := &recordHeaders{}
	e := newEnv(t, rh, setup{up: &fakeUpstream{err: upstream.ErrNoCredential}})
	resp := e.request(t, http.MethodGet, "/api", nil, nil)
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", resp.StatusCode)
	}
	if s := decodeStatus(t, resp); !strings.Contains(s.Message, "no credential for the Kubernetes API server") {
		t.Errorf("message = %q", s.Message)
	}
	if _, calls := rh.got(); calls != 0 {
		t.Error("the request reached the upstream")
	}
}

// Verifies: PROXY-014
func TestProxy_UpstreamUnreachable(t *testing.T) {
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close() // nothing listens there any more

	e := newEnv(t, &recordHeaders{}, setup{})
	target, _ := url.Parse("http://" + addr)
	e.handler = New(fakeAuthn{}, &fakeUpstream{RoundTripper: http.DefaultTransport, token: upstreamToken}, target,
		Options{MaxInFlight: 10, Logger: slog.New(slog.NewJSONHandler(e.logs, nil))})
	gw := httptest.NewServer(e.handler)
	defer gw.Close()
	e.gateway = gw

	resp := e.request(t, http.MethodGet, "/api", nil, nil)
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", resp.StatusCode)
	}
	if s := decodeStatus(t, resp); s.Message != "Bosun: cannot reach the Kubernetes API server" {
		t.Errorf("message = %q", s.Message)
	}
	if !strings.Contains(e.logs.String(), "connection refused") {
		t.Errorf("the log does not give the cause: %s", e.logs)
	}

	// No transport yet (CA file not loaded): 503.
	e.handler.proxy.Transport = fakeUpstream{RoundTripper: errTransport{upstream.ErrNoCredential}}
	resp = e.request(t, http.MethodGet, "/api", nil, nil)
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", resp.StatusCode)
	}
}

type errTransport struct{ err error }

func (e errTransport) RoundTrip(*http.Request) (*http.Response, error) { return nil, e.err }

// Verifies: PROXY-010
func TestProxy_StreamsResponseParts(t *testing.T) {
	release := make(chan struct{})
	e := newEnv(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"type":"ADDED"}`+"\n")
		w.(http.Flusher).Flush()
		<-release // the rest of the watch comes later
		_, _ = io.WriteString(w, `{"type":"DELETED"}`+"\n")
	}), setup{})
	defer close(release)

	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, e.gateway.URL+"/api/v1/configmaps?watch=true", nil)
	req.Header.Set("Authorization", "Bearer "+userToken)
	resp, err := e.gateway.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	line, err := bufio.NewReader(resp.Body).ReadString('\n')
	if err != nil || line != `{"type":"ADDED"}`+"\n" {
		t.Fatalf("first event = %q, %v", line, err)
	}
}

// Verifies: PERF-004
func TestProxy_StreamsRequestBody(t *testing.T) {
	firstChunk := make(chan string, 1)
	e := newEnv(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, 5)
		_, _ = io.ReadFull(r.Body, buf)
		firstChunk <- string(buf)
		rest, _ := io.ReadAll(r.Body)
		_, _ = fmt.Fprintf(w, "%s%s", buf, rest)
	}), setup{})

	pr, pw := io.Pipe()
	done := make(chan string, 1)
	go func() {
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodPut, e.gateway.URL+"/api/v1/x", pr)
		req.Header.Set("Authorization", "Bearer "+userToken)
		resp, err := e.gateway.Client().Do(req)
		if err != nil {
			done <- "error: " + err.Error()
			return
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		done <- string(b)
	}()
	// The upstream gets the first chunk while the client is still sending:
	// Bosun does not hold the whole body.
	if _, err := io.WriteString(pw, "chunk"); err != nil {
		t.Fatal(err)
	}
	if got := <-firstChunk; got != "chunk" {
		t.Fatalf("first chunk = %q", got)
	}
	_, _ = io.WriteString(pw, "-end")
	_ = pw.Close()
	if body := <-done; body != "chunk-end" {
		t.Errorf("body = %q", body)
	}
}

// Verifies: PROXY-011
func TestProxy_RelaysProtocolUpgrade(t *testing.T) {
	upstreamHeaders := make(chan http.Header, 1)
	e := newEnv(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHeaders <- r.Header.Clone()
		if r.Header.Get("Upgrade") != "SPDY/3.1" {
			http.Error(w, "upgrade required", http.StatusBadRequest)
			return
		}
		conn, brw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = brw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: SPDY/3.1\r\n\r\n")
		_ = brw.Flush()
		// Echo one line, as a stand-in for an exec stream.
		line, _ := brw.ReadString('\n')
		_, _ = brw.WriteString("echo: " + line)
		_ = brw.Flush()
	}), setup{})

	conn, err := (&net.Dialer{}).DialContext(context.Background(), "tcp", strings.TrimPrefix(e.gateway.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_, _ = fmt.Fprintf(conn, "POST /api/v1/namespaces/dev/pods/web/exec?command=sh HTTP/1.1\r\nHost: bosun\r\n"+
		"Authorization: Bearer %s\r\nConnection: Upgrade\r\nUpgrade: SPDY/3.1\r\nX-Stream-Protocol-Version: v4.channel.k8s.io\r\n\r\n", userToken)
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("status = %d, want 101", resp.StatusCode)
	}
	_, _ = io.WriteString(conn, "ls\n")
	line, err := br.ReadString('\n')
	if err != nil || line != "echo: ls\n" {
		t.Fatalf("relayed = %q, %v", line, err)
	}
	h := <-upstreamHeaders
	if h.Get("Impersonate-User") != "keycloak:alice@example.com" || h.Get("Authorization") != "Bearer "+upstreamToken {
		t.Errorf("upgrade request headers = %v", h)
	}
}

// Verifies: PROXY-012
func TestProxy_ClientDisconnectCancelsUpstream(t *testing.T) {
	started := make(chan struct{})
	canceled := make(chan struct{})
	e := newEnv(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		close(started)
		<-r.Context().Done()
		close(canceled)
	}), setup{})

	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, e.gateway.URL+"/api/v1/pods?watch=true", nil)
	req.Header.Set("Authorization", "Bearer "+userToken)
	resp, err := e.gateway.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	<-started
	cancel()
	_ = resp.Body.Close()
	<-canceled // the upstream request was closed
}

// Verifies: PROXY-017
func TestProxy_InFlightLimit(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	e := newEnv(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			close(entered)
			<-release
		}
	}), setup{maxInFlight: 1})

	first := make(chan int, 1)
	go func() {
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, e.gateway.URL+"/slow", nil)
		req.Header.Set("Authorization", "Bearer "+userToken)
		resp, err := e.gateway.Client().Do(req)
		if err != nil {
			first <- 0
			return
		}
		_ = resp.Body.Close()
		first <- resp.StatusCode
	}()
	<-entered

	resp := e.request(t, http.MethodGet, "/fast", nil, nil)
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") != "1" {
		t.Fatalf("status = %d, Retry-After = %q; want 429, 1", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
	if decodeStatus(t, resp).Reason != "TooManyRequests" {
		t.Error("429 is not a TooManyRequests Status")
	}
	close(release)
	if code := <-first; code != http.StatusOK {
		t.Fatalf("first request = %d", code)
	}
	if resp := e.request(t, http.MethodGet, "/fast", nil, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("after release: status = %d", resp.StatusCode)
	}
	if n := e.handler.InFlight(); n != 0 {
		t.Errorf("in flight = %d after all requests, want 0", n)
	}
}

// Verifies: LOG-002, LOG-003, LOG-004, LOG-005
func TestProxy_RequestLogLines(t *testing.T) {
	e := newEnv(t, &recordHeaders{}, setup{})
	_ = e.request(t, http.MethodPost, "/api/v1/namespaces/dev/pods/web/exec?command=mysql&command=-pS3cret", nil,
		map[string]string{"User-Agent": "kubectl/v1.35.0"})
	_ = e.request(t, http.MethodGet, "/api?x=1", nil, map[string]string{"Authorization": "Bearer wrong"})

	lines := e.logs.lines(t)
	if len(lines) != 2 {
		t.Fatalf("got %d log lines, want 2: %s", len(lines), e.logs)
	}
	ok, rejected := lines[0], lines[1]
	for k, want := range map[string]any{
		"msg": "request", "level": "INFO", "method": "POST", "path": "/api/v1/namespaces/dev/pods/web/exec",
		"status": float64(201), "user_agent": "kubectl/v1.35.0", "idp": "keycloak", "user": "keycloak:alice@example.com",
	} {
		if ok[k] != want {
			t.Errorf("%s = %v, want %v", k, ok[k], want)
		}
	}
	if g, _ := json.Marshal(ok["groups"]); string(g) != `["keycloak:admins","keycloak:dev"]` {
		t.Errorf("groups = %s", g)
	}
	for _, k := range []string{"time", "remote_addr", "duration_ms"} {
		if _, found := ok[k]; !found {
			t.Errorf("field %s missing", k)
		}
	}
	if _, found := ok["error"]; found {
		t.Error("a successful request has an error field")
	}
	// LOG-004
	if rejected["status"] != float64(401) || rejected["error"] != "missing bearer token" {
		t.Errorf("rejected line = %v", rejected)
	}
	if _, found := rejected["user"]; found {
		t.Error("an unauthenticated request has a user")
	}
	// LOG-005
	if strings.Contains(e.logs.String(), "S3cret") || strings.Contains(e.logs.String(), "x=1") {
		t.Errorf("the query string was logged: %s", e.logs)
	}
}

// Verifies: LOG-006
func TestProxy_NeverLogsCredentials(t *testing.T) {
	e := newEnv(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}), setup{})
	headers := map[string]string{"Cookie": "session=cookie-secret", "Proxy-Authorization": "Basic cHJveHktc2VjcmV0"}
	_ = e.request(t, http.MethodGet, "/api", nil, headers)
	headers["Authorization"] = "Bearer forged-token-secret"
	_ = e.request(t, http.MethodGet, "/api", nil, headers)
	headers["Impersonate-User"] = "admin"
	headers["Authorization"] = "Bearer " + userToken
	_ = e.request(t, http.MethodGet, "/api", nil, headers)

	logs := e.logs.String()
	for _, secret := range []string{userToken, upstreamToken, "forged-token-secret", "cookie-secret", "cHJveHktc2VjcmV0"} {
		if strings.Contains(logs, secret) {
			t.Errorf("log contains %q:\n%s", secret, logs)
		}
	}
}

func TestStripBearerSubprotocols(t *testing.T) {
	h := http.Header{}
	h.Set("Sec-WebSocket-Protocol", "base64url.bearer.authorization.k8s.io.dG9rZW4")
	stripBearerSubprotocols(h)
	if _, ok := h["Sec-Websocket-Protocol"]; ok {
		t.Errorf("header kept: %v", h)
	}
}

func TestRecorder_InterimCodes(t *testing.T) {
	rec := &recorder{ResponseWriter: httptest.NewRecorder()}
	rec.WriteHeader(http.StatusEarlyHints)
	rec.WriteHeader(http.StatusAccepted)
	if rec.status != http.StatusAccepted {
		t.Errorf("status = %d, want 202", rec.status)
	}
}

// memTransport answers every request in memory with a small JSON object.
type memTransport struct{}

func (memTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Body != nil {
		_ = r.Body.Close()
	}
	body := `{"kind":"Namespace","apiVersion":"v1","metadata":{"name":"dev"}}`
	return &http.Response{
		StatusCode: http.StatusOK, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header:        http.Header{"Content-Type": {"application/json"}},
		Body:          io.NopCloser(strings.NewReader(body)),
		ContentLength: int64(len(body)), Request: r,
	}, nil
}

// BenchmarkHandler_Get measures what Bosun adds to a GET, authentication
// cache hit excluded: limits, header rewriting, proxying, request log line
// (PERF-001). The upstream answers in memory, so no network time is counted.
func BenchmarkHandler_Get(b *testing.B) {
	target, _ := url.Parse("https://api.example.com:6443")
	h := New(fakeAuthn{}, fakeUpstream{RoundTripper: memTransport{}, token: upstreamToken}, target, Options{
		MaxInFlight: 1000,
		Logger:      slog.New(slog.NewJSONHandler(io.Discard, nil)),
	})
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/v1/namespaces/dev", nil)
	req.Header.Set("Authorization", "Bearer "+userToken)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "kubectl/v1.35.0")
	b.ReportAllocs()
	for b.Loop() {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("status = %d", rec.Code)
		}
	}
}
