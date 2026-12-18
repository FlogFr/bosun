// Package authn authenticates requests with OIDC ID tokens and maps them to a
// Kubernetes username and groups.
package authn

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/FlogFr/bosun/internal/config"
)

const (
	// clockSkew is the tolerance on exp and nbf.
	// Decision: 30 s covers unsynchronized nodes and IdPs; more would widen
	// the replay window of a stolen token.
	clockSkew = 30 * time.Second
	// DefaultCacheSize is the number of validated tokens kept in memory.
	DefaultCacheSize = 10000
	// googleIssuerNoScheme is the iss value Google sometimes sends.
	googleIssuerNoScheme = "accounts.google.com"
	reservedPrefix       = "system:"
)

// Identity is an authenticated user. It is shared through the token cache:
// callers must not modify it.
type Identity struct {
	// IdP is the name of the identity provider that issued the token.
	IdP string
	// Username and Groups are the Kubernetes username and groups, prefixed.
	Username string
	Groups   []string
	// Expiry is the token's exp.
	Expiry time.Time
}

// Error is an authentication failure, with the HTTP status code to return
// and a reason safe to show to the client and to log.
type Error struct {
	Code   int
	Reason string
}

func (e *Error) Error() string { return e.Reason }

func unauthorized(format string, args ...any) *Error {
	return &Error{Code: http.StatusUnauthorized, Reason: fmt.Sprintf(format, args...)}
}

// Options tunes an Authenticator. Zero values select the defaults.
type Options struct {
	// Now returns the current time. Default: time.Now.
	Now func() time.Time
	// After schedules the background fetches. Default: time.After.
	After func(time.Duration) <-chan time.Time
	// Logger receives errors from the background fetches.
	Logger *slog.Logger
	// CacheSize is the number of validated tokens kept. Default:
	// DefaultCacheSize.
	CacheSize int
}

// Authenticator validates ID tokens from the configured identity providers.
type Authenticator struct {
	providers []*provider
	byIssuer  map[string]*provider
	cache     *tokenCache
	now       func() time.Time
	after     func(time.Duration) <-chan time.Time
	startOnce sync.Once
}

// New builds an Authenticator. It does not contact the IdPs: call Start.
func New(idps []config.IdentityProvider, opts Options) (*Authenticator, error) {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.After == nil {
		opts.After = time.After
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	if opts.CacheSize <= 0 {
		opts.CacheSize = DefaultCacheSize
	}
	a := &Authenticator{
		byIssuer: make(map[string]*provider, len(idps)),
		cache:    newTokenCache(opts.CacheSize),
		now:      opts.Now,
		after:    opts.After,
	}
	for _, c := range idps {
		p, err := newProvider(c, opts.Now, opts.Logger)
		if err != nil {
			return nil, err
		}
		a.providers = append(a.providers, p)
		a.byIssuer[p.issuer] = p
		// Spec: AUTHN-003
		if p.issuer == config.GoogleIssuerURL {
			a.byIssuer[googleIssuerNoScheme] = p
		}
	}
	return a, nil
}

// Start loads every IdP in the background, then keeps their keys fresh,
// until ctx ends.
//
// Spec: AUTHN-018
func (a *Authenticator) Start(ctx context.Context) {
	a.startOnce.Do(func() {
		for _, p := range a.providers {
			go p.run(ctx, a.after)
		}
	})
}

// Ready reports whether the signing keys of every IdP are loaded.
//
// Spec: PROXY-019
func (a *Authenticator) Ready() bool {
	for _, p := range a.providers {
		if !p.ready() {
			return false
		}
	}
	return true
}

// Authenticate validates the bearer token of an Authorization header value.
// The returned error is an *Error.
func (a *Authenticator) Authenticate(ctx context.Context, authorization string) (*Identity, error) {
	// Spec: AUTHN-001
	token, ok := bearerToken(authorization)
	if !ok {
		return nil, unauthorized("missing bearer token")
	}

	// Spec: AUTHN-024
	key := sha256.Sum256([]byte(token))
	now := a.now()
	if id := a.cache.get(key, now); id != nil {
		return id, nil
	}

	id, err := a.validate(ctx, token, now)
	if err != nil {
		return nil, err
	}
	if id.Expiry.After(now) {
		a.cache.add(key, id)
	}
	return id, nil
}

// validate runs every check on a token that is not in the cache.
//
// Spec: AUTHN-009 — every reason below names the failed check, never the token.
func (a *Authenticator) validate(ctx context.Context, token string, now time.Time) (*Identity, error) {
	// Decision: read alg, iss and aud before verifying the signature, only to
	// pick the IdP and to give a precise reason. go-oidc checks them again on
	// the verified token.
	hdr, unverified, err := peek(token)
	if err != nil {
		return nil, unauthorized("malformed token")
	}
	// Spec: AUTHN-002
	p := a.byIssuer[unverified.Issuer]
	if p == nil {
		return nil, unauthorized("token issuer %q is not trusted", unverified.Issuer)
	}
	// Spec: AUTHN-020
	if !p.ready() {
		return nil, &Error{
			Code:   http.StatusServiceUnavailable,
			Reason: fmt.Sprintf("the signing keys of identity provider %q are not available yet", p.name),
		}
	}
	// Spec: AUTHN-005
	if !slices.Contains(p.algs, hdr.Alg) {
		return nil, unauthorized("token signing algorithm %q is not allowed", hdr.Alg)
	}
	// Spec: AUTHN-006
	if !slices.Contains(unverified.Audience, p.clientID) {
		return nil, unauthorized("token audience does not include the client ID of identity provider %q", p.name)
	}
	// Spec: AUTHN-004
	idToken, err := p.verifier.Verify(ctx, token)
	if err != nil {
		return nil, unauthorized("invalid token signature")
	}

	var claims map[string]json.RawMessage
	if err := idToken.Claims(&claims); err != nil {
		return nil, unauthorized("malformed token claims")
	}
	// Spec: AUTHN-007
	if idToken.Expiry.IsZero() {
		return nil, unauthorized("token has no expiry (exp)")
	}
	if now.After(idToken.Expiry.Add(clockSkew)) {
		return nil, unauthorized("token expired")
	}
	// Spec: AUTHN-008
	if raw, ok := claims["nbf"]; ok {
		nbf, ok := numericDate(raw)
		if !ok {
			return nil, unauthorized("malformed token claim \"nbf\"")
		}
		if nbf.After(now.Add(clockSkew)) {
			return nil, unauthorized("token not valid yet (nbf)")
		}
	}

	id, err := p.identity(claims)
	if err != nil {
		return nil, err
	}
	id.Expiry = idToken.Expiry
	return id, nil
}

// identity maps verified claims to a Kubernetes username and groups.
func (p *provider) identity(claims map[string]json.RawMessage) (*Identity, error) {
	// Spec: AUTHN-010, AUTHN-011
	var username string
	if raw, ok := claims[p.usernameClaim]; !ok || json.Unmarshal(raw, &username) != nil || username == "" {
		return nil, unauthorized("token claim %q is missing, empty or not a string", p.usernameClaim)
	}
	// Spec: AUTHN-012
	if p.usernameClaim == "email" {
		var verified bool
		if raw, ok := claims["email_verified"]; !ok || json.Unmarshal(raw, &verified) != nil || !verified {
			return nil, unauthorized("token email is not verified (email_verified)")
		}
	}
	// Spec: AUTHN-017
	if p.hostedDomains != nil {
		var hd string
		if raw, ok := claims["hd"]; !ok || json.Unmarshal(raw, &hd) != nil || !p.hostedDomains[strings.ToLower(hd)] {
			return nil, unauthorized("token hosted domain (hd) is not allowed")
		}
	}
	// Spec: AUTHN-013, AUTHN-014, AUTHN-015
	groups, err := stringOrList(claims[p.groupsClaim])
	if err != nil {
		return nil, unauthorized("token claim %q is neither a string nor a list of strings", p.groupsClaim)
	}

	id := &Identity{IdP: p.name, Username: p.usernamePrefix + username}
	for _, g := range groups {
		id.Groups = append(id.Groups, p.groupsPrefix+g)
	}
	// Spec: AUTHN-016
	// Decision: checked after prefixing, so that an empty prefix still never
	// lets a token claim a name reserved by Kubernetes, such as system:masters.
	if strings.HasPrefix(id.Username, reservedPrefix) {
		return nil, unauthorized("Kubernetes username starts with %q", reservedPrefix)
	}
	for _, g := range id.Groups {
		if strings.HasPrefix(g, reservedPrefix) {
			return nil, unauthorized("Kubernetes group starts with %q", reservedPrefix)
		}
	}
	return id, nil
}

// stringOrList decodes a claim that holds a string or a list of strings.
// A missing claim gives no value.
// Decision: a JSON null counts as a missing claim, as for any other optional
// claim.
func stringOrList(raw json.RawMessage) ([]string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var one string
	if err := json.Unmarshal(raw, &one); err == nil {
		return []string{one}, nil
	}
	var list []string
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, err
	}
	return list, nil
}

// bearerToken extracts the token of a "Bearer <token>" header value.
func bearerToken(h string) (string, bool) {
	scheme, token, ok := strings.Cut(h, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	token = strings.TrimSpace(token)
	if token == "" || strings.ContainsAny(token, " \t") {
		return "", false
	}
	return token, true
}

type jwtHeader struct {
	Alg string `json:"alg"`
}

type unverifiedClaims struct {
	Issuer   string   `json:"iss"`
	Audience audience `json:"aud"`
}

// audience decodes the aud claim, a string or a list of strings.
type audience []string

func (a *audience) UnmarshalJSON(b []byte) error {
	list, err := stringOrList(b)
	*a = list
	return err
}

// peek decodes the header and the claims of a compact JWS without verifying
// it.
func peek(token string) (jwtHeader, unverifiedClaims, error) {
	var h jwtHeader
	var c unverifiedClaims
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return h, c, fmt.Errorf("a JWT has 3 parts, got %d", len(parts))
	}
	if err := decodeSegment(parts[0], &h); err != nil {
		return h, c, err
	}
	err := decodeSegment(parts[1], &c)
	return h, c, err
}

func decodeSegment(seg string, v any) error {
	b, err := base64.RawURLEncoding.DecodeString(seg)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// numericDate decodes a JWT NumericDate (seconds since the epoch, possibly
// fractional).
func numericDate(raw json.RawMessage) (time.Time, bool) {
	var f float64
	if err := json.Unmarshal(raw, &f); err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return time.Time{}, false
	}
	sec, frac := math.Modf(f)
	return time.Unix(int64(sec), int64(frac*1e9)), true
}
