---
prefix: PERF
title: Performance and resource usage
status: active
---

# Performance and resource usage

**Goal:** Bosun adds negligible latency and runs on very small resources, so it
can sit in front of every cluster at no noticeable cost.

## Scope

- In: added latency, memory, CPU, start-up time, image size, body handling.
- Out: the performance of the upstream and of the IdP.

## Requirements

<!-- Budgets approved by the maintainer on 2026-12-18. A requirement loses its
     (planned) marker in the commit that adds its code and its benchmark or
     load test. -->

- **PERF-001** *(planned)* While serving 500 requests per second on 1 CPU core, Bosun shall add at most `5 ms` to the p99 latency of non-streaming requests.
- **PERF-002** *(planned)* While idle, Bosun shall use at most `32 MiB` of resident memory.
- **PERF-003** *(planned)* While serving 500 requests per second, Bosun shall use at most `128 MiB` of resident memory.
- **PERF-004** *(planned)* Bosun shall forward request and response bodies as streams, without holding a whole body in memory.
- **PERF-005** *(planned)* When started, Bosun shall be ready to serve within `2 s`, excluding the time the IdP takes to answer.
- **PERF-006** Bosun's container image shall be at most `40 MB` (40,000,000 bytes, uncompressed) on each platform.
- **PERF-007** *(planned)* Where a memory limit is set on its container, Bosun shall keep its heap under that limit by tuning its garbage collector to it.

## Open questions

## Related

- PERF-001 covers everything Bosun does on the request path, audit included:
  the audit design must fit in this budget (CLAUDE.md §11, audit sinks).
- PERF-004 constrains audit depth: auditing whole bodies would need a new
  decision (CLAUDE.md §11, audit depth).
- ADR-0004, `specs/distribution.md`
