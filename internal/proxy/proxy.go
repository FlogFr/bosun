// Package proxy forwards authenticated requests to the Kubernetes API server
// under the user's identity, and writes one request log line per request.
package proxy

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/FlogFr/bosun/internal/authn"
	"github.com/FlogFr/bosun/internal/upstream"
)

// bearerSubprotocolPrefix marks a WebSocket subprotocol that carries a
// bearer token, as the Kubernetes API server accepts from browsers.
const bearerSubprotocolPrefix = "base64url.bearer.authorization.k8s.io." // #nosec G101 -- a protocol name, not a credential.

// Authenticator validates the Authorization header of a request.
type Authenticator interface {
	Authenticate(ctx context.Context, authorization string) (*authn.Identity, error)
}

// Upstream is the connection to the Kubernetes API server.
type Upstream interface {
	http.RoundTripper
	// Credential returns the bearer token to send upstream, "" for none.
	Credential() (string, error)
}

// Options tunes a Handler.
type Options struct {
	// MaxInFlight bounds the requests in progress (limits.maxInFlightRequests).
	MaxInFlight int
	Logger      *slog.Logger
	// Now returns the current time. Default: time.Now.
	Now func() time.Time
}

// Handler is the gateway's HTTP handler.
type Handler struct {
	authn    Authenticator
	upstream Upstream
	proxy    *httputil.ReverseProxy
	log      *slog.Logger
	now      func() time.Time
	max      int64
	inFlight atomic.Int64
}

type forwardKey struct{}

// forward is what the rewrite step needs to know about an authenticated
// request.
type forward struct {
	id    *authn.Identity
	token string
}

// New returns a Handler that forwards to target.
func New(a Authenticator, up Upstream, target *url.URL, opts Options) *Handler {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	h := &Handler{authn: a, upstream: up, log: opts.Logger, now: opts.Now, max: int64(opts.MaxInFlight)}
	h.proxy = &httputil.ReverseProxy{
		Rewrite:   func(pr *httputil.ProxyRequest) { rewrite(pr, target) },
		Transport: up,
		// Spec: PROXY-010
		// Decision: flush every write. Watch and log streams must reach the
		// client at once; the Go proxy already does so for unsized bodies,
		// this also covers sized ones.
		FlushInterval: -1,
		ErrorHandler:  h.proxyError,
		BufferPool:    bufferPool{},
		ErrorLog:      slog.NewLogLogger(opts.Logger.Handler(), slog.LevelWarn),
	}
	return h
}

// copyBuffers recycles the 32 KiB buffers that copy bodies.
// Decision: without a pool, ReverseProxy allocates one per request, which
// was most of the memory allocated per request in BenchmarkHandler_Get.
var copyBuffers = sync.Pool{New: func() any { b := make([]byte, 32<<10); return &b }}

type bufferPool struct{}

func (bufferPool) Get() []byte  { return *copyBuffers.Get().(*[]byte) }
func (bufferPool) Put(b []byte) { copyBuffers.Put(&b) }

// InFlight returns the number of requests in progress, upgraded connections
// included.
func (h *Handler) InFlight() int64 { return h.inFlight.Load() }

// ServeHTTP authenticates, checks and forwards one request.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := h.now()
	rec := &recorder{ResponseWriter: w}
	defer func() { h.logRequest(r, rec, start) }()

	// Spec: PROXY-017
	// Decision: the limit applies before authentication, so that a flood of
	// unauthenticated requests cannot use unbounded memory.
	if h.inFlight.Add(1) > h.max {
		h.inFlight.Add(-1)
		rec.Header().Set("Retry-After", "1")
		h.reject(rec, http.StatusTooManyRequests, "too many requests in progress, retry later")
		return
	}
	defer h.inFlight.Add(-1)

	id, err := h.authn.Authenticate(r.Context(), r.Header.Get("Authorization"))
	if err != nil {
		code := http.StatusUnauthorized
		var ae *authn.Error
		if errors.As(err, &ae) {
			code = ae.Code
		}
		h.reject(rec, code, err.Error())
		return
	}
	rec.id = id

	// Spec: PROXY-007
	for name := range r.Header {
		if strings.HasPrefix(http.CanonicalHeaderKey(name), "Impersonate-") {
			h.reject(rec, http.StatusForbidden,
				"impersonation (kubectl --as, --as-group) is not supported through Bosun")
			return
		}
	}

	// Spec: UPSTR-013
	token, err := h.upstream.Credential()
	if err != nil {
		rec.reason = err.Error()
		writeStatus(rec, http.StatusServiceUnavailable, "no credential for the Kubernetes API server")
		return
	}

	ctx := context.WithValue(r.Context(), forwardKey{}, &forward{id: id, token: token})
	// Spec: PROXY-004, PROXY-011, PROXY-012, PERF-004
	// Decision: the request context cancels the upstream request when the
	// client goes away; bodies are copied as streams by ReverseProxy.
	h.proxy.ServeHTTP(rec, r.WithContext(ctx))
}

// rewrite builds the upstream request.
func rewrite(pr *httputil.ProxyRequest, target *url.URL) {
	fw := pr.In.Context().Value(forwardKey{}).(*forward)
	// Spec: PROXY-004
	pr.SetURL(target)
	// Spec: PROXY-009
	// Decision: Rewrite drops the client's X-Forwarded-* headers, and
	// SetXForwarded sets X-Forwarded-For to the client's address only, so a
	// client cannot spoof its address in the API server's audit log.
	pr.SetXForwarded()

	h := pr.Out.Header
	// Spec: PROXY-006
	h.Del("Authorization")
	h.Del("Proxy-Authorization")
	h.Del("Cookie")
	stripBearerSubprotocols(h)
	// Spec: PROXY-008
	h.Del("X-Remote-User")
	h.Del("X-Remote-Group")
	for name := range h {
		if strings.HasPrefix(http.CanonicalHeaderKey(name), "X-Remote-Extra-") {
			delete(h, name)
		}
	}
	// Spec: PROXY-005
	// Decision: ADR-0005 — identity reaches the upstream through
	// impersonation. Header values are set directly: Kubernetes names may
	// hold characters that some header helpers would mangle.
	h["Impersonate-User"] = []string{fw.id.Username}
	if len(fw.id.Groups) > 0 {
		h["Impersonate-Group"] = append([]string(nil), fw.id.Groups...)
	}
	// Spec: UPSTR-007, UPSTR-010
	if fw.token != "" {
		h.Set("Authorization", "Bearer "+fw.token)
	}
}

// stripBearerSubprotocols removes WebSocket subprotocols that carry a bearer
// token, and keeps the others.
//
// Spec: PROXY-006
func stripBearerSubprotocols(h http.Header) {
	values := h.Values("Sec-WebSocket-Protocol")
	if len(values) == 0 {
		return
	}
	var kept []string
	for _, v := range values {
		for _, p := range strings.Split(v, ",") {
			p = strings.TrimSpace(p)
			if p != "" && !strings.HasPrefix(p, bearerSubprotocolPrefix) {
				kept = append(kept, p)
			}
		}
	}
	h.Del("Sec-WebSocket-Protocol")
	if len(kept) > 0 {
		h.Set("Sec-WebSocket-Protocol", strings.Join(kept, ", "))
	}
}

// proxyError answers when the upstream cannot be reached.
//
// Spec: PROXY-014, PROXY-012
func (h *Handler) proxyError(w http.ResponseWriter, r *http.Request, err error) {
	rec, _ := w.(*recorder)
	if r.Context().Err() != nil {
		// The client went away: nobody reads an answer.
		if rec != nil {
			rec.status, rec.reason = statusClientClosed, "the client closed the connection"
		}
		return
	}
	if rec != nil {
		rec.reason = err.Error()
	}
	if errors.Is(err, upstream.ErrNoCredential) {
		writeStatus(w, http.StatusServiceUnavailable, "no credential for the Kubernetes API server")
		return
	}
	// Decision: the client gets a generic message; the cause, which can name
	// internal addresses, goes to the log only.
	writeStatus(w, http.StatusBadGateway, "cannot reach the Kubernetes API server")
}

// reject answers with an error and records its reason for the log.
func (h *Handler) reject(rec *recorder, code int, reason string) {
	rec.reason = reason
	writeStatus(rec, code, reason)
}

// statusClientClosed is logged when the client leaves before the answer
// (the nginx convention); it is never sent.
const statusClientClosed = 499

// status is a Kubernetes metav1.Status.
type status struct {
	Kind       string   `json:"kind"`
	APIVersion string   `json:"apiVersion"`
	Metadata   struct{} `json:"metadata"`
	Status     string   `json:"status"`
	Message    string   `json:"message"`
	Reason     string   `json:"reason,omitempty"`
	Code       int      `json:"code"`
}

// statusReasons are the Kubernetes Status reasons of the codes Bosun
// generates. Kubernetes defines no reason for 502, so it has none.
var statusReasons = map[int]string{
	http.StatusUnauthorized:       "Unauthorized",
	http.StatusForbidden:          "Forbidden",
	http.StatusTooManyRequests:    "TooManyRequests",
	http.StatusServiceUnavailable: "ServiceUnavailable",
}

// writeStatus writes an error as a Kubernetes Status object, which kubectl
// and client libraries display.
//
// Spec: PROXY-013
func writeStatus(w http.ResponseWriter, code int, message string) {
	body, _ := json.Marshal(status{
		Kind: "Status", APIVersion: "v1", Status: "Failure",
		Message: "Bosun: " + message,
		Reason:  statusReasons[code], Code: code,
	})
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(code)
	_, _ = w.Write(append(body, '\n'))
}

// logRequest writes the request log line.
//
// Spec: LOG-002, LOG-003, LOG-004, LOG-005, LOG-006
// Decision: the line is built from an allow-list of fields; no header and
// no query string is ever copied into it, so no credential can leak there.
func (h *Handler) logRequest(r *http.Request, rec *recorder, start time.Time) {
	status := rec.status
	if status == 0 {
		status = http.StatusOK
	}
	attrs := []slog.Attr{
		slog.String("remote_addr", r.RemoteAddr),
		slog.String("user_agent", r.UserAgent()),
		slog.String("method", r.Method),
		// Decision: the path only. The query string can carry exec commands,
		// which can hold secrets typed by the user (LOG-005).
		slog.String("path", r.URL.Path),
		slog.Int("status", status),
		slog.Float64("duration_ms", float64(h.now().Sub(start).Microseconds())/1000),
	}
	if rec.id != nil {
		groups := rec.id.Groups
		if groups == nil {
			groups = []string{}
		}
		attrs = append(attrs,
			slog.String("idp", rec.id.IdP),
			slog.String("user", rec.id.Username),
			slog.Any("groups", groups))
	}
	if rec.reason != "" {
		attrs = append(attrs, slog.String("error", rec.reason))
	}
	h.log.LogAttrs(r.Context(), slog.LevelInfo, "request", attrs...)
}

// recorder captures what the log line needs from a response.
type recorder struct {
	http.ResponseWriter
	status int
	reason string
	id     *authn.Identity
}

func (r *recorder) WriteHeader(code int) {
	// 1xx answers other than 101 are interim; the final code comes later.
	if r.status == 0 && (code >= 200 || code == http.StatusSwitchingProtocols) {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *recorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.ResponseWriter.Write(b)
}

// Flush supports streamed responses (PROXY-010).
func (r *recorder) Flush() { _ = http.NewResponseController(r.ResponseWriter).Flush() }

// Hijack supports protocol upgrades (PROXY-011). The proxy writes the 101
// answer on the hijacked connection itself.
func (r *recorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, brw, err := http.NewResponseController(r.ResponseWriter).Hijack()
	if err == nil && r.status == 0 {
		r.status = http.StatusSwitchingProtocols
	}
	return conn, brw, err
}

// Unwrap gives http.ResponseController access to the original writer.
func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }
