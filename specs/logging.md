---
prefix: LOG
title: Logs
status: active
---

# Logs

**Goal:** Administrators can see from Bosun's logs who sent which request and
why a request or a dependency failed, without the logs ever exposing a
credential.

## Scope

- In: the format and content of the log lines Bosun writes to standard output.
- Out: audit events and audit sinks (future `specs/audit.md`), traces,
  metrics, configurable log levels.

## Requirements

- **LOG-001** Bosun shall write its logs to standard output, one JSON object per line, each with `time`, `level` and `msg`.
- **LOG-002** When Bosun completes a request on the gateway listener, Bosun shall write one request log line with `remote_addr`, `user_agent`, `method`, `path`, `status` and `duration_ms`.
- **LOG-003** When the request was authenticated, Bosun shall add `idp`, `user` (Kubernetes username) and `groups` (Kubernetes groups) to its request log line.
- **LOG-004** When Bosun rejects a request, Bosun shall add the reason, as `error`, to its request log line.
- **LOG-005** Bosun shall never write the query string of a request to a log line.
- **LOG-006** Bosun shall never write a credential (token, `Authorization` or `Cookie` header, private key, AWS secret key) to a log line.
- **LOG-007** When Bosun starts, Bosun shall log its version, its listener addresses, the `issuerURL` of each IdP and the upstream server.
- **LOG-008** When Bosun fails to fetch an IdP's signing keys or to obtain its upstream credential, Bosun shall log an error that names the IdP or the upstream, and the cause.

## Open questions

## Related

- LOG-005: query strings can carry `exec` commands, which can contain secrets
  typed by the user.
- A request log line is an operational log, not an audit event: it has no
  delivery guarantee. Audit events will be specified in `specs/audit.md`.
