# ADR-0002: User and admin documentation with Zensical

- **Status:** accepted
- **Date:** 2026-12-18
- **Specs:** —

## Context

Bosun needs user and administrator documentation that lives in the repository,
changes in the same commit as the code, and builds to static HTML.

Material for MkDocs, the usual choice, reaches end of life on 2027-05-05 (its
build prints this notice). Its team now maintains Zensical, which reads
`mkdocs.yml` and keeps the same Markdown extensions and look.

## Decision

Documentation is Markdown in `docs/`, configured in `mkdocs.yml`, and built
with Zensical into `site/`. The version is pinned in `docs/requirements.txt`.
`make docs` builds in strict mode (a warning is an error) inside a local
virtualenv.

## Consequences

- Good: plain Markdown, search, dark mode, navigation for two audiences.
- Good: we stay on the maintained successor of the most used docs theme.
- Good: `mkdocs.yml` also still builds with MkDocs + Material, so we can
  fall back if Zensical breaks.
- Cost: Zensical is young (0.1.x). Breaking changes are possible, which is
  why the version is pinned.
- Cost: a Python toolchain next to the Go one, isolated in a virtualenv.

## Alternatives considered

- **MkDocs + Material for MkDocs**: mature, but end of life in May 2027.
- **Hugo + Docsy** (used by kubernetes.io): powerful, but needs Hugo extended
  and a Node toolchain. Too heavy for a young project.
- **mdBook**: a single binary, but weaker navigation for several audiences.
