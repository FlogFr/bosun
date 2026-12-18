---
prefix: CLI
title: Command line
status: active
---

# Command line

**Goal:** Administrators can check which Bosun build they run, and start it
with a configuration file.

## Scope

- In: process flags, the configuration file, output streams, exit codes.
- Out: the meaning of each configuration key (specified by the spec of its
  capability).

## Requirements

<!-- CLI-004 and CLI-005 are proposed with the gateway specs (authn-oidc,
     proxy, upstream, logging, helm), pending the maintainer's approval. -->

- **CLI-001** When started with `--version`, Bosun shall print its version to standard output and exit with code `0`.
- **CLI-002** If started with an unknown or incomplete flag, a positional argument, or neither `--config` nor `--version`, then Bosun shall print its usage to standard error and exit with code `2`.
- **CLI-003** When started with `--help` or `-h`, Bosun shall print its usage to standard output and exit with code `0`.
- **CLI-004** *(planned)* When started with `--config <file>`, Bosun shall read its configuration from that YAML file, then serve the gateway.
- **CLI-005** *(planned)* If the configuration file is unreadable or invalid (bad YAML, unknown key, missing or invalid value), then Bosun shall print the error to standard error and exit with code `1`, without serving.

## Open questions

## Related

- `specs/distribution.md`
- ADR-0008 (YAML configuration file).
- Other specs say "refuse to start" for the behavior of CLI-005.
