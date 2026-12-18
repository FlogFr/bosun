// Package server runs Bosun: the gateway listener, the health listener and
// the background work, until the context ends.
package server

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/FlogFr/bosun/internal/authn"
	"github.com/FlogFr/bosun/internal/config"
	"github.com/FlogFr/bosun/internal/proxy"
	"github.com/FlogFr/bosun/internal/upstream"
)

const (
	// ShutdownTimeout is how long in-flight requests get to finish after
	// SIGTERM (PROXY-020). It fits in the 30 s default termination grace
	// period of Kubernetes.
	ShutdownTimeout = 25 * time.Second
	// readHeaderTimeout bounds how long a client takes to send its headers
	// (PROXY-015): slow clients cannot hold connections open for free.
	readHeaderTimeout = 10 * time.Second
	// maxHeaderBytes bounds request headers (PROXY-016).
	maxHeaderBytes = 1 << 20
	// idleTimeout closes idle keep-alive connections.
	idleTimeout = 2 * time.Minute
	// certReloadInterval is how often the serving certificate files are read
	// again (PROXY-003: within 60 s).
	certReloadInterval = 10 * time.Second
	// drainPoll is how often shutdown checks for remaining requests.
	drainPoll = 50 * time.Millisecond
)

// Options tunes Run. Zero values select the defaults.
type Options struct {
	Version string
	Logger  *slog.Logger
	// Upstream and Authn pass test doubles for the environment.
	Upstream upstream.Options
	Authn    authn.Options
	// After schedules background work. Default: time.After.
	After func(time.Duration) <-chan time.Time
	// ShutdownTimeout overrides ShutdownTimeout.
	ShutdownTimeout time.Duration
	// Listening, if set, receives the bound addresses once Bosun serves.
	Listening func(gateway, health net.Addr)
}

// Run serves until ctx ends, then shuts down gracefully. It returns an error
// when Bosun cannot start.
func Run(ctx context.Context, cfg *config.Config, opts Options) error {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	if opts.After == nil {
		opts.After = time.After
	}
	if opts.ShutdownTimeout == 0 {
		opts.ShutdownTimeout = ShutdownTimeout
	}
	logger := opts.Logger
	opts.Upstream.Logger, opts.Authn.Logger = logger, logger
	opts.Upstream.After, opts.Authn.After = opts.After, opts.After

	// Background work stops after the listeners, not with ctx: in-flight
	// requests still need fresh credentials while they drain.
	bg, stopBackground := context.WithCancel(context.WithoutCancel(ctx))
	defer stopBackground()

	auth, err := authn.New(cfg.IdentityProviders, opts.Authn)
	if err != nil {
		return err
	}
	up, err := upstream.New(bg, cfg.Upstream, opts.Upstream)
	if err != nil {
		return err
	}
	certs, err := newCertSource(cfg.Listen.TLSCertFile, cfg.Listen.TLSKeyFile)
	if err != nil {
		return err
	}

	var lc net.ListenConfig
	gwLn, err := lc.Listen(ctx, "tcp", cfg.Listen.Address)
	if err != nil {
		return fmt.Errorf("gateway listener: %w", err)
	}
	defer func() { _ = gwLn.Close() }()
	healthLn, err := lc.Listen(ctx, "tcp", cfg.Health.Address)
	if err != nil {
		return fmt.Errorf("health listener: %w", err)
	}
	defer func() { _ = healthLn.Close() }()

	auth.Start(bg)
	up.Start(bg)
	go certs.run(bg, opts.After, logger)

	handler := proxy.New(auth, up, up.URL, proxy.Options{
		MaxInFlight: cfg.Limits.MaxInFlightRequests,
		Logger:      logger,
	})
	gateway := newGatewayServer(handler, certs, logger)

	var draining atomic.Bool
	health := &http.Server{
		Handler:           healthHandler(&draining, auth, up),
		ReadHeaderTimeout: readHeaderTimeout,
		ErrorLog:          serverErrorLog(logger),
	}

	// Spec: LOG-007
	issuers := make([]string, len(cfg.IdentityProviders))
	for i, p := range cfg.IdentityProviders {
		issuers[i] = p.IssuerURL
	}
	logger.Info("Bosun started",
		"version", opts.Version,
		"gateway_address", gwLn.Addr().String(),
		"health_address", healthLn.Addr().String(),
		"issuers", issuers,
		"upstream", up.URL.Redacted())

	errc := make(chan error, 2)
	go func() { errc <- serveErr(gateway.ServeTLS(gwLn, "", "")) }()
	go func() { errc <- serveErr(health.Serve(healthLn)) }()
	if opts.Listening != nil {
		opts.Listening(gwLn.Addr(), healthLn.Addr())
	}

	select {
	case <-ctx.Done():
	case err := <-errc:
		return fmt.Errorf("serve: %w", err)
	}

	// Spec: PROXY-020
	draining.Store(true)
	logger.Info("Bosun is shutting down", "timeout", opts.ShutdownTimeout.String())
	shutdownCtx, cancel := context.WithTimeout(context.Background(), opts.ShutdownTimeout)
	defer cancel()
	// Shutdown stops accepting connections and waits for ordinary requests;
	// upgraded connections (exec, attach, port-forward) are not tracked by
	// http.Server, so the handler's own counter is waited for too.
	var wg sync.WaitGroup
	wg.Go(func() { _ = gateway.Shutdown(shutdownCtx) })
	wg.Go(func() { waitIdle(shutdownCtx, handler) })
	wg.Wait()
	if n := handler.InFlight(); n > 0 {
		logger.Warn("closing requests still in progress", "count", n)
	}
	_ = gateway.Close()
	_ = health.Close()
	return nil
}

// newGatewayServer returns the HTTPS server of the gateway listener.
func newGatewayServer(handler http.Handler, certs *certSource, logger *slog.Logger) *http.Server {
	return &http.Server{
		Handler: handler,
		// Spec: PROXY-001, PROXY-002, PROXY-003
		TLSConfig: &tls.Config{
			MinVersion:     tls.VersionTLS12,
			GetCertificate: certs.get,
		},
		// Spec: PROXY-015
		ReadHeaderTimeout: readHeaderTimeout,
		// Spec: PROXY-016
		MaxHeaderBytes: maxHeaderBytes,
		IdleTimeout:    idleTimeout,
		ErrorLog:       serverErrorLog(logger),
		// Decision: no ReadTimeout nor WriteTimeout: watch, logs --follow
		// and exec requests legitimately last for hours.
	}
}

func serveErr(err error) error {
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// waitIdle returns when the handler has no request in progress, or when ctx
// ends.
func waitIdle(ctx context.Context, h *proxy.Handler) {
	t := time.NewTicker(drainPoll)
	defer t.Stop()
	for h.InFlight() > 0 {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

type readiness interface{ Ready() bool }

// healthHandler serves /healthz and /readyz.
func healthHandler(draining *atomic.Bool, auth, up readiness) http.Handler {
	mux := http.NewServeMux()
	// Spec: PROXY-018
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok\n"))
	})
	// Spec: PROXY-019, PROXY-020
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		var reasons []string
		if draining.Load() {
			reasons = append(reasons, "shutting down")
		}
		if !auth.Ready() {
			reasons = append(reasons, "signing keys of an identity provider not loaded")
		}
		if !up.Ready() {
			reasons = append(reasons, "no upstream credential")
		}
		if len(reasons) > 0 {
			http.Error(w, "not ready: "+strings.Join(reasons, ", "), http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ok\n"))
	})
	return mux
}

// serverErrorLog routes the HTTP server's own errors to the JSON log.
// Decision: TLS handshake errors are dropped: load balancer probes cause
// one every few seconds, and they say nothing about Bosun.
func serverErrorLog(logger *slog.Logger) *log.Logger {
	return log.New(writerFunc(func(p []byte) (int, error) {
		msg := strings.TrimSpace(string(p))
		if !strings.Contains(msg, "TLS handshake error") {
			logger.Warn("HTTP server error", "error", msg)
		}
		return len(p), nil
	}), "", 0)
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// certSource serves the current gateway certificate and reloads it when its
// files change.
type certSource struct {
	certFile, keyFile string
	cert              atomic.Pointer[tls.Certificate]
	certPEM, keyPEM   []byte
}

func newCertSource(certFile, keyFile string) (*certSource, error) {
	c := &certSource{certFile: certFile, keyFile: keyFile}
	if _, err := c.reload(); err != nil {
		return nil, fmt.Errorf("gateway certificate: %w", err)
	}
	return c, nil
}

func (c *certSource) get(*tls.ClientHelloInfo) (*tls.Certificate, error) { return c.cert.Load(), nil }

// reload reads the files and swaps the certificate if they changed. It
// reports whether the certificate changed.
//
// Spec: PROXY-003
func (c *certSource) reload() (bool, error) {
	// #nosec G304 -- the administrator chooses these files.
	certPEM, err := os.ReadFile(c.certFile)
	if err != nil {
		return false, err
	}
	// #nosec G304 -- the administrator chooses these files.
	keyPEM, err := os.ReadFile(c.keyFile)
	if err != nil {
		return false, err
	}
	if bytes.Equal(certPEM, c.certPEM) && bytes.Equal(keyPEM, c.keyPEM) {
		return false, nil
	}
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return false, err
	}
	c.certPEM, c.keyPEM = certPEM, keyPEM
	c.cert.Store(&pair)
	return true, nil
}

func (c *certSource) run(ctx context.Context, after func(time.Duration) <-chan time.Time, logger *slog.Logger) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-after(certReloadInterval):
		}
		changed, err := c.reload()
		switch {
		case err != nil:
			// Decision: keep serving the previous certificate; the
			// certificate and the key are often not replaced at the same
			// instant.
			logger.Error("cannot load the gateway certificate", "error", err.Error())
		case changed:
			logger.Info("gateway certificate reloaded")
		}
	}
}
