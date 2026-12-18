# ADR-0004: Multi-arch container image by cross-compilation, on distroless

- **Status:** accepted
- **Date:** 2026-12-18
- **Specs:** DIST-001, DIST-002, PERF (resource budgets)

## Context

Bosun must run on Intel/AMD (`linux/amd64`) and ARM (`linux/arm64`) nodes,
use few resources, and present a small attack surface: it is a security
boundary.

## Decision

- One `Dockerfile`, built with Docker Buildx for both platforms.
- The build stage runs on the **build** platform and cross-compiles with
  `GOOS`/`GOARCH` and `CGO_ENABLED=0`. No QEMU emulation is needed.
- The runtime image is `gcr.io/distroless/static-debian13:nonroot`. It holds
  the static binary only and runs as UID `65532`.
- The binary is stripped (`-s -w`) and built with `-trimpath`. The version is
  injected with `-ldflags -X`.
- No cgo, and no platform-specific code without build tags and tests for
  both platforms.

## Consequences

- Good: fast arm64 builds on x86 laptops and CI (and the reverse).
- Good: an image of a few MB plus the binary, with no shell and no package
  manager.
- Cost: no shell in the image. Debugging uses `kubectl debug` with an
  ephemeral container.
- Cost: no cgo, which excludes C libraries. That suits this project.

## Alternatives considered

- **QEMU-emulated builds** (`RUN go build` per target platform): 5 to 20
  times slower for the foreign architecture.
- **`scratch` base**: even smaller, but we would have to copy CA
  certificates, tzdata and `/etc/passwd` by hand. Distroless already does it
  and is maintained.
- **Alpine base**: brings a shell and a package manager we do not need.
