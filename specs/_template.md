---
prefix: PREFIX        # 3-6 uppercase letters, unique per spec file (e.g. AUTHN)
title: Capability name
status: draft         # draft | active | deprecated  (see CLAUDE.md §4)
---

# Capability name

**Goal:** One sentence: who gets what value from this capability.

## Scope

- In: …
- Out: …

## Requirements

<!--
One EARS line per requirement, one testable behavior each. IDs are never
renumbered or reused. Markers: *(planned)* = approved, not built yet;
*(removed)* = retired, keep the line struck through.
  Always:   Bosun shall <response>.
  Event:    When <trigger>, Bosun shall <response>.
  State:    While <state>, Bosun shall <response>.
  Unwanted: If <condition>, then Bosun shall <response>.
  Option:   Where <feature is enabled>, Bosun shall <response>.
-->

- **PREFIX-001** When …, Bosun shall ….
- **PREFIX-002** If …, then Bosun shall ….

## Examples

<!-- Optional. Given/When/Then only for flows that EARS lines cannot express. -->

## Open questions

<!-- Must be empty before status: active. -->

## Related

<!-- Other specs, ADRs. -->
