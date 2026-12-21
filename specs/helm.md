---
prefix: HELM
title: Helm chart
status: active
---

# Helm chart

**Goal:** Administrators install Bosun in a cluster with one Helm command,
with the least privilege and a hardened pod by default.

## Scope

- In: the chart in `charts/bosun/`, the RBAC it creates, the pod's security
  settings and probes.
- Out: publishing the chart to a chart registry (DIST-005 attaches it to each
  release), installing an IdP or cert-manager.

## Requirements

- **HELM-001** Bosun's Helm chart shall grant Bosun's service account only the `impersonate` verb, on `users` and `groups`.
- **HELM-002** Bosun's Helm chart shall run Bosun as a non-root user, with a read-only root filesystem, no privilege escalation and every Linux capability dropped.
- **HELM-003** Bosun's Helm chart shall set the pod's liveness probe to `/healthz` and its readiness probe to `/readyz`.
- **HELM-004** Where `image.tag` is not set, Bosun's Helm chart shall run the container image of the release that the chart belongs to.

## Open questions

## Related

- ADR-0005 (impersonation), DIST-002, PROXY-018, PROXY-019.
- HELM-001: the `impersonate` verb lets Bosun act as any user or group that
  is not a service account. Whoever controls Bosun's pod controls the cluster;
  the administrator docs say how to protect it.
