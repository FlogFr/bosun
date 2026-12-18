# ADR-0005: Forward identity with impersonation, one Bosun per cluster

- **Status:** proposed
- **Date:** 2026-12-18
- **Specs:** `specs/proxy.md`, `specs/upstream.md`, `specs/helm.md`

## Context

Bosun must forward requests to Talos and Amazon EKS clusters, and to any
conformant cluster, so that Kubernetes RBAC applies to the real user. Users
come from Keycloak and Google. Bosun must run inside or outside the cluster.

Passing the user's OIDC token through to the API server needs OIDC set up on
every API server: a machine config change on Talos, and on EKS only one OIDC
provider per cluster, so not Keycloak and Google together. Google ID tokens
also carry no groups.

## Decision

- Bosun authenticates to the upstream with its own upstream credential and
  sends the user's identity with Kubernetes impersonation (`Impersonate-User`,
  `Impersonate-Group`).
- Usernames and groups get a per-IdP prefix, and Bosun never sends a name that
  starts with `system:`.
- One Bosun serves one upstream. It runs inside the cluster (service account)
  or outside it (token file, client certificate or EKS token).
- Bosun adds no authorization of its own: Kubernetes RBAC decides.

## Consequences

- Good: works unchanged on Talos, EKS and any conformant cluster, with no API
  server configuration.
- Good: several IdPs at once; Bosun alone decides the identity the upstream
  sees.
- Bad / cost: the `impersonate` permission makes Bosun's credential as
  powerful as cluster-admin. Bosun's pod and credential need the protection of
  an admin credential.
- Bad / cost: clients that reach the API server directly bypass Bosun. Closing
  that path is the administrator's job, on the network.
- Bad / cost: RBAC bindings must name prefixed users and groups
  (`keycloak:alice@example.com`).

## Alternatives considered

- **OIDC token pass-through** — needs API server changes per cluster, limited
  to one OIDC provider on EKS, no Google groups.
- **One central Bosun for many clusters** — routing, per-cluster credentials
  and failure isolation add scope; it can come later on top of this design.
