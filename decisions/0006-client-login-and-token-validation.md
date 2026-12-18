# ADR-0006: Client login with kubelogin, token validation with go-oidc

- **Status:** accepted
- **Date:** 2026-12-18
- **Specs:** `specs/authn-oidc.md`

## Context

Users must log in with Keycloak or Google, and Bosun must validate their
identity on every request, within the latency budget (PERF-001). Logging in
through a browser needs a client, and a login flow on the server side needs
sessions and client secrets.

## Decision

- Clients log in with a kubectl `exec` credential plugin, kubelogin
  (`kubectl oidc-login`). It runs the browser login with PKCE, refreshes the
  token and gives kubectl an ID token. Bosun has no login endpoint, no session
  and no client secret.
- Bosun validates ID tokens itself with `github.com/coreos/go-oidc/v3` (also
  used by the Kubernetes API server), which uses `github.com/go-jose/go-jose/v4`.
- Bosun provides its own key set and time checks around go-oidc:
  - go-oidc refetches the signing keys on every unknown `kid`, without a rate
    limit. Bosun limits it to once every 10 s per IdP (AUTHN-021), so that
    forged tokens cannot flood the IdP.
  - go-oidc checks `exp` with no clock skew and `nbf` with 5 minutes. Bosun
    checks both with 30 s and an injected clock (AUTHN-007, AUTHN-008).
- Validated tokens are cached until `exp`, in a bounded LRU (AUTHN-024,
  AUTHN-025).

## Consequences

- Good: Bosun stays stateless and holds no IdP secret.
- Good: one mature validation path for Keycloak, Google and any OIDC provider.
- Good: measured cost of go-oidc, go-jose and golang.org/x/oauth2: +0.7 MB
  on the stripped amd64 binary.
- Bad / cost: every user installs kubelogin.

## Alternatives considered

- **A Bosun CLI or a browser flow served by Bosun** — more code and secrets to
  protect; possible later if kubelogin is not enough.
- **JWT validation written on go-jose alone** — fewer dependencies, but more
  security-critical code of our own.
