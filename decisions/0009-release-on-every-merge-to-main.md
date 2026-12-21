# ADR-0009: A release for every merge to main, built with GitHub Actions and make

- **Status:** accepted
- **Date:** 2026-12-21
- **Specs:** DIST-003, DIST-004, DIST-005, DIST-006, DIST-007, HELM-004

## Context

The maintainer wants a release built for every merge to `main`. A release must
be installable on `linux/amd64` and `linux/arm64` nodes (DIST-001), as a
binary, as a container image or with the Helm chart. Nothing may be published
from a commit that fails the checks. The repository is on GitHub, and every
commit follows Conventional Commits.

## Decision

- GitHub Actions runs the pipeline. It runs on every pull request and every
  push to `main`; the release job runs only on `main`, after `make check` and
  after `make test-image` on a native `amd64` runner and a native `arm64`
  runner. Releases run one at a time, and only for the tip of `main`: when
  merges land faster than the pipeline, the run of the newest commit releases
  the older ones' changes with its own.
- The pipeline calls `hack/release.sh`, which calls the `make` targets that
  contributors run: `make dist` builds and checks the archives, the checksums
  and the chart; `make images PUSH=1 LATEST=1` pushes the multi-arch image;
  `gh release create` publishes the release. `DRY_RUN=1` runs it locally
  without publishing.
  No release tool (GoReleaser, semantic-release, release-please) is added.
- `hack/next-version.sh` computes the version from the commit types since
  the last `v*` tag, following Semantic Versioning: breaking change → major
  (minor before `v1.0.0`), `feat` → minor, anything else → patch. The first
  release is `v0.1.0`. A commit that already carries a release tag keeps its
  version, so a re-run publishes the same release again instead of a new one.
- The repository's `Chart.yaml` keeps a placeholder version; `make dist` sets
  the chart's `version` and `appVersion` to the release version when it
  packages it. The chart's default image tag is `v` + `appVersion`.
- The pipeline commits nothing to the repository: the release tag, created by
  `gh release create`, is the only record of the version.
- Workflow permissions are read-only by default. Only the release job may
  write repository contents (the tag and release) and packages (the image).

## Consequences

- Good: no new tool; the release builds exactly as `make` builds locally.
- Good: a broken commit never reaches users, and every image is tested on
  its own architecture before it is published.
- Good: users pick any merged version, and the version tells them what kind
  of change it brings.
- Bad / cost: every merge publishes a release, documentation-only changes
  included (as patch releases). Merges that land while a release runs share
  the next release.
- Bad / cost: the version depends on correct commit types; a breaking change
  written without `!` or `BREAKING CHANGE:` is released as a minor or patch.
- Bad / cost: actions are pinned to major version tags, not commit hashes.
  Only first-party `actions/*` actions are used, to limit that exposure.

## Alternatives considered

- **GoReleaser** — builds archives, checksums and images in one tool, but
  duplicates the Makefile and Dockerfile and adds a tool to pin and audit.
- **release-please** — opens a release pull request to merge by hand, which
  does not give a release for every merge.
- **Version from the run number or the date** — simple, but says nothing
  about compatibility.
