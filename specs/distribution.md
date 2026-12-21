---
prefix: DIST
title: Build and distribution
status: active
---

# Build and distribution

**Goal:** Administrators can build and run Bosun on both Intel/AMD and ARM
nodes, and install any merged version of Bosun from a published release.

## Scope

- In: supported platforms, container image, the release published for each
  commit on `main`: its version, its checks and its artifacts.
- Out: signing and provenance attestations of release artifacts (future
  spec), publishing the Helm chart to a chart registry.

## Requirements

- **DIST-001** Bosun shall build, from one command, as a binary and as a container image for `linux/amd64` and `linux/arm64`.
- **DIST-002** Bosun's container image shall run Bosun as a non-root user.

### Releases

- **DIST-003** When a commit lands on `main`, Bosun's release pipeline shall run `make check` and `make test-image`, and publish a release only if both pass and no newer commit has landed on `main`.
- **DIST-004** Bosun's release pipeline shall number each release `v<major>.<minor>.<patch>` from the previous release: a breaking change bumps the major (the minor before `v1.0.0`), a `feat` commit the minor, any other commit the patch.
- **DIST-005** For each release, Bosun's release pipeline shall publish a GitHub release with a `.tar.gz` archive of the binary for `linux/amd64` and for `linux/arm64`, a `SHA256SUMS` file and the packaged Helm chart.
- **DIST-006** For each release, Bosun's release pipeline shall push the container image for `linux/amd64` and `linux/arm64` to `ghcr.io/flogfr/bosun`, tagged with the release version and `latest`.
- **DIST-007** Bosun shall report, with `--version`, the version of the release it was built for.

## Open questions

## Related

- ADR-0004, ADR-0009, `specs/performance.md`, HELM-004.
- DIST-004 reads the commit types of Conventional Commits, which every
  commit of this repository follows.
