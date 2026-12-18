---
prefix: PROXY
title: Request forwarding
status: active
---

# Request forwarding

**Goal:** Authenticated users work through Bosun with `kubectl` and other
clients as if they spoke to the upstream directly, and the upstream applies
RBAC to their own identity.

## Scope

- In: the gateway listener, forwarding to the upstream, identity headers,
  streamed responses and protocol upgrades, errors, limits, health checks,
  shutdown.
- Out:
  - Authorization by Bosun. Kubernetes RBAC on the upstream decides alone
    (ADR-0005).
  - Several upstreams behind one Bosun. One Bosun serves one cluster
    (ADR-0005).
  - Audit events and sinks, traces (future specs).

## Requirements

### Gateway listener

- **PROXY-001** Bosun shall serve clients over HTTPS only, on `listen.address` (default `:8443`), with the certificate in `listen.tlsCertFile` and the private key in `listen.tlsKeyFile`.
- **PROXY-002** If a client negotiates a TLS version older than `1.2`, then Bosun shall close the connection.
- **PROXY-003** When `listen.tlsCertFile` or `listen.tlsKeyFile` changes, Bosun shall serve the new certificate within `60 s`, without restart.

### Forwarding and identity

- **PROXY-004** When a request is authenticated, Bosun shall forward it to the upstream with its method, path, query string, body and headers, except the headers this spec removes.
- **PROXY-005** Bosun shall send the Kubernetes username in the `Impersonate-User` header and each Kubernetes group in its own `Impersonate-Group` header.
- **PROXY-006** Bosun shall remove the client's `Authorization`, `Proxy-Authorization` and `Cookie` headers, and any `base64url.bearer.authorization.k8s.io.` WebSocket subprotocol, before forwarding a request.
- **PROXY-007** If a request carries a header whose name starts with `Impersonate-`, then Bosun shall reject it with `403 Forbidden`.
- **PROXY-008** Bosun shall remove the `X-Remote-User`, `X-Remote-Group` and `X-Remote-Extra-*` headers from a request before forwarding it.
- **PROXY-009** Bosun shall set the `X-Forwarded-For` header to the client's IP address, replacing any value the client sent.

### Streaming

- **PROXY-010** When the upstream sends part of a streamed response (`watch`, `logs --follow`), Bosun shall forward that part to the client without waiting for the rest of the response.
- **PROXY-011** When a client requests a protocol upgrade (WebSocket or SPDY, used by `exec`, `attach` and `port-forward`) and the upstream accepts it, Bosun shall relay the upgraded connection in both directions.
- **PROXY-012** When a client closes its connection, Bosun shall close the matching upstream request.

### Errors and limits

- **PROXY-013** Bosun shall return each error response it generates as a Kubernetes `Status` object in JSON, with the HTTP status code and a message.
- **PROXY-014** If Bosun cannot reach the upstream (connection refused, TLS failure, or no connection within `10 s`), then Bosun shall respond with `502 Bad Gateway`.
- **PROXY-015** If a client does not send complete request headers within `10 s`, then Bosun shall close the connection.
- **PROXY-016** If the request headers exceed `1 MiB`, then Bosun shall respond with `431 Request Header Fields Too Large`.
- **PROXY-017** If `limits.maxInFlightRequests` (default `1000`) requests are in progress, then Bosun shall reject a new request with `429 Too Many Requests` and `Retry-After: 1`.

### Health and lifecycle

- **PROXY-018** Bosun shall answer `GET /healthz` with `200 OK` on `health.address` (default `:8081`), over HTTP and without authentication.
- **PROXY-019** While the signing keys of every IdP and the upstream credential are loaded, Bosun shall answer `GET /readyz` on `health.address` with `200 OK`, and with `503 Service Unavailable` otherwise.
- **PROXY-020** When Bosun receives `SIGTERM` or `SIGINT`, Bosun shall answer `/readyz` with `503`, stop accepting connections, wait at most `25 s` for in-flight requests, then exit with code `0`.

## Open questions

## Related

- ADR-0005 (impersonation, one Bosun per cluster).
- `specs/authn-oidc.md` (Kubernetes username and groups), `specs/upstream.md`
  (Bosun's own credential).
- PERF-004: request and response bodies are streamed.
- PROXY-007 is stricter than stripping the header: a user who runs
  `kubectl --as` gets an explicit error instead of silently acting as
  themselves.
- PROXY-008: these headers carry identity when the upstream trusts a front
  proxy; Bosun is never that proxy.
