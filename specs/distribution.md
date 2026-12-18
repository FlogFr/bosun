---
prefix: DIST
title: Build and distribution
status: active
---

# Build and distribution

**Goal:** Administrators can build and run Bosun on both Intel/AMD and ARM nodes.

## Scope

- In: supported platforms, container image.
- Out: release publishing and signing (future spec).

## Requirements

- **DIST-001** Bosun shall build, from one command, as a binary and as a container image for `linux/amd64` and `linux/arm64`.
- **DIST-002** Bosun's container image shall run Bosun as a non-root user.

## Open questions

## Related

- ADR-0004, `specs/performance.md`
