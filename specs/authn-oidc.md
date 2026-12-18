---
prefix: AUTHN
title: Authentication with OIDC
status: active
---

# Authentication with OIDC

**Goal:** Only users authenticated by a trusted identity provider (Keycloak,
Google or any standard OIDC provider) reach the upstream, under an identity
that Kubernetes RBAC can use.

## Scope

- In: validation of ID tokens sent as bearer tokens, from several IdPs at
  once; mapping of claims to the Kubernetes username and Kubernetes groups;
  retrieval and caching of signing keys.
- Out:
  - The login flow. Clients get their ID token from the IdP themselves, with a
    kubectl `exec` credential plugin such as kubelogin (ADR-0006). Bosun has no
    login endpoint, no session and no client secret.
  - Google groups. Google ID tokens have no `groups` claim, so Google users get
    no Kubernetes groups. Fetching groups from the Google Workspace Directory
    API is a future feature. Federating Google in Keycloak gives Google users
    Keycloak groups today.
  - Opaque access tokens, the userinfo endpoint, token revocation, distributed
    claims, bearer tokens sent in a WebSocket subprotocol.

## Requirements

### Token validation

- **AUTHN-001** If a request has no `Authorization: Bearer` header, then Bosun shall reject it with `401 Unauthorized`.
- **AUTHN-002** If the token's `iss` claim matches the `issuerURL` of no IdP in `identityProviders`, then Bosun shall reject the request with `401 Unauthorized`.
- **AUTHN-003** Where an IdP's `issuerURL` is `https://accounts.google.com`, Bosun shall also accept tokens whose `iss` claim is `accounts.google.com`.
- **AUTHN-004** If the token's signature does not verify with a signing key of its IdP, then Bosun shall reject the request with `401 Unauthorized`.
- **AUTHN-005** If the token is signed with an algorithm that is not in its IdP's `signingAlgorithms` (default `[RS256]`), then Bosun shall reject the request with `401 Unauthorized`.
- **AUTHN-006** If the token's `aud` claim does not contain its IdP's `clientID`, then Bosun shall reject the request with `401 Unauthorized`.
- **AUTHN-007** If the token has no `exp` claim, or its `exp` is more than `30 s` in the past, then Bosun shall reject the request with `401 Unauthorized`.
- **AUTHN-008** If the token's `nbf` claim is more than `30 s` in the future, then Bosun shall reject the request with `401 Unauthorized`.
- **AUTHN-009** When Bosun rejects a token, Bosun shall state the reason in the response message (for example `token expired`), without the token itself.

### Identity mapping

- **AUTHN-010** Bosun shall set the Kubernetes username to the claim named by the IdP's `usernameClaim` (default `email`), prefixed with its `usernamePrefix` (default: the IdP `name` followed by `:`).
- **AUTHN-011** If the username claim is missing, empty or not a string, then Bosun shall reject the request with `401 Unauthorized`.
- **AUTHN-012** Where an IdP's `usernameClaim` is `email`, if the token's `email_verified` claim is not `true`, then Bosun shall reject the request with `401 Unauthorized`.
- **AUTHN-013** Bosun shall set the Kubernetes groups to the values of the claim named by the IdP's `groupsClaim` (default `groups`), each prefixed with its `groupsPrefix` (default: the IdP `name` followed by `:`).
- **AUTHN-014** When a token has no groups claim, Bosun shall authenticate the user with no Kubernetes group.
- **AUTHN-015** If the groups claim is neither a string nor a list of strings, then Bosun shall reject the request with `401 Unauthorized`.
- **AUTHN-016** If the Kubernetes username or a Kubernetes group starts with `system:`, then Bosun shall reject the request with `401 Unauthorized`.
- **AUTHN-017** Where an IdP's `hostedDomains` is set, if the token's `hd` claim is not in that list, then Bosun shall reject the request with `401 Unauthorized`.

### Signing keys

- **AUTHN-018** When Bosun starts, Bosun shall fetch each IdP's discovery document from `<issuerURL>/.well-known/openid-configuration`, then its signing keys from the document's `jwks_uri`.
- **AUTHN-019** If an IdP's discovery document has an `issuer` other than the IdP's `issuerURL`, then Bosun shall treat the fetch as failed.
- **AUTHN-020** While an IdP's signing keys have never been fetched, Bosun shall retry the fetch every `10 s` and reject that IdP's tokens with `503 Service Unavailable`.
- **AUTHN-021** When a token names a key ID (`kid`) that Bosun does not know, Bosun shall refetch its IdP's signing keys, at most once every `10 s` per IdP.
- **AUTHN-022** Bosun shall refetch each IdP's signing keys every `1 h`, and keep the previous keys if the fetch fails.
- **AUTHN-023** Bosun shall fetch discovery documents and signing keys over HTTPS only, verifying the IdP's certificate against the system CAs, or against the IdP's `caFile` where it is set.

### Token cache

- **AUTHN-024** When a token passes validation, Bosun shall reuse the resulting identity for that token, without validating it again, until its `exp`.
- **AUTHN-025** If the token cache already holds `10000` tokens, then Bosun shall evict the least recently used one before adding a new one.

### Configuration safety

- **AUTHN-026** If an IdP's `issuerURL` does not start with `https://`, then Bosun shall refuse to start.
- **AUTHN-027** If an IdP's `signingAlgorithms` lists a value other than `RS256`, `RS384`, `RS512`, `PS256`, `PS384`, `PS512`, `ES256`, `ES384`, `ES512` or `EdDSA`, then Bosun shall refuse to start.
- **AUTHN-028** If an IdP's `usernamePrefix` or `groupsPrefix` starts with `system:`, then Bosun shall refuse to start.
- **AUTHN-029** Where an IdP's `issuerURL` is `https://accounts.google.com`, if its `hostedDomains` is empty, then Bosun shall refuse to start.
- **AUTHN-030** If two IdPs have the same `name` or the same `issuerURL`, then Bosun shall refuse to start.

## Examples

Configuration with Keycloak and Google side by side:

```yaml
identityProviders:
  - name: keycloak
    issuerURL: https://sso.example.com/realms/acme
    clientID: kubernetes
  - name: google
    issuerURL: https://accounts.google.com
    clientID: 123456789-abc.apps.googleusercontent.com
    hostedDomains: [example.com]
```

- Given a Keycloak ID token with `email: alice@example.com`, `email_verified: true`
  and `groups: [admins]`, Bosun forwards the request as user
  `keycloak:alice@example.com` in group `keycloak:admins`.
- Given a Google ID token with `email: bob@example.com`, `email_verified: true`
  and `hd: example.com`, Bosun forwards the request as user
  `google:bob@example.com`, with no group.
- Given a Google ID token for a personal `@gmail.com` account (no `hd` claim),
  Bosun rejects the request with `401 Unauthorized`.

## Open questions

## Related

- ADR-0005 (impersonation), ADR-0006 (client login and token validation).
- `specs/proxy.md`: how the Kubernetes username and groups reach the upstream.
- PERF-001: validation runs on the request path; the token cache keeps it
  within the latency budget.
- "Refuse to start" is defined in `specs/glossary.md` (CLI-005).
