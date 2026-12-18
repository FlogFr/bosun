package authn

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-jose/go-jose/v4"

	"github.com/FlogFr/bosun/internal/config"
)

const (
	// retryInterval is the delay between two attempts to load an IdP that
	// has never been loaded.
	retryInterval = 10 * time.Second
	// refreshInterval is the delay between two fetches of loaded signing keys.
	refreshInterval = time.Hour
	// idpTimeout bounds every HTTP exchange with an IdP.
	idpTimeout = 10 * time.Second
)

// provider is one configured identity provider.
type provider struct {
	name           string
	issuer         string
	clientID       string
	algs           []string
	usernameClaim  string
	usernamePrefix string
	groupsClaim    string
	groupsPrefix   string
	hostedDomains  map[string]bool

	client   *http.Client
	keys     *keySet
	verifier *oidc.IDTokenVerifier
	log      *slog.Logger
}

func newProvider(c config.IdentityProvider, now func() time.Time, log *slog.Logger) (*provider, error) {
	client, err := idpClient(c.CAFile)
	if err != nil {
		return nil, fmt.Errorf("identity provider %q: %w", c.Name, err)
	}
	algs := make([]jose.SignatureAlgorithm, len(c.SigningAlgorithms))
	for i, a := range c.SigningAlgorithms {
		algs[i] = jose.SignatureAlgorithm(a)
	}
	keys := &keySet{client: client, algs: algs, now: now}
	p := &provider{
		name:           c.Name,
		issuer:         c.IssuerURL,
		clientID:       c.ClientID,
		algs:           c.SigningAlgorithms,
		usernameClaim:  c.UsernameClaim,
		usernamePrefix: *c.UsernamePrefix,
		groupsClaim:    c.GroupsClaim,
		groupsPrefix:   *c.GroupsPrefix,
		client:         client,
		keys:           keys,
		log:            log.With("idp", c.Name),
	}
	if len(c.HostedDomains) > 0 {
		p.hostedDomains = make(map[string]bool, len(c.HostedDomains))
		for _, d := range c.HostedDomains {
			p.hostedDomains[strings.ToLower(d)] = true
		}
	}
	// Spec: AUTHN-002, AUTHN-003, AUTHN-004, AUTHN-005, AUTHN-006
	// Decision: ADR-0006 — go-oidc checks the signature, iss (with Google's
	// "accounts.google.com" exception), aud and alg. Bosun checks exp and nbf
	// itself (SkipExpiryCheck) to apply a 30 s skew with an injected clock.
	p.verifier = oidc.NewVerifier(c.IssuerURL, keys, &oidc.Config{
		ClientID:             c.ClientID,
		SupportedSigningAlgs: c.SigningAlgorithms,
		SkipExpiryCheck:      true,
	})
	return p, nil
}

// idpClient returns the HTTPS client used to reach an IdP.
//
// Spec: AUTHN-023
func idpClient(caFile string) (*http.Client, error) {
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if caFile != "" {
		// #nosec G304 -- the administrator chooses the CA file.
		pem, err := os.ReadFile(caFile)
		if err != nil {
			return nil, fmt.Errorf("read caFile: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("caFile %s holds no PEM certificate", caFile)
		}
		tlsConfig.RootCAs = pool
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = tlsConfig
	return &http.Client{
		Transport: transport,
		Timeout:   idpTimeout,
		// Decision: never follow a redirect to plain HTTP: the keys would
		// travel unauthenticated.
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if req.URL.Scheme != "https" {
				return fmt.Errorf("refusing redirect to %s: only https is allowed", req.URL)
			}
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			return nil
		},
	}, nil
}

func (p *provider) ready() bool { return p.keys.isLoaded() }

// discover reads the IdP's discovery document and records its jwks_uri.
//
// Spec: AUTHN-018, AUTHN-019, AUTHN-023
func (p *provider) discover(ctx context.Context) error {
	u := strings.TrimSuffix(p.issuer, "/") + "/.well-known/openid-configuration"
	var doc struct {
		Issuer  string `json:"issuer"`
		JWKSURI string `json:"jwks_uri"`
	}
	if err := getJSON(ctx, p.client, u, &doc); err != nil {
		return fmt.Errorf("discovery: %w", err)
	}
	if doc.Issuer != p.issuer {
		return fmt.Errorf("discovery: the document's issuer %q is not the configured issuerURL %q", doc.Issuer, p.issuer)
	}
	if !strings.HasPrefix(doc.JWKSURI, "https://") {
		return fmt.Errorf("discovery: jwks_uri %q is not an https URL", doc.JWKSURI)
	}
	p.keys.setURL(doc.JWKSURI)
	return nil
}

// sync loads the IdP if it was never loaded, or refreshes its keys.
func (p *provider) sync(ctx context.Context) error {
	if !p.ready() {
		if err := p.discover(ctx); err != nil {
			return err
		}
	}
	return p.keys.fetch(ctx)
}

// run loads the IdP, retries until it succeeds, then refreshes its keys.
//
// Spec: AUTHN-018, AUTHN-020, AUTHN-022, LOG-008
func (p *provider) run(ctx context.Context, after func(time.Duration) <-chan time.Time) {
	for {
		if err := p.sync(ctx); err != nil && ctx.Err() == nil {
			p.log.Error("cannot fetch the signing keys of the identity provider", "error", err.Error())
		}
		wait := refreshInterval
		if !p.ready() {
			wait = retryInterval
		}
		select {
		case <-ctx.Done():
			return
		case <-after(wait):
		}
	}
}
