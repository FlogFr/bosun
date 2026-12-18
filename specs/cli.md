---
prefix: CLI
title: Command line
status: active
---

# Command line

**Goal:** Administrators can check which Bosun build they run and how to start it.

## Scope

- In: process flags, output streams, exit codes.
- Out: gateway configuration (future specs).

## Requirements

- **CLI-001** When started with `--version`, Bosun shall print its version to standard output and exit with code `0`.
- **CLI-002** If started with an unknown flag or without any flag, then Bosun shall print its usage to standard error and exit with code `2`.
- **CLI-003** When started with `--help` or `-h`, Bosun shall print its usage to standard output and exit with code `0`.

## Open questions

## Related

- `specs/distribution.md`
