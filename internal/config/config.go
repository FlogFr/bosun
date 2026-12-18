// Package config loads and validates Bosun's configuration file.
//
// Decision: ADR-0008 — one YAML file, decoded with sigs.k8s.io/yaml into JSON
// tags, unknown keys refused.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"

	"sigs.k8s.io/yaml"
)

// Defaults of the configuration keys. The administrator configuration
// reference (docs/admin/configuration.md) documents the same values.
const (
	DefaultListenAddress       = ":8443"
	DefaultHealthAddress       = ":8081"
	DefaultMaxInFlightRequests = 1000
	DefaultUsernameClaim       = "email"
	DefaultGroupsClaim         = "groups"
	DefaultSigningAlgorithm    = "RS256"

	// GoogleIssuerURL is the issuer of Google ID tokens.
	GoogleIssuerURL = "https://accounts.google.com"

	// reservedPrefix starts every name that Kubernetes reserves for itself.
	reservedPrefix = "system:"
)

// Config is the whole configuration file.
type Config struct {
	Listen            Listen             `json:"listen"`
	Health            Health             `json:"health"`
	Limits            Limits             `json:"limits"`
	IdentityProviders []IdentityProvider `json:"identityProviders"`
	Upstream          Upstream           `json:"upstream"`
}

// Listen configures the gateway listener.
type Listen struct {
	Address     string `json:"address"`
	TLSCertFile string `json:"tlsCertFile"`
	TLSKeyFile  string `json:"tlsKeyFile"`
}

// Health configures the health listener.
type Health struct {
	Address string `json:"address"`
}

// Limits bounds the work Bosun accepts.
type Limits struct {
	MaxInFlightRequests int `json:"maxInFlightRequests"`
}

// IdentityProvider is one trusted OIDC identity provider.
type IdentityProvider struct {
	Name              string   `json:"name"`
	IssuerURL         string   `json:"issuerURL"`
	ClientID          string   `json:"clientID"`
	CAFile            string   `json:"caFile"`
	SigningAlgorithms []string `json:"signingAlgorithms"`
	UsernameClaim     string   `json:"usernameClaim"`
	// Decision: the prefixes are pointers so that an explicit empty prefix
	// ("") can be told apart from an unset one, which defaults to "<name>:".
	UsernamePrefix *string  `json:"usernamePrefix"`
	GroupsClaim    string   `json:"groupsClaim"`
	GroupsPrefix   *string  `json:"groupsPrefix"`
	HostedDomains  []string `json:"hostedDomains"`
}

// Upstream configures the connection to the Kubernetes API server.
type Upstream struct {
	Server                string `json:"server"`
	CAFile                string `json:"caFile"`
	TokenFile             string `json:"tokenFile"`
	ClientCertificateFile string `json:"clientCertificateFile"`
	ClientKeyFile         string `json:"clientKeyFile"`
	EKS                   *EKS   `json:"eks"`
}

// EKS configures authentication to an Amazon EKS cluster with AWS credentials.
type EKS struct {
	ClusterName string `json:"clusterName"`
	Region      string `json:"region"`
}

// InCluster reports whether Bosun forwards to the cluster it runs in.
//
// Spec: UPSTR-001
func (u Upstream) InCluster() bool { return u.Server == "" }

// allowedSigningAlgorithms are the asymmetric JWS algorithms Bosun accepts.
// Decision: no HMAC algorithm: its key would be the client secret, which a
// gateway must not hold, and "none" disables the signature.
var allowedSigningAlgorithms = []string{
	"RS256", "RS384", "RS512", "PS256", "PS384", "PS512", "ES256", "ES384", "ES512", "EdDSA",
}

// namePattern is a DNS label: IdP names appear in prefixes and log fields.
var namePattern = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)

// Load reads, decodes, defaults and validates the configuration file at path.
//
// Spec: CLI-004, CLI-005
func Load(path string) (*Config, error) {
	// #nosec G304 -- the administrator chooses the configuration file.
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read configuration: %w", err)
	}
	return Parse(data)
}

// Parse decodes, defaults and validates a configuration document.
//
// Spec: CLI-005
func Parse(data []byte) (*Config, error) {
	var c Config
	if err := yaml.UnmarshalStrict(data, &c); err != nil {
		return nil, fmt.Errorf("decode configuration: %w", err)
	}
	c.applyDefaults()
	if err := c.validate(); err != nil {
		return nil, fmt.Errorf("invalid configuration:\n%w", err)
	}
	return &c, nil
}

func (c *Config) applyDefaults() {
	if c.Listen.Address == "" {
		c.Listen.Address = DefaultListenAddress
	}
	if c.Health.Address == "" {
		c.Health.Address = DefaultHealthAddress
	}
	if c.Limits.MaxInFlightRequests == 0 {
		c.Limits.MaxInFlightRequests = DefaultMaxInFlightRequests
	}
	for i := range c.IdentityProviders {
		p := &c.IdentityProviders[i]
		if len(p.SigningAlgorithms) == 0 {
			p.SigningAlgorithms = []string{DefaultSigningAlgorithm}
		}
		if p.UsernameClaim == "" {
			p.UsernameClaim = DefaultUsernameClaim
		}
		if p.GroupsClaim == "" {
			p.GroupsClaim = DefaultGroupsClaim
		}
		// Spec: AUTHN-010, AUTHN-013 — default prefix is "<name>:".
		if p.UsernamePrefix == nil {
			s := p.Name + ":"
			p.UsernamePrefix = &s
		}
		if p.GroupsPrefix == nil {
			s := p.Name + ":"
			p.GroupsPrefix = &s
		}
	}
}

// validate returns every problem at once, so that an administrator fixes the
// file in one pass.
func (c *Config) validate() error {
	var errs []error
	add := func(key, format string, args ...any) {
		errs = append(errs, fmt.Errorf("%s: %s", key, fmt.Sprintf(format, args...)))
	}

	if c.Listen.TLSCertFile == "" {
		add("listen.tlsCertFile", "required")
	}
	if c.Listen.TLSKeyFile == "" {
		add("listen.tlsKeyFile", "required")
	}
	if c.Limits.MaxInFlightRequests < 0 {
		add("limits.maxInFlightRequests", "must be positive, got %d", c.Limits.MaxInFlightRequests)
	}

	if len(c.IdentityProviders) == 0 {
		add("identityProviders", "at least one identity provider is required")
	}
	names := map[string]bool{}
	issuers := map[string]bool{}
	for i, p := range c.IdentityProviders {
		key := fmt.Sprintf("identityProviders[%d]", i)
		if !namePattern.MatchString(p.Name) {
			add(key+".name", "must be a lowercase DNS label (a-z, 0-9, -), got %q", p.Name)
		}
		// Spec: AUTHN-030
		if names[p.Name] {
			add(key+".name", "duplicate name %q", p.Name)
		}
		names[p.Name] = true
		if issuers[p.IssuerURL] {
			add(key+".issuerURL", "duplicate issuer %q", p.IssuerURL)
		}
		issuers[p.IssuerURL] = true

		// Spec: AUTHN-026
		if u, err := url.Parse(p.IssuerURL); err != nil || u.Scheme != "https" || u.Host == "" ||
			u.RawQuery != "" || u.Fragment != "" {
			add(key+".issuerURL", "must be an https:// URL without query or fragment, got %q", p.IssuerURL)
		}
		if p.ClientID == "" {
			add(key+".clientID", "required")
		}
		// Spec: AUTHN-027
		for _, alg := range p.SigningAlgorithms {
			if !slices.Contains(allowedSigningAlgorithms, alg) {
				add(key+".signingAlgorithms", "%q is not allowed; use one of %s", alg,
					strings.Join(allowedSigningAlgorithms, ", "))
			}
		}
		// Spec: AUTHN-028
		if strings.HasPrefix(*p.UsernamePrefix, reservedPrefix) {
			add(key+".usernamePrefix", "must not start with %q", reservedPrefix)
		}
		if strings.HasPrefix(*p.GroupsPrefix, reservedPrefix) {
			add(key+".groupsPrefix", "must not start with %q", reservedPrefix)
		}
		// Spec: AUTHN-029
		// Decision: without a domain list, any Google account in the world
		// could authenticate and get the rights of system:authenticated.
		if p.IssuerURL == GoogleIssuerURL && len(p.HostedDomains) == 0 {
			add(key+".hostedDomains", "required for Google: list your Google Workspace domains")
		}
		for _, d := range p.HostedDomains {
			if d == "" {
				add(key+".hostedDomains", "must not contain an empty domain")
			}
		}
	}

	errs = append(errs, c.Upstream.validate()...)
	return errors.Join(errs...)
}

func (u Upstream) validate() []error {
	var errs []error
	add := func(key, format string, args ...any) {
		errs = append(errs, fmt.Errorf("%s: %s", key, fmt.Sprintf(format, args...)))
	}
	if u.InCluster() {
		// Decision: in-cluster mode takes its server, CA and token from the
		// pod. Settings meant for an explicit server are refused rather than
		// half-applied.
		for key, set := range map[string]bool{
			"upstream.caFile":                u.CAFile != "",
			"upstream.tokenFile":             u.TokenFile != "",
			"upstream.clientCertificateFile": u.ClientCertificateFile != "",
			"upstream.clientKeyFile":         u.ClientKeyFile != "",
			"upstream.eks":                   u.EKS != nil,
		} {
			if set {
				add(key, "requires upstream.server")
			}
		}
		slices.SortFunc(errs, func(a, b error) int { return strings.Compare(a.Error(), b.Error()) })
		return errs
	}

	// Spec: UPSTR-004
	if s, err := url.Parse(u.Server); err != nil || s.Scheme != "https" || s.Host == "" {
		add("upstream.server", "must be an https:// URL, got %q", u.Server)
	}
	// Spec: UPSTR-006
	methods := 0
	for _, set := range []bool{u.TokenFile != "", u.ClientCertificateFile != "", u.EKS != nil} {
		if set {
			methods++
		}
	}
	if methods != 1 {
		add("upstream", "set exactly one of tokenFile, clientCertificateFile or eks, got %d", methods)
	}
	if (u.ClientCertificateFile == "") != (u.ClientKeyFile == "") {
		add("upstream.clientKeyFile", "clientCertificateFile and clientKeyFile go together")
	}
	if u.EKS != nil && u.EKS.ClusterName == "" {
		add("upstream.eks.clusterName", "required")
	}
	return errs
}
