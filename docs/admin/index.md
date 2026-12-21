# Administrator guide

This guide is for administrators who install, configure and operate Bosun.

Bosun authenticates each request with an OpenID Connect identity provider,
then forwards it to the Kubernetes API server, which applies RBAC to the real
user. Bosun runs in front of one cluster: run one Bosun per cluster.

## Install

- [Install with Helm](install-helm.md): run Bosun in a Kubernetes cluster.
- [Download a release](releases.md): versions, image tags, archives and
  checksums.
- [Run outside a cluster](outside-cluster.md): as a container or a systemd
  service.
- [Build from source](build.md): binary and container image for amd64 and
  arm64.

## Connect

- Identity providers: [Keycloak](keycloak.md), [Google](google.md).
- Clusters: [Talos](talos.md), [Amazon EKS](eks.md).

## Operate

- [Configuration reference](configuration.md): every key, its type and
  default.
- [Logs and health checks](logs.md).
- [Security](security.md): what Bosun protects, and what you must protect.

!!! note
    Audit events and traces are not available yet. Until then, Bosun's
    request logs record who did what.
