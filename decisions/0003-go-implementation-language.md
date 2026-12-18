# ADR-0003: Go as implementation language

- **Status:** accepted
- **Date:** 2026-12-18
- **Specs:** —

## Context

Bosun proxies, authenticates and audits Kubernetes API traffic. It must handle
Kubernetes-specific protocols (watch, protocol upgrades for exec/attach/port-forward)
and integrate with OIDC and OpenTelemetry.

## Decision

Bosun is written in Go (latest stable release), using the Kubernetes ecosystem
libraries where they fit, and shipped as a static binary in a minimal container
image with a Helm chart.

## Consequences

- Good: first-class Kubernetes client and API machinery libraries, mature OIDC
  and OpenTelemetry SDKs, static binaries, familiar to Kubernetes contributors.
- Good: low footprint (a static binary, tens of MB of memory) and easy cross-
  compilation to `linux/amd64` and `linux/arm64` (ADR-0004).
- Cost: garbage collector pauses and memory overhead compared with Rust.
  They are acceptable within the budgets of `specs/performance.md`, and they
  are tuned with `GOMEMLIMIT`.

## Alternatives considered

- **Rust** — strong safety and performance, but a thinner Kubernetes ecosystem
  and fewer potential contributors in this space.
- **Envoy + filters / extensions** — powerful proxy, but Kubernetes-specific
  audit and identity logic would be split across config and extensions.
