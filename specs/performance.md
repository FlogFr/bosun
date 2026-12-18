---
prefix: PERF
title: Performance and resource usage
status: draft
---

# Performance and resource usage

**Goal:** Bosun adds negligible latency and runs on very small resources, so it
can sit in front of every cluster at no noticeable cost.

## Scope

- In: added latency, memory, CPU, start-up time, image size, body handling.
- Out: the performance of the upstream and of the IdP.

## Requirements

<!-- Proposed budgets, to be confirmed (see Open questions). Each one gets a
     benchmark or a load test tagged "Verifies:" before status: active. -->

- **PERF-001** While serving 500 requests per second on 1 CPU core, Bosun shall add at most `5 ms` to the p99 latency of non-streaming requests.
- **PERF-002** While idle, Bosun shall use at most `32 MiB` of resident memory.
- **PERF-003** While serving 500 requests per second, Bosun shall use at most `128 MiB` of resident memory.
- **PERF-004** Bosun shall forward request and response bodies as streams, without holding a whole body in memory.
- **PERF-005** When started, Bosun shall be ready to serve within `2 s`, excluding the time the IdP takes to answer.
- **PERF-006** Bosun's container image shall be at most `40 MB` (uncompressed) on each platform.
- **PERF-007** Where a memory limit is set on its container, Bosun shall keep its heap under that limit by tuning its garbage collector to it.

## Open questions

- Are these budgets right for the target clusters (request rate, node size)?
- Is the audit write inside the latency budget (synchronous audit) or outside
  it (asynchronous audit, with a bounded buffer)? This is linked to the
  "audit sink down" question in CLAUDE.md §11.
- PERF-004 conflicts with auditing full request or response bodies, if that is
  ever wanted (CLAUDE.md §11, audit depth).

## Related

- ADR-0004, `specs/distribution.md`
