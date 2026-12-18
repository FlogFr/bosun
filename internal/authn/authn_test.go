package authn

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"

	"github.com/FlogFr/bosun/internal/config"
	"github.com/FlogFr/bosun/internal/oidctest"
)

// clock is a manual clock for tests.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func newClock() *clock { return &clock{t: time.Unix(1_800_000_000, 0)} }

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// newLoaded returns an Authenticator whose IdPs are loaded synchronously.
func newLoaded(t *testing.T, clk *clock, idps ...config.IdentityProvider) *Authenticator {
	t.Helper()
	a, err := New(idps, Options{Now: clk.Now})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range a.providers {
		if err := p.sync(context.Background()); err != nil {
			t.Fatalf("load %s: %v", p.name, err)
		}
	}
	return a
}

func bearer(token string) string { return "Bearer " + token }

// wantError checks that err is an *Error with the given code and reason.
func wantError(t *testing.T, err error, code int, reason string) {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) {
		t.Fatalf("err = %v, want *authn.Error", err)
	}
	if e.Code != code || !strings.Contains(e.Reason, reason) {
		t.Fatalf("error = %d %q, want %d containing %q", e.Code, e.Reason, code, reason)
	}
}

// Verifies: AUTHN-001
func TestAuthenticate_MissingBearerToken(t *testing.T) {
	clk := newClock()
	idp := oidctest.New(t)
	a := newLoaded(t, clk, idp.Config(t, "keycloak"))
	for _, h := range []string{"", "Bearer", "Bearer ", "Basic dXNlcjpwYXNz", "Token abc", "Bearer a b"} {
		_, err := a.Authenticate(context.Background(), h)
		wantError(t, err, http.StatusUnauthorized, "missing bearer token")
	}
}

// Verifies: AUTHN-010, AUTHN-013
func TestAuthenticate_ValidToken(t *testing.T) {
	clk := newClock()
	idp := oidctest.New(t)
	a := newLoaded(t, clk, idp.Config(t, "keycloak"))

	id, err := a.Authenticate(context.Background(), bearer(idp.Sign(t, idp.Claims(clk.Now()))))
	if err != nil {
		t.Fatal(err)
	}
	if id.IdP != "keycloak" || id.Username != "keycloak:alice@example.com" {
		t.Errorf("identity = %s %q", id.IdP, id.Username)
	}
	if len(id.Groups) != 1 || id.Groups[0] != "keycloak:admins" {
		t.Errorf("groups = %v, want [keycloak:admins]", id.Groups)
	}
	if !id.Expiry.Equal(clk.Now().Add(time.Hour)) {
		t.Errorf("expiry = %v", id.Expiry)
	}
}

// Verifies: AUTHN-010, AUTHN-013
func TestAuthenticate_CustomClaimsAndPrefixes(t *testing.T) {
	clk := newClock()
	idp := oidctest.New(t)
	c := idp.Config(t, "keycloak")
	empty, kc := "", "kc-"
	c.UsernameClaim, c.UsernamePrefix = "preferred_username", &empty
	c.GroupsClaim, c.GroupsPrefix = "roles", &kc
	a := newLoaded(t, clk, c)

	claims := idp.Claims(clk.Now())
	claims["preferred_username"] = "alice"
	claims["roles"] = []string{"dev", "ops"}
	id, err := a.Authenticate(context.Background(), bearer(idp.Sign(t, claims)))
	if err != nil {
		t.Fatal(err)
	}
	if id.Username != "alice" || strings.Join(id.Groups, ",") != "kc-dev,kc-ops" {
		t.Errorf("identity = %q %v, want alice [kc-dev kc-ops]", id.Username, id.Groups)
	}
}

// Verifies: AUTHN-002, AUTHN-004, AUTHN-005, AUTHN-006, AUTHN-007, AUTHN-008, AUTHN-009, AUTHN-011, AUTHN-012, AUTHN-014, AUTHN-015, AUTHN-016, AUTHN-017
func TestAuthenticate_Claims(t *testing.T) {
	clk := newClock()
	idp := oidctest.New(t)
	google := oidctest.New(t)
	gc := google.Config(t, "google")
	gc.HostedDomains = []string{"example.com"}
	noPrefix := idp.Config(t, "raw")
	noPrefixIdP := oidctest.New(t)
	noPrefix.IssuerURL = noPrefixIdP.Issuer
	noPrefix.CAFile = noPrefixIdP.CAFile(t)
	empty := ""
	noPrefix.UsernamePrefix, noPrefix.GroupsPrefix = &empty, &empty
	a := newLoaded(t, clk, idp.Config(t, "keycloak"), gc, noPrefix)
	now := clk.Now()

	type mutate func(c map[string]any)
	tests := []struct {
		name     string
		idp      *oidctest.IdP
		token    func(t *testing.T, c map[string]any) string
		mutate   mutate
		reason   string // empty: accepted
		username string
		groups   string
	}{
		{name: "unknown issuer", mutate: func(c map[string]any) { c["iss"] = "https://evil.example.com" },
			reason: `token issuer "https://evil.example.com" is not trusted`},
		{name: "token of another idp with this issuer", idp: google, mutate: func(c map[string]any) { c["iss"] = idp.Issuer },
			reason: "invalid token signature"},
		{name: "forged signature, known kid",
			token:  func(t *testing.T, c map[string]any) string { return idp.SignUnpublished(t, "key-1", c) },
			reason: "invalid token signature"},
		{name: "tampered payload", token: func(t *testing.T, c map[string]any) string {
			parts := strings.Split(idp.Sign(t, c), ".")
			other := strings.Split(idp.Sign(t, map[string]any{"iss": idp.Issuer, "aud": oidctest.ClientID, "email": "mallory@example.com", "email_verified": true, "exp": now.Add(time.Hour).Unix()}), ".")
			return parts[0] + "." + other[1] + "." + parts[2]
		}, reason: "invalid token signature"},
		{name: "hmac algorithm", token: func(t *testing.T, c map[string]any) string {
			return oidctest.SignHMAC(t, []byte("kubernetes-client-secret-of-32-bytes"), c)
		}, reason: `token signing algorithm "HS256" is not allowed`},
		{name: "malformed token", token: func(*testing.T, map[string]any) string { return "not.a.jwt" },
			reason: "malformed token"},
		{name: "wrong audience", mutate: func(c map[string]any) { c["aud"] = "other-client" },
			reason: "token audience does not include the client ID"},
		{name: "audience list", mutate: func(c map[string]any) { c["aud"] = []string{"other", oidctest.ClientID} },
			username: "keycloak:alice@example.com", groups: "keycloak:admins"},
		{name: "no exp", mutate: func(c map[string]any) { delete(c, "exp") }, reason: "token has no expiry"},
		{name: "expired beyond skew", mutate: func(c map[string]any) { c["exp"] = now.Add(-31 * time.Second).Unix() },
			reason: "token expired"},
		{name: "expired within skew", mutate: func(c map[string]any) { c["exp"] = now.Add(-29 * time.Second).Unix() },
			username: "keycloak:alice@example.com", groups: "keycloak:admins"},
		{name: "nbf beyond skew", mutate: func(c map[string]any) { c["nbf"] = now.Add(31 * time.Second).Unix() },
			reason: "token not valid yet"},
		{name: "nbf within skew", mutate: func(c map[string]any) { c["nbf"] = now.Add(29 * time.Second).Unix() },
			username: "keycloak:alice@example.com", groups: "keycloak:admins"},
		{name: "no username claim", mutate: func(c map[string]any) { delete(c, "email") },
			reason: `token claim "email" is missing, empty or not a string`},
		{name: "empty username", mutate: func(c map[string]any) { c["email"] = "" }, reason: `token claim "email" is missing`},
		{name: "username not a string", mutate: func(c map[string]any) { c["email"] = 42 }, reason: `token claim "email" is missing`},
		{name: "email not verified", mutate: func(c map[string]any) { c["email_verified"] = false },
			reason: "token email is not verified"},
		{name: "email_verified missing", mutate: func(c map[string]any) { delete(c, "email_verified") },
			reason: "token email is not verified"},
		{name: "email_verified as string", mutate: func(c map[string]any) { c["email_verified"] = "true" },
			reason: "token email is not verified"},
		{name: "no groups claim", mutate: func(c map[string]any) { delete(c, "groups") },
			username: "keycloak:alice@example.com", groups: ""},
		{name: "null groups claim", mutate: func(c map[string]any) { c["groups"] = nil },
			username: "keycloak:alice@example.com", groups: ""},
		{name: "groups as a string", mutate: func(c map[string]any) { c["groups"] = "dev" },
			username: "keycloak:alice@example.com", groups: "keycloak:dev"},
		{name: "groups not strings", mutate: func(c map[string]any) { c["groups"] = []int{1, 2} },
			reason: `token claim "groups" is neither a string nor a list of strings`},
		{name: "system username without prefix", idp: noPrefixIdP, mutate: func(c map[string]any) { c["email"] = "system:admin" },
			reason: `Kubernetes username starts with "system:"`},
		{name: "system group without prefix", idp: noPrefixIdP, mutate: func(c map[string]any) { c["groups"] = []string{"system:masters"} },
			reason: `Kubernetes group starts with "system:"`},
		{name: "system group with prefix is harmless", mutate: func(c map[string]any) { c["groups"] = []string{"system:masters"} },
			username: "keycloak:alice@example.com", groups: "keycloak:system:masters"},
		{name: "google allowed domain", idp: google, mutate: func(c map[string]any) { c["hd"] = "example.com"; delete(c, "groups") },
			username: "google:alice@example.com"},
		{name: "google other domain", idp: google, mutate: func(c map[string]any) { c["hd"] = "evil.com" },
			reason: "token hosted domain (hd) is not allowed"},
		{name: "google personal account", idp: google, mutate: func(c map[string]any) { delete(c, "hd") },
			reason: "token hosted domain (hd) is not allowed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			issuer := idp
			if tt.idp != nil {
				issuer = tt.idp
			}
			claims := issuer.Claims(now)
			if tt.mutate != nil {
				tt.mutate(claims)
			}
			token := ""
			if tt.token != nil {
				token = tt.token(t, claims)
			} else {
				token = issuer.Sign(t, claims)
			}
			id, err := a.Authenticate(context.Background(), bearer(token))
			if tt.reason != "" {
				wantError(t, err, http.StatusUnauthorized, tt.reason)
				// AUTHN-009: the reason never contains the token.
				if strings.Contains(err.Error(), token) {
					t.Errorf("reason %q contains the token", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Authenticate: %v", err)
			}
			if id.Username != tt.username || strings.Join(id.Groups, ",") != tt.groups {
				t.Errorf("identity = %q %v, want %q [%s]", id.Username, id.Groups, tt.username, tt.groups)
			}
		})
	}
}

// Verifies: AUTHN-005
func TestAuthenticate_AlgorithmNotInIdPList(t *testing.T) {
	clk := newClock()
	idp := oidctest.New(t)
	a := newLoaded(t, clk, idp.Config(t, "keycloak")) // RS256 only
	idp.AddKey(t, jose.ES256)
	_, err := a.Authenticate(context.Background(), bearer(idp.Sign(t, idp.Claims(clk.Now()))))
	wantError(t, err, http.StatusUnauthorized, `token signing algorithm "ES256" is not allowed`)

	// The same token is accepted where the IdP allows ES256.
	c := idp.Config(t, "keycloak")
	c.SigningAlgorithms = []string{"RS256", "ES256"}
	b := newLoaded(t, clk, c)
	if _, err := b.Authenticate(context.Background(), bearer(idp.Sign(t, idp.Claims(clk.Now())))); err != nil {
		t.Fatalf("ES256 allowed: %v", err)
	}
}

// Verifies: AUTHN-003
func TestAuthenticate_GoogleIssuerWithoutScheme(t *testing.T) {
	clk := newClock()
	idp := oidctest.New(t)
	c := idp.Config(t, "google")
	c.IssuerURL = config.GoogleIssuerURL
	c.HostedDomains = []string{"example.com"}
	a, err := New([]config.IdentityProvider{c}, Options{Now: clk.Now})
	if err != nil {
		t.Fatal(err)
	}
	// The real Google cannot be reached from tests: load the fake IdP's keys.
	ks := a.providers[0].keys
	ks.setURL(idp.Issuer + "/keys")
	if err := ks.fetch(context.Background()); err != nil {
		t.Fatal(err)
	}

	for _, iss := range []string{"https://accounts.google.com", "accounts.google.com"} {
		claims := idp.Claims(clk.Now())
		claims["iss"], claims["hd"] = iss, "example.com"
		id, err := a.Authenticate(context.Background(), bearer(idp.Sign(t, claims)))
		if err != nil {
			t.Fatalf("iss %q: %v", iss, err)
		}
		if id.Username != "google:alice@example.com" {
			t.Errorf("iss %q: username = %q", iss, id.Username)
		}
	}
}

// fakeAfter records the delays a background loop asks for and lets the test
// decide when they elapse.
type fakeAfter struct {
	calls chan time.Duration
	fire  chan time.Time
}

func newFakeAfter() *fakeAfter {
	return &fakeAfter{calls: make(chan time.Duration), fire: make(chan time.Time)}
}

func (f *fakeAfter) After(d time.Duration) <-chan time.Time {
	f.calls <- d
	return f.fire
}

// Verifies: AUTHN-018, AUTHN-020, AUTHN-022
func TestProviderRun_RetriesThenRefreshes(t *testing.T) {
	clk := newClock()
	idp := oidctest.New(t)
	idp.SetFailing(true)
	after := newFakeAfter()
	a, err := New([]config.IdentityProvider{idp.Config(t, "keycloak")}, Options{Now: clk.Now, After: after.After})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.Start(ctx)

	// AUTHN-020: while never loaded, retry every 10 s and answer 503.
	if d := <-after.calls; d != 10*time.Second {
		t.Fatalf("retry delay = %v, want 10s", d)
	}
	if a.Ready() {
		t.Fatal("ready before the keys were fetched")
	}
	_, err = a.Authenticate(ctx, bearer(idp.Sign(t, idp.Claims(clk.Now()))))
	wantError(t, err, http.StatusServiceUnavailable, `signing keys of identity provider "keycloak" are not available yet`)

	// AUTHN-018: once the IdP answers, discovery and keys are fetched.
	idp.SetFailing(false)
	after.fire <- clk.Now()
	if d := <-after.calls; d != time.Hour {
		t.Fatalf("refresh delay = %v, want 1h", d)
	}
	if !a.Ready() {
		t.Fatal("not ready after a successful fetch")
	}

	// AUTHN-022: a failed refresh keeps the previous keys.
	idp.SetFailing(true)
	after.fire <- clk.Now()
	if d := <-after.calls; d != time.Hour {
		t.Fatalf("refresh delay after failure = %v, want 1h", d)
	}
	if _, err := a.Authenticate(ctx, bearer(idp.Sign(t, idp.Claims(clk.Now())))); err != nil {
		t.Fatalf("token rejected after a failed refresh: %v", err)
	}
}

// Verifies: AUTHN-019, AUTHN-023
func TestProviderSync_Failures(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, idp *oidctest.IdP, c *config.IdentityProvider)
		want  string
	}{
		{"discovery announces another issuer", func(_ *testing.T, idp *oidctest.IdP, _ *config.IdentityProvider) {
			idp.SetDiscoveryIssuer("https://other.example.com")
		}, `the document's issuer "https://other.example.com" is not the configured issuerURL`},
		{"untrusted certificate", func(_ *testing.T, _ *oidctest.IdP, c *config.IdentityProvider) {
			c.CAFile = ""
		}, "certificate"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			idp := oidctest.New(t)
			c := idp.Config(t, "keycloak")
			tt.setup(t, idp, &c)
			a, err := New([]config.IdentityProvider{c}, Options{})
			if err != nil {
				t.Fatal(err)
			}
			err = a.providers[0].sync(context.Background())
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("sync error = %v, want %q", err, tt.want)
			}
			if a.Ready() {
				t.Error("ready after a failed load")
			}
		})
	}
}

// Verifies: AUTHN-023
func TestGetJSON_RefusesPlainHTTP(t *testing.T) {
	client, err := idpClient("")
	if err != nil {
		t.Fatal(err)
	}
	var v any
	err = getJSON(context.Background(), client, "http://idp.example.com/keys", &v)
	if err == nil || !strings.Contains(err.Error(), "only https URLs are allowed") {
		t.Fatalf("err = %v, want https refusal", err)
	}
}

// Verifies: AUTHN-021
func TestAuthenticate_UnknownKeyRefetchIsRateLimited(t *testing.T) {
	clk := newClock()
	idp := oidctest.New(t)
	a := newLoaded(t, clk, idp.Config(t, "keycloak"))
	// The keys were fetched when the IdP was loaded, at the current time.
	clk.Advance(10 * time.Second)
	start := idp.KeyRequests()

	// A forged token with an unknown kid triggers one fetch…
	_, err := a.Authenticate(context.Background(), bearer(idp.SignUnpublished(t, "random-1", idp.Claims(clk.Now()))))
	wantError(t, err, http.StatusUnauthorized, "invalid token signature")
	if got := idp.KeyRequests() - start; got != 1 {
		t.Fatalf("key fetches = %d, want 1", got)
	}
	// …and right after, no other fetch, even after a key rotation.
	idp.AddKey(t, jose.RS256)
	rotated := idp.Sign(t, idp.Claims(clk.Now()))
	_, err = a.Authenticate(context.Background(), bearer(rotated))
	wantError(t, err, http.StatusUnauthorized, "invalid token signature")
	if got := idp.KeyRequests() - start; got != 1 {
		t.Fatalf("key fetches = %d, want still 1", got)
	}

	// 10 s later, the rotated key is fetched and the token is accepted.
	clk.Advance(10 * time.Second)
	if _, err := a.Authenticate(context.Background(), bearer(rotated)); err != nil {
		t.Fatalf("rotated key: %v", err)
	}
	if got := idp.KeyRequests() - start; got != 2 {
		t.Fatalf("key fetches = %d, want 2", got)
	}
}

// Verifies: AUTHN-024
func TestAuthenticate_CachedUntilExpiry(t *testing.T) {
	clk := newClock()
	idp := oidctest.New(t)
	a := newLoaded(t, clk, idp.Config(t, "keycloak"))
	claims := idp.Claims(clk.Now())
	claims["exp"] = clk.Now().Add(time.Minute).Unix()
	token := bearer(idp.Sign(t, claims))
	if _, err := a.Authenticate(context.Background(), token); err != nil {
		t.Fatal(err)
	}

	// Without its keys, and with the IdP down, Bosun can no longer validate
	// a token: only the cache can accept it.
	ks := a.providers[0].keys
	ks.mu.Lock()
	ks.keys = nil
	ks.mu.Unlock()
	idp.SetFailing(true)
	if _, err := a.Authenticate(context.Background(), token); err != nil {
		t.Fatalf("cached token rejected: %v", err)
	}
	fresh := idp.Claims(clk.Now())
	fresh["sub"] = "other"
	_, err := a.Authenticate(context.Background(), bearer(idp.Sign(t, fresh)))
	wantError(t, err, http.StatusUnauthorized, "invalid token signature")

	// At exp, the cache no longer answers.
	clk.Advance(time.Minute)
	_, err = a.Authenticate(context.Background(), token)
	wantError(t, err, http.StatusUnauthorized, "invalid token signature")
}

// Verifies: AUTHN-025
func TestTokenCache_EvictsLeastRecentlyUsed(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	c := newTokenCache(2)
	id := &Identity{Expiry: now.Add(time.Hour)}
	k1, k2, k3 := [32]byte{1}, [32]byte{2}, [32]byte{3}
	c.add(k1, id)
	c.add(k2, id)
	if c.get(k1, now) == nil { // k1 is now the most recently used
		t.Fatal("k1 missing")
	}
	c.add(k3, id)
	if c.len() != 2 {
		t.Fatalf("len = %d, want 2", c.len())
	}
	if c.get(k2, now) != nil {
		t.Error("k2, the least recently used, was not evicted")
	}
	if c.get(k1, now) == nil || c.get(k3, now) == nil {
		t.Error("k1 or k3 was evicted")
	}
}

// Verifies: AUTHN-025
func TestAuthenticate_CacheIsBounded(t *testing.T) {
	clk := newClock()
	idp := oidctest.New(t)
	a, err := New([]config.IdentityProvider{idp.Config(t, "keycloak")}, Options{Now: clk.Now, CacheSize: 3})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.providers[0].sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		claims := idp.Claims(clk.Now())
		claims["sub"] = fmt.Sprint("user-", i)
		if _, err := a.Authenticate(context.Background(), bearer(idp.Sign(t, claims))); err != nil {
			t.Fatal(err)
		}
	}
	if n := a.cache.len(); n != 3 {
		t.Fatalf("cache holds %d tokens, want 3", n)
	}
}

func TestNumericDate(t *testing.T) {
	got, ok := numericDate([]byte("1800000000.5"))
	if !ok || !got.Equal(time.Unix(1_800_000_000, 500_000_000)) {
		t.Errorf("numericDate = %v, %v", got, ok)
	}
	if _, ok := numericDate([]byte(`"soon"`)); ok {
		t.Error("a string must not decode")
	}
}

// Verifies: LOG-008
func TestProviderRun_LogsFetchErrors(t *testing.T) {
	idp := oidctest.New(t)
	idp.SetFailing(true)
	var logs strings.Builder
	var mu sync.Mutex
	logger := slog.New(slog.NewJSONHandler(writerFunc(func(p []byte) (int, error) {
		mu.Lock()
		defer mu.Unlock()
		return logs.Write(p)
	}), nil))
	after := newFakeAfter()
	a, err := New([]config.IdentityProvider{idp.Config(t, "keycloak")}, Options{After: after.After, Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.Start(ctx)
	<-after.calls // the first attempt failed and was logged

	mu.Lock()
	defer mu.Unlock()
	for _, want := range []string{`"level":"ERROR"`, `"idp":"keycloak"`, `"error":"discovery: GET `, "503 Service Unavailable"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("log %s lacks %s", logs.String(), want)
		}
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

func benchmarkSetup(b *testing.B) (*Authenticator, *oidctest.IdP, *clock) {
	b.Helper()
	clk := newClock()
	idp := oidctest.New(b)
	a, err := New([]config.IdentityProvider{idp.Config(b, "keycloak")}, Options{Now: clk.Now})
	if err != nil {
		b.Fatal(err)
	}
	if err := a.providers[0].sync(context.Background()); err != nil {
		b.Fatal(err)
	}
	return a, idp, clk
}

// BenchmarkAuthenticate_Cached measures the request-path cost of a token
// already validated: the common case (PERF-001).
func BenchmarkAuthenticate_Cached(b *testing.B) {
	a, idp, clk := benchmarkSetup(b)
	h := bearer(idp.Sign(b, idp.Claims(clk.Now())))
	if _, err := a.Authenticate(context.Background(), h); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := a.Authenticate(context.Background(), h); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkAuthenticate_Uncached measures a full validation (RS256
// signature, claims): the first request of each token.
func BenchmarkAuthenticate_Uncached(b *testing.B) {
	a, idp, clk := benchmarkSetup(b)
	h := bearer(idp.Sign(b, idp.Claims(clk.Now())))
	b.ReportAllocs()
	for b.Loop() {
		a.cache = newTokenCache(DefaultCacheSize)
		if _, err := a.Authenticate(context.Background(), h); err != nil {
			b.Fatal(err)
		}
	}
}
