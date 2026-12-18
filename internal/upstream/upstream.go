// Package upstream connects Bosun to the Kubernetes API server: its address,
// the TLS trust, and Bosun's own upstream credential.
package upstream

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/FlogFr/bosun/internal/config"
)

const (
	// DefaultServiceAccountDir is where Kubernetes mounts a pod's service
	// account token and the cluster CA.
	DefaultServiceAccountDir = "/var/run/secrets/kubernetes.io/serviceaccount"

	// reloadInterval is how often credential and CA files are read again.
	// Decision: poll instead of watching the files (inotify): no dependency,
	// and it also works with the symlink swaps of Kubernetes volumes. 10 s
	// keeps UPSTR-009 (60 s) with margin.
	reloadInterval = 10 * time.Second
	// dialTimeout bounds the connection to the upstream (PROXY-014).
	dialTimeout = 10 * time.Second
)

// ErrNoCredential means that Bosun has no upstream credential to send.
var ErrNoCredential = errors.New("no upstream credential available")

// Options tunes an Upstream. Zero values select the defaults.
type Options struct {
	Now    func() time.Time
	After  func(time.Duration) <-chan time.Time
	Logger *slog.Logger
	// LookupEnv reads environment variables. Default: os.LookupEnv.
	LookupEnv func(string) (string, bool)
	// ServiceAccountDir holds the in-cluster token and CA. Default:
	// DefaultServiceAccountDir.
	ServiceAccountDir string
	// LoadAWSConfig returns the AWS configuration for EKS. Default: the AWS
	// default configuration and credential chain.
	LoadAWSConfig AWSConfigLoader
}

// Upstream is the connection to the Kubernetes API server.
type Upstream struct {
	// URL is the API server's base URL.
	URL *url.URL

	log   *slog.Logger
	now   func() time.Time
	after func(time.Duration) <-chan time.Time

	caFile, certFile, keyFile string
	tokenFile                 *fileSource
	eks                       *eksTokens

	mu        sync.Mutex // serializes reloads
	ca        []byte
	cert, key []byte

	transports atomic.Pointer[transports]
	startOnce  sync.Once
}

// transports holds one transport for ordinary requests (HTTP/2 allowed) and
// one for protocol upgrades.
// Decision: upgrades (SPDY for exec, attach, port-forward) need HTTP/1.1;
// the Go transport only forces HTTP/1.1 for WebSocket upgrades.
type transports struct {
	normal  *http.Transport
	upgrade *http.Transport
}

// New prepares the connection to the upstream and loads its files once.
// It fails only on errors that a restart cannot fix: configuration and
// environment.
func New(ctx context.Context, c config.Upstream, opts Options) (*Upstream, error) {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.After == nil {
		opts.After = time.After
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	if opts.LookupEnv == nil {
		opts.LookupEnv = os.LookupEnv
	}
	if opts.ServiceAccountDir == "" {
		opts.ServiceAccountDir = DefaultServiceAccountDir
	}
	if opts.LoadAWSConfig == nil {
		opts.LoadAWSConfig = LoadDefaultAWSConfig
	}

	u := &Upstream{
		log:   opts.Logger.With("upstream", ""),
		now:   opts.Now,
		after: opts.After,
	}
	server := c.Server
	if c.InCluster() {
		// Spec: UPSTR-001, UPSTR-002
		host, okHost := opts.LookupEnv("KUBERNETES_SERVICE_HOST")
		port, okPort := opts.LookupEnv("KUBERNETES_SERVICE_PORT")
		if !okHost || !okPort || host == "" || port == "" {
			return nil, errors.New("upstream: Bosun does not run in a Kubernetes pod " +
				"(KUBERNETES_SERVICE_HOST is not set): set upstream.server")
		}
		server = "https://" + net.JoinHostPort(host, port)
		c.CAFile = filepath.Join(opts.ServiceAccountDir, "ca.crt")
		c.TokenFile = filepath.Join(opts.ServiceAccountDir, "token")
	}
	// Spec: UPSTR-003
	parsed, err := url.Parse(server)
	if err != nil {
		return nil, fmt.Errorf("upstream: server: %w", err)
	}
	u.URL = parsed
	// Spec: LOG-006 — a password in the server URL is never logged.
	u.log = opts.Logger.With("upstream", parsed.Redacted())
	u.caFile, u.certFile, u.keyFile = c.CAFile, c.ClientCertificateFile, c.ClientKeyFile
	if c.TokenFile != "" {
		u.tokenFile = &fileSource{path: c.TokenFile}
	}
	if c.EKS != nil {
		// Spec: UPSTR-010, UPSTR-011
		awsCfg, err := opts.LoadAWSConfig(ctx, c.EKS.Region)
		if err != nil {
			return nil, fmt.Errorf("upstream: load the AWS configuration: %w", err)
		}
		if awsCfg.Region == "" {
			return nil, errors.New("upstream: no AWS region: set upstream.eks.region or AWS_REGION")
		}
		u.eks = &eksTokens{presign: newEKSPresigner(awsCfg, c.EKS.ClusterName), now: opts.Now}
	}

	u.reload(ctx)
	return u, nil
}

// Start keeps the files and the EKS token fresh until ctx ends.
//
// Spec: UPSTR-009, UPSTR-012
func (u *Upstream) Start(ctx context.Context) {
	u.startOnce.Do(func() {
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case <-u.after(reloadInterval):
					u.reload(ctx)
				}
			}
		}()
		if u.eks != nil {
			go u.eks.run(ctx, u.after, u.log)
		}
	})
}

// Ready reports whether Bosun can authenticate to the upstream.
//
// Spec: PROXY-019
func (u *Upstream) Ready() bool {
	if u.transports.Load() == nil {
		return false
	}
	_, err := u.Credential()
	return err == nil
}

// Credential returns the bearer token to send to the upstream, or "" when
// Bosun authenticates with a client certificate.
//
// Spec: UPSTR-007, UPSTR-010, UPSTR-013
func (u *Upstream) Credential() (string, error) {
	switch {
	case u.tokenFile != nil:
		token := strings.TrimSpace(string(u.tokenFile.content()))
		if token == "" {
			return "", ErrNoCredential
		}
		return token, nil
	case u.eks != nil:
		return u.eks.token()
	default:
		u.mu.Lock()
		defer u.mu.Unlock()
		if u.cert == nil {
			return "", ErrNoCredential
		}
		return "", nil
	}
}

// RoundTrip sends a request to the upstream over the current transport.
func (u *Upstream) RoundTrip(req *http.Request) (*http.Response, error) {
	t := u.transports.Load()
	if t == nil {
		return nil, ErrNoCredential
	}
	if isUpgrade(req) {
		return t.upgrade.RoundTrip(req)
	}
	return t.normal.RoundTrip(req)
}

func isUpgrade(req *http.Request) bool {
	for _, v := range req.Header.Values("Connection") {
		for _, token := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(token), "upgrade") {
				return true
			}
		}
	}
	return false
}

// reload reads the token, CA and client certificate files, and rebuilds the
// transports when the CA or the certificate changed. A file that cannot be
// read keeps its previous content.
//
// Spec: UPSTR-009, LOG-008
func (u *Upstream) reload(_ context.Context) {
	u.mu.Lock()
	defer u.mu.Unlock()

	if u.tokenFile != nil {
		if err := u.tokenFile.reload(); err != nil {
			u.log.Error("cannot read the upstream token file", "error", err.Error())
		}
	}

	ca, cert, key := u.ca, u.cert, u.key
	var errs []error
	if u.caFile != "" {
		b, err := readFile(u.caFile)
		if err != nil {
			errs = append(errs, err)
		} else {
			ca = b
		}
	}
	if u.certFile != "" {
		c, errC := readFile(u.certFile)
		k, errK := readFile(u.keyFile)
		if err := errors.Join(errC, errK); err != nil {
			errs = append(errs, err)
		} else {
			cert, key = c, k
		}
	}
	if len(errs) > 0 {
		u.log.Error("cannot read the upstream TLS files", "error", errors.Join(errs...).Error())
	}
	if u.transports.Load() != nil && bytes.Equal(ca, u.ca) && bytes.Equal(cert, u.cert) && bytes.Equal(key, u.key) {
		return
	}
	if (u.caFile != "" && ca == nil) || (u.certFile != "" && cert == nil) {
		return // not loaded yet; already logged
	}
	t, err := buildTransports(ca, cert, key)
	if err != nil {
		// Decision: keep the previous transports; a certificate and its key
		// are often not replaced at the same instant.
		u.log.Error("cannot use the upstream TLS files", "error", err.Error())
		return
	}
	u.ca, u.cert, u.key = ca, cert, key
	if old := u.transports.Swap(t); old != nil {
		old.normal.CloseIdleConnections()
		old.upgrade.CloseIdleConnections()
	}
}

// buildTransports returns transports that trust ca (the system CAs if nil)
// and present cert and key if set.
//
// Spec: UPSTR-005, UPSTR-008
func buildTransports(ca, cert, key []byte) (*transports, error) {
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if ca != nil {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(ca) {
			return nil, errors.New("the CA file holds no PEM certificate")
		}
		tlsConfig.RootCAs = pool
	}
	if cert != nil {
		pair, err := tls.X509KeyPair(cert, key)
		if err != nil {
			return nil, fmt.Errorf("client certificate: %w", err)
		}
		tlsConfig.Certificates = []tls.Certificate{pair}
	}
	newTransport := func(cfg *tls.Config) *http.Transport {
		return &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}).DialContext,
			TLSClientConfig:       cfg,
			TLSHandshakeTimeout:   dialTimeout,
			MaxIdleConns:          100,
			MaxIdleConnsPerHost:   100,
			IdleConnTimeout:       90 * time.Second,
			ExpectContinueTimeout: time.Second,
		}
	}
	// Decision: keep-alive and HTTP/2 to the upstream (CLAUDE.md §8): one
	// TLS handshake serves many requests.
	normal := newTransport(tlsConfig)
	normal.ForceAttemptHTTP2 = true
	upgradeTLS := tlsConfig.Clone()
	upgradeTLS.NextProtos = []string{"http/1.1"}
	upgrade := newTransport(upgradeTLS)
	return &transports{normal: normal, upgrade: upgrade}, nil
}

// fileSource is the last content read from a file.
type fileSource struct {
	path string
	mu   sync.RWMutex
	data []byte
}

func (f *fileSource) content() []byte {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.data
}

func (f *fileSource) reload() error {
	b, err := readFile(f.path)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.data = b
	return nil
}

// readFile reads a small credential or certificate file.
func readFile(path string) ([]byte, error) {
	// #nosec G304 -- the administrator chooses these files.
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(b) == 0 {
		return nil, fmt.Errorf("%s is empty", path)
	}
	return b, nil
}
