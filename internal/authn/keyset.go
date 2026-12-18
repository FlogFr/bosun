package authn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/go-jose/go-jose/v4"
)

const (
	// kidRefetchInterval bounds how often an unknown key ID triggers a fetch.
	kidRefetchInterval = 10 * time.Second
	// maxDocumentBytes bounds discovery documents and key sets read from an
	// IdP. Real ones are a few KiB.
	maxDocumentBytes = 1 << 20
)

// errNoMatchingKey means that no known signing key verifies the token.
var errNoMatchingKey = errors.New("no signing key verifies the token")

// keySet holds the signing keys of one IdP. It implements oidc.KeySet.
//
// Decision: ADR-0006 — our own key set instead of oidc.RemoteKeySet, which
// refetches on every unknown kid without a rate limit: forged tokens with
// random kids would make Bosun flood the IdP.
type keySet struct {
	client *http.Client
	algs   []jose.SignatureAlgorithm
	now    func() time.Time

	mu      sync.RWMutex
	jwksURL string
	keys    []jose.JSONWebKey
	loaded  bool

	// fetchMu serializes fetches; lastFetch is guarded by it.
	fetchMu   sync.Mutex
	lastFetch time.Time
}

func (k *keySet) setURL(u string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.jwksURL = u
}

func (k *keySet) isLoaded() bool {
	k.mu.RLock()
	defer k.mu.RUnlock()
	return k.loaded
}

func (k *keySet) current() []jose.JSONWebKey {
	k.mu.RLock()
	defer k.mu.RUnlock()
	return k.keys
}

// fetch downloads the key set. On failure the previous keys stay in use.
//
// Spec: AUTHN-018, AUTHN-022
func (k *keySet) fetch(ctx context.Context) error {
	k.fetchMu.Lock()
	defer k.fetchMu.Unlock()
	return k.fetchLocked(ctx)
}

func (k *keySet) fetchLocked(ctx context.Context) error {
	k.lastFetch = k.now()
	k.mu.RLock()
	u := k.jwksURL
	k.mu.RUnlock()
	if u == "" {
		return errors.New("signing keys URL unknown: discovery has not succeeded")
	}
	var raw struct {
		Keys []json.RawMessage `json:"keys"`
	}
	if err := getJSON(ctx, k.client, u, &raw); err != nil {
		return fmt.Errorf("fetch signing keys: %w", err)
	}
	keys, err := k.usableKeys(raw.Keys)
	if err != nil {
		return fmt.Errorf("fetch signing keys: %w", err)
	}
	if len(keys) == 0 {
		return errors.New("fetch signing keys: no signing key for the allowed algorithms")
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	k.keys = keys
	k.loaded = true
	return nil
}

// usableKeys decodes the signing keys that can verify an allowed algorithm.
//
// Decision: skip, rather than fail on, keys Bosun cannot use (encryption
// keys, other algorithms, key types go-jose does not know), as RFC 7517
// §5 asks. Keycloak, for example, publishes an RSA-OAEP encryption key next
// to its signing keys.
func (k *keySet) usableKeys(raws []json.RawMessage) ([]jose.JSONWebKey, error) {
	var keys []jose.JSONWebKey
	for _, raw := range raws {
		var meta struct {
			Alg string `json:"alg"`
			Use string `json:"use"`
		}
		if err := json.Unmarshal(raw, &meta); err != nil {
			return nil, err
		}
		if meta.Use != "" && meta.Use != "sig" {
			continue
		}
		if meta.Alg != "" && !slices.Contains(k.algs, jose.SignatureAlgorithm(meta.Alg)) {
			continue
		}
		var key jose.JSONWebKey
		if err := json.Unmarshal(raw, &key); err != nil {
			if errors.Is(err, jose.ErrUnsupportedKeyType) {
				continue
			}
			return nil, err
		}
		// Decision: keep only the public part; a symmetric key has none and
		// is skipped, so an HMAC key can never verify a token.
		pub := key.Public()
		if !pub.Valid() {
			continue
		}
		keys = append(keys, pub)
	}
	return keys, nil
}

// refetchForUnknownKey fetches the keys unless a fetch happened less than
// kidRefetchInterval ago. It reports whether the keys were fetched.
//
// Spec: AUTHN-021
// Decision: this is the one blocking call to the IdP on the request path. It
// is needed to accept tokens right after a key rotation, and it is rate
// limited per IdP.
func (k *keySet) refetchForUnknownKey(ctx context.Context) bool {
	k.fetchMu.Lock()
	defer k.fetchMu.Unlock()
	if k.now().Sub(k.lastFetch) < kidRefetchInterval {
		return false
	}
	return k.fetchLocked(ctx) == nil
}

// VerifySignature implements oidc.KeySet.
//
// Spec: AUTHN-004
func (k *keySet) VerifySignature(ctx context.Context, raw string) ([]byte, error) {
	jws, err := jose.ParseSignedCompact(raw, k.algs)
	if err != nil {
		return nil, fmt.Errorf("malformed token: %w", err)
	}
	kid := jws.Signatures[0].Header.KeyID
	payload, known, err := verifyWith(jws, kid, k.current())
	if err == nil {
		return payload, nil
	}
	// Decision: refetch only when the kid is unknown. A known kid with a bad
	// signature is a forged token, and refetching would not help.
	if known || !k.refetchForUnknownKey(ctx) {
		return nil, err
	}
	payload, _, err = verifyWith(jws, kid, k.current())
	return payload, err
}

// verifyWith tries every key that matches kid (every key if kid is empty).
// known reports whether some key had that kid.
func verifyWith(jws *jose.JSONWebSignature, kid string, keys []jose.JSONWebKey) (payload []byte, known bool, err error) {
	for i := range keys {
		if kid != "" && keys[i].KeyID != kid {
			continue
		}
		known = kid != ""
		if payload, err := jws.Verify(&keys[i]); err == nil {
			return payload, known, nil
		}
	}
	return nil, known, errNoMatchingKey
}

// getJSON fetches an HTTPS URL and decodes its JSON body into v.
//
// Spec: AUTHN-023
func getJSON(ctx context.Context, client *http.Client, u string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	if req.URL.Scheme != "https" {
		return fmt.Errorf("refusing %q: only https URLs are allowed", u)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %s", u, resp.Status)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxDocumentBytes)).Decode(v); err != nil {
		return fmt.Errorf("GET %s: decode: %w", u, err)
	}
	return nil
}
