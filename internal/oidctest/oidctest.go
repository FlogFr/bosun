// Package oidctest provides a fake OIDC identity provider for tests: an HTTPS
// server with a discovery document and a key set, and helpers to sign ID
// tokens. It never contacts a real IdP, so tests need no network.
package oidctest

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"

	"github.com/FlogFr/bosun/internal/config"
)

// ClientID is the audience of the tokens that Claims returns.
const ClientID = "kubernetes"

type signingKey struct {
	kid string
	alg jose.SignatureAlgorithm
	key crypto.Signer
}

// IdP is a fake identity provider.
type IdP struct {
	srv *httptest.Server
	// Issuer is the issuer URL, the base URL of the server.
	Issuer string

	mu              sync.Mutex
	keys            []signingKey
	current         int
	discoveryIssuer string
	failing         bool
	jwksRequests    int
}

// New starts a fake IdP with one RS256 signing key. It stops at the end of
// the test.
func New(t testing.TB) *IdP {
	t.Helper()
	i := &IdP{}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", i.serveDiscovery)
	mux.HandleFunc("/keys", i.serveKeys)
	i.srv = httptest.NewUnstartedServer(mux)
	// Decision: silence handshake errors, which tests about untrusted
	// certificates cause on purpose.
	i.srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	i.srv.StartTLS()
	t.Cleanup(i.srv.Close)
	i.Issuer = i.srv.URL
	i.AddKey(t, jose.RS256)
	return i
}

func (i *IdP) serveDiscovery(w http.ResponseWriter, _ *http.Request) {
	i.mu.Lock()
	issuer := i.Issuer
	if i.discoveryIssuer != "" {
		issuer = i.discoveryIssuer
	}
	failing := i.failing
	i.mu.Unlock()
	if failing {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, map[string]any{"issuer": issuer, "jwks_uri": i.srv.URL + "/keys"})
}

func (i *IdP) serveKeys(w http.ResponseWriter, _ *http.Request) {
	i.mu.Lock()
	i.jwksRequests++
	failing := i.failing
	set := jose.JSONWebKeySet{}
	for _, k := range i.keys {
		set.Keys = append(set.Keys, jose.JSONWebKey{Key: k.key.Public(), KeyID: k.kid, Algorithm: string(k.alg), Use: "sig"})
	}
	i.mu.Unlock()
	if failing {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, set)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// AddKey publishes a new signing key, which becomes the one Sign uses, and
// returns its key ID. alg is RS256 or ES256.
func (i *IdP) AddKey(t testing.TB, alg jose.SignatureAlgorithm) string {
	t.Helper()
	key := newKey(t, alg)
	i.mu.Lock()
	defer i.mu.Unlock()
	kid := fmt.Sprintf("key-%d", len(i.keys)+1)
	i.keys = append(i.keys, signingKey{kid: kid, alg: alg, key: key})
	i.current = len(i.keys) - 1
	return kid
}

// Sign returns a compact JWS of claims, signed with the current key.
func (i *IdP) Sign(t testing.TB, claims map[string]any) string {
	t.Helper()
	i.mu.Lock()
	k := i.keys[i.current]
	i.mu.Unlock()
	return sign(t, k, claims)
}

// SignUnpublished signs claims with a key that the IdP does not publish,
// under the given key ID, as a forger would.
func (i *IdP) SignUnpublished(t testing.TB, kid string, claims map[string]any) string {
	t.Helper()
	return sign(t, signingKey{kid: kid, alg: jose.RS256, key: newKey(t, jose.RS256)}, claims)
}

// SignHMAC signs claims with HS256 and a shared secret.
func SignHMAC(t testing.TB, secret []byte, claims map[string]any) string {
	t.Helper()
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.HS256, Key: secret}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return serialize(t, signer, claims)
}

func sign(t testing.TB, k signingKey, claims map[string]any) string {
	t.Helper()
	signer, err := jose.NewSigner(
		jose.SigningKey{Algorithm: k.alg, Key: jose.JSONWebKey{Key: k.key, KeyID: k.kid}},
		(&jose.SignerOptions{}).WithType("JWT"))
	if err != nil {
		t.Fatal(err)
	}
	return serialize(t, signer, claims)
}

func serialize(t testing.TB, signer jose.Signer, claims map[string]any) string {
	t.Helper()
	payload, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	obj, err := signer.Sign(payload)
	if err != nil {
		t.Fatal(err)
	}
	s, err := obj.CompactSerialize()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// Claims returns the claims of a valid token for alice, member of admins,
// issued at now and valid for one hour.
func (i *IdP) Claims(now time.Time) map[string]any {
	return map[string]any{
		"iss":            i.Issuer,
		"aud":            ClientID,
		"sub":            "8d2c6f1e-alice",
		"email":          "alice@example.com",
		"email_verified": true,
		"groups":         []string{"admins"},
		"iat":            now.Unix(),
		"exp":            now.Add(time.Hour).Unix(),
	}
}

// SetDiscoveryIssuer makes the discovery document announce another issuer.
func (i *IdP) SetDiscoveryIssuer(issuer string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.discoveryIssuer = issuer
}

// SetFailing makes the discovery document and the key set answer 503.
func (i *IdP) SetFailing(failing bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.failing = failing
}

// KeyRequests returns how many times the key set was fetched.
func (i *IdP) KeyRequests() int {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.jwksRequests
}

// CAFile writes the IdP's TLS certificate to a PEM file and returns its path.
func (i *IdP) CAFile(t testing.TB) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "idp-ca.crt")
	data := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: i.srv.Certificate().Raw})
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// Config returns an identity provider configuration for this IdP, with
// every default applied, as config.Parse would.
func (i *IdP) Config(t testing.TB, name string) config.IdentityProvider {
	t.Helper()
	prefix := name + ":"
	return config.IdentityProvider{
		Name:              name,
		IssuerURL:         i.Issuer,
		ClientID:          ClientID,
		CAFile:            i.CAFile(t),
		SigningAlgorithms: []string{"RS256"},
		UsernameClaim:     "email",
		UsernamePrefix:    &prefix,
		GroupsClaim:       "groups",
		GroupsPrefix:      &prefix,
	}
}

func newKey(t testing.TB, alg jose.SignatureAlgorithm) crypto.Signer {
	t.Helper()
	var key crypto.Signer
	var err error
	switch alg {
	case jose.RS256:
		key, err = rsa.GenerateKey(rand.Reader, 2048)
	case jose.ES256:
		key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	default:
		t.Fatalf("oidctest: unsupported algorithm %s", alg)
	}
	if err != nil {
		t.Fatal(err)
	}
	return key
}
