# ADR-0001: Spec-driven development with EARS requirements

- **Status:** accepted
- **Date:** 2026-12-18
- **Specs:** all

## Context

Bosun is a security boundary in front of the Kubernetes API. Its behavior must
be explicit, reviewable by the community, and verifiably implemented. Much of
the code is written by an AI agent (Claude) from natural-language requests,
which are often ambiguous.

## Decision

- Functional behavior is specified in `specs/` as concise EARS requirements
  ("When …, Bosun shall …") with stable IDs (`AUTHN-001`).
- Ambiguous requests are challenged before any spec or code is written.
- Code carries `Spec: <ID>` tags, tests carry `Verifies: <ID>` tags;
  `hack/spec-check.sh` (`make spec-check`) fails when they drift apart.
- Non-obvious choices are traced with `Decision:` comments; significant ones
  get an ADR in `decisions/`.
- Specs, code, tests and user/admin docs change in the same commit.

The full rules are in `CLAUDE.md`.

## Consequences

- Good: every behavior is traceable from request to spec, code, test and doc.
- Good: ambiguity is resolved before coding, not discovered in review.
- Cost: overhead on small changes; tags must be maintained during refactors.

## Alternatives considered

- **Gherkin feature files for every requirement** — verbose and needs a BDD
  runner; kept only as optional examples inside specs.
- **Issues and code only, no specs** — no single source of truth for behavior;
  drift is invisible.
