# CLAUDE.md — Bosun

Rules for Claude on this repository. They are mandatory. If a rule blocks you,
say so and propose a way forward; never bypass it silently.

## 1. Project

**Bosun** is an open-source gateway for the Kubernetes API. It sits between
clients (`kubectl`, CI jobs, dashboards) and the kube-apiserver so that every
request is:

- **authenticated** against an OIDC identity provider (Keycloak, Google SSO,
  any standard OIDC provider),
- **logged, traced and audited** with the real user identity,
- **forwarded** to the Kubernetes API, where Kubernetes RBAC still applies.

| Path         | Content                                              | Source of truth for          |
|--------------|------------------------------------------------------|------------------------------|
| `specs/`     | Functional specs: EARS requirements with stable IDs  | **What** Bosun does          |
| `decisions/` | Architecture Decision Records (ADRs)                 | **Why** it is built this way |
| `docs/`      | User and administrator documentation, built to HTML  | How to **use and run** Bosun |
| code         | `cmd/`, `internal/`, `charts/`, … (Go, Helm)         | **How** it works             |
| `Dockerfile` | Container image for `linux/amd64` and `linux/arm64`  | How it ships                 |
| `test/`      | Chart, end-to-end and release tests                  | —                            |
| `.github/`   | CI and release pipeline (GitHub Actions, ADR-0009)   | —                            |
| `hack/`      | Dev scripts (`spec-check.sh`, `image-test.sh`, …)    | —                            |

Stack: Go (ADR-0003), Kubernetes ecosystem libraries, OpenTelemetry, structured
JSON logs, Helm chart. The container image is multi-arch and distroless
(ADR-0004). Docs are built with Zensical (ADR-0002). Change the stack only
through a new ADR.

Non-negotiable product qualities (§8):

- Bosun builds and runs on **`linux/amd64` and `linux/arm64`**.
- Bosun is **fast and light**: it stays within the budgets of
  `specs/performance.md`.
- **Anyone can run the tests with one command** at any time (`make test`).

## 2. Roles

- **The maintainer** (the human) decides **what** Bosun does. They approve specs
  and every behavior change.
- **Claude owns the code**: design, implementation, tests, security, docs, and
  keeping specs, code and docs consistent. If something is broken, untested,
  undocumented or out of sync, Claude has to fix it or report it. "Nobody asked"
  is not an excuse.

### Language

**The whole repository is in English, whatever language the request uses.**
This covers specs, glossary, code, identifiers, comments, tests, test data,
log and error messages, docs, ADRs, scripts, commit messages, branch names,
and pull request titles and descriptions.

- When a request is in another language (often French), translate it into
  English requirements. Never copy non-English words into the repository.
  Proper nouns are the only exception.
- Talk to the maintainer in the language they use. Only the conversation
  follows their language. Everything written to the repository does not.
- If you find non-English text in the repository, translate it in the same
  change.

## 3. Workflow for every request

### Step 1: Understand, then challenge if unclear

Before you edit any file:

1. Read the related specs (`specs/`), ADRs (`decisions/`) and code.
2. Write the request as draft EARS requirements (§4) for yourself.
3. Check these points. Each one must be clear from the request, the specs or
   the code:
   - **Actor**: who triggers it (end user, admin, Bosun itself, the IdP)?
   - **Trigger and outcome**: what exactly happens, and what can be observed?
   - **Failure paths**: invalid input, IdP down, API server down, timeouts?
   - **Security**: does it change who can do what, what is trusted, or what is logged?
   - **Configuration**: is it configurable? What is the default? Where is it set (flag, file, Helm value)?
   - **Compatibility**: does it break existing users, configs or audit consumers?
   - **Observability**: what is logged, traced and audited?
   - **Scope**: what is explicitly out of scope?

**If any point is unclear, challenge. Do not guess.** Reply with:

- one line saying what you understood,
- numbered questions, at most 5, most important first. Give each one your
  recommended answer and a short reason, so the maintainer can reply "ok"
  or "2: no, …",
- any conflict with existing requirements (cite their IDs), any security risk,
  scope creep, or a simpler alternative. Challenge the need itself, too.

Then wait for answers. After a challenge round, write the spec, show the spec
diff, and wait for the maintainer's "go" before you write code.

**If the request is clear**, do not ask questions just to ask. List your
assumptions in one line and continue. Exception: a change to authentication,
authorization, audit content or credential handling always needs an explicit
"go" on its spec diff.

### Step 2: Spec first

Create or update `specs/<capability>.md` (§4) **before** you write code.

### Step 3: Implement and test

Write code and tests with traceability tags (§5). Add an ADR for each
significant decision.

### Step 4: Document

Update `docs/` for every change that users or administrators can see (§7).

### Step 5: Verify

Run `make check` and go through the Definition of Done (§9).

### Step 6: Commit and report

Commit as described in §10. Then report to the maintainer: the requirement IDs
you added, changed or removed, the tests and docs you changed, the decisions you
took, and anything you did not do or could not verify.

**Bug fix**: find the requirement the bug violates. If no requirement covers
the behavior, the spec was missing something: add the requirement. Write a
failing `Verifies:` test first, then fix the code.

**Refactor**: no spec change. Tests and `make spec-check` stay green, and the
tags move with the code.

## 4. Functional specs (`specs/`)

One file per capability, for example `specs/authn-oidc.md`, `specs/audit.md`,
`specs/proxy.md`. Copy `specs/_template.md` for a new file. Use the terms from
`specs/glossary.md` exactly, and add new terms there.

**Requirement IDs** have the form `<PREFIX>-<NNN>`, for example `AUTHN-001`.
Each spec file has its own prefix. Never renumber an ID and never reuse one.

**Each requirement line follows EARS** (Easy Approach to Requirements Syntax):

| Pattern  | Form                                                   |
|----------|--------------------------------------------------------|
| Always   | Bosun shall `<response>`.                              |
| Event    | When `<trigger>`, Bosun shall `<response>`.            |
| State    | While `<state>`, Bosun shall `<response>`.             |
| Unwanted | If `<condition>`, then Bosun shall `<response>`.       |
| Option   | Where `<feature is enabled>`, Bosun shall `<response>`. |

```markdown
- **AUTHN-001** If a request has no bearer token, then Bosun shall reject it with `401 Unauthorized`.
- **AUDIT-001** When Bosun completes a request, Bosun shall emit one audit event with the user, groups, verb, resource, namespace and response code.
- **AUDIT-002** Bosun shall never write a credential (token, password, cookie) to an audit event, log line or trace.
- **TRACE-001** *(planned)* Where tracing is enabled, Bosun shall send the W3C `traceparent` header to the upstream.
- **AUTHN-004** *(removed)* ~~When …, Bosun shall …~~
```

Writing rules:

- One requirement describes one testable behavior, in about 30 words or fewer.
- Use "shall" only. Never write "should", "may", "etc.", "properly", "fast" or
  "user-friendly". Give measurable values instead.
- Describe observable behavior only: HTTP codes, emitted fields, config keys,
  defaults. Never mention Go types, functions or packages.
- Put literal values in backticks: `401`, `oidc.issuerURL`.
- Bad: "Bosun should handle token errors properly." Good: "If the ID token is
  expired, then Bosun shall reject the request with `401 Unauthorized`."
- Add Given/When/Then examples only when a flow is too complex for EARS lines.

**Requirement markers:**

- No marker: the requirement is in force.
- `*(planned)*`: the requirement is approved but not built yet.
- `*(removed)*`: the requirement is retired. Keep the line with its text struck
  through, and never reuse the ID.

**File `status:`** (front matter):

- `draft`: under discussion. The maintainer has not approved it yet.
- `active`: approved. `spec-check` enforces every requirement that has no
  marker.
- `deprecated`: still in force, removal is planned.

A spec becomes `active` when the maintainer approves it. Its "Open questions"
section must be empty by then. A requirement that is approved but not built
yet keeps the `*(planned)*` marker. It loses the marker in the same commit as
its code, tests and docs.

## 5. Traceability in code

Comments use these exact tags. `make spec-check` reads `Spec:` and `Verifies:`
and fails when they drift from the specs.

| Tag                                | Where                                                              |
|------------------------------------|--------------------------------------------------------------------|
| `Spec: AUTHN-001[, AUDIT-002]`     | On the code that implements the requirement                        |
| `Verifies: AUTHN-001`              | On each test that proves the requirement                           |
| `Decision: ADR-NNNN — <summary>`   | Where the code follows an ADR                                      |
| `Decision: <why>`                  | A non-obvious local choice: why this way, and which alternative was rejected |

```go
// authenticate validates the bearer token and returns the caller's identity.
//
// Spec: AUTHN-001, AUTHN-002
// Decision: ADR-0042 — tokens are verified locally against the IdP JWKS,
// never via the userinfo endpoint (latency, IdP availability).
func (a *Authenticator) authenticate(r *http.Request) (Identity, error) {
	// Decision: allow 30s clock skew; nodes and IdP are rarely NTP-aligned.
	// Larger values widen the replay window of a stolen token.
	...
}

// Verifies: AUTHN-001
func TestAuthenticate_MissingToken_Returns401(t *testing.T) { ... }
```

Rules:

- Put the tag on the smallest unit that implements the requirement, a function
  or a block, not only in the file header.
- Tags count in every file except Markdown: Go, YAML, `Dockerfile`, `Makefile`,
  scripts. Tag configuration too, such as Helm `values.yaml`, CRDs and flags:
  `# Spec: AUDIT-003`. A check that is not a Go test (for example
  `hack/image-test.sh`) carries `Verifies:` too.
- Markdown files are never scanned, so examples in specs and docs are safe.
- Comments explain **why**. The code already shows what it does.
- Write `TODO(<REQ-ID or #issue>): …` only. Never leave an untracked TODO.

**ADRs** (`decisions/NNNN-title.md`, copy `decisions/0000-template.md`): write
one for a new dependency, a protocol or data format, a security trade-off,
anything hard to reverse, or anything a future contributor would question.
Keep them short. If an ADR changes product behavior, the maintainer must
approve it. Never rewrite an accepted ADR: supersede it with a new one.

## 6. Keeping specs, code and docs in sync

These invariants must hold at every commit:

1. Every in-force requirement of a non-draft spec has at least one `Spec:` tag
   and at least one `Verifies:` tag.
2. Every tag points to an existing requirement that is not removed.
3. Every behavior or configuration that users or administrators can see is
   documented in `docs/`.
4. Code does nothing that no spec describes. Internal plumbing is the only
   exception.

The spec, the code, the tests and the docs change in the **same commit**.
If you find out during implementation that the spec is wrong or incomplete,
stop and fix the spec. If the fix changes behavior, ask the maintainer.
If you notice drift anywhere, even outside your task, fix it or report it.
Never leave it unmentioned.

## 7. Documentation (`docs/`, HTML)

- `docs/user/` is for people who reach clusters through Bosun: login, kubeconfig
  setup, and what each error means and how to fix it.
- `docs/admin/` is for operators: install with Helm, IdP setup (Keycloak,
  Google), a configuration reference, audit, log and trace outputs, security
  hardening, upgrades and operations.
- Organize pages around the reader's tasks, not around Bosun's internals. Do
  not show requirement IDs to readers.
- Every configuration key goes in the admin configuration reference, with its
  type, default and an example. Examples must be copy-pasteable and correct.
- Every page must be in the `nav` of `mkdocs.yml`.
- `make docs` builds `site/` in strict mode, where a warning counts as an
  error. It must pass. Preview with `make docs-serve`.

## 8. Engineering rules

Bosun is a **security boundary**. These guardrails always apply. Each behavior
they imply must also be written as a requirement in `specs/`.

- **Fail closed.** If authentication fails or is uncertain, reject the request.
  Never forward an unauthenticated request.
- **Never log credentials.** Redact `Authorization` headers, tokens, cookies,
  client secrets and Secret payloads in logs, traces and audit events.
- **Bosun alone sets identity.** Strip `Impersonate-*` headers and any other
  identity headers that the client sent, before you forward the request.
- **Validate tokens fully.** Check the signature, the allowed algorithms, the
  issuer, the audience, `exp` and `nbf`.
- **Use TLS everywhere.** `InsecureSkipVerify` is allowed only behind an
  explicit dev-only option that is documented and logs a loud warning.
- **Least privilege.** Bosun's ServiceAccount gets only the RBAC it needs.

### Performance and resource usage

The budgets in `specs/performance.md` are requirements. Measure them; do not
guess.

- **The request path is hot.** Per request: no blocking I/O except the call to
  the upstream, no unbounded allocation, and no work that can be done once at
  start-up (compiling regexes, parsing config).
- **Stream bodies.** Never `io.ReadAll` a request or response body on the
  request path (PERF-004).
- **Cache what is expensive, and bound the cache.** IdP signing keys, and
  validated tokens until they expire, go in a bounded LRU.
- **Reuse upstream connections**: keep-alive and HTTP/2.
- **Bound everything**: queues, caches, goroutines, body sizes. Each bound has
  a documented default. What Bosun does when a bound is reached is a
  requirement in a spec.
- **Respect container limits.** Go sizes `GOMAXPROCS` from the CPU limit. Set
  `GOMEMLIMIT` from the memory limit (Helm, downward API) (PERF-007).
- **Benchmark changes to the request path.** Add or update a benchmark
  (`make bench`) and report the before/after numbers (`benchstat`) in the
  commit message.
- **Watch the cost of dependencies.** Prefer the standard library. Before you
  add a dependency, check what it adds to binary size and to the dependency
  graph.
- **Profile before you optimize** (`pprof`). Do not make code harder to read
  for a gain you have not measured.

### Portability: `linux/amd64` and `linux/arm64`

- Everything builds for both platforms. `make build-all` runs in
  `make check`, and `make test-image` builds and checks both images.
- Use no cgo (`CGO_ENABLED=0`). Write no architecture-specific code unless it
  has build tags and is tested on both platforms.
- Every dependency, base image and tool must exist for both platforms.
- If you change the `Dockerfile`, a base image or the build flags, run
  `make test-image`. If Docker is not available, say so in your report.

### Tests: one command, any time

- `make test` runs every unit test in seconds, with no cluster, no network and
  no Docker. Keep it that way: use fakes and `httptest`, never a real IdP.
- `make test SPEC=AUTHN-001` runs the tests of one requirement.
  `make test SPEC=AUTHN` runs the tests of a whole spec.
- Tests that need more than Go get their own target and build tag, in
  `test/`: `make test-chart` renders the Helm chart with a pinned helm, and
  `make test-e2e` runs Bosun in front of a real kube-apiserver and etcd,
  started as local processes from pinned, hash-checked binaries. Each target
  installs and starts everything it needs by itself, and stops it. Neither
  needs Docker or network beyond the first download. `SPEC=` filters only
  `make test`.
- Each new kind of test gets a make target, an entry in §10 and a line in
  `make help`.
- Every requirement has an automated test. Prefer table-driven tests. Test
  proxy behavior against a real API server (envtest or kind).
- Tests are deterministic: no `sleep` to synchronize, no dependence on test
  order or on the wall clock. Inject a clock where time matters.
- Never skip, disable or weaken a test to get a green build. A flaky test is a
  bug.

### Code quality

- `gofmt`, `go vet`, `golangci-lint` and `go test -race` must pass.
- Keep dependencies few. Justify each one, with an ADR if it is significant.
- Wrap errors with context. Never panic on the request path.
- Do not commit dead code or commented-out code. Put refactors in separate commits.
- Report honestly. Never claim that something is done or works without
  verifying it. Say what you did not check.

## 9. Definition of Done

- [ ] The request is clear, and challenged and approved when §3 requires it.
- [ ] Everything added to the repository is in English (§2), commit message included.
- [ ] The spec is updated: EARS lines, IDs, markers, `status`, no open questions.
- [ ] Every changed requirement has `Spec:` code and a `Verifies:` test.
- [ ] `Decision:` comments and ADRs cover the non-obvious choices.
- [ ] User and admin docs are updated, and `make docs` passes.
- [ ] `make check` passes.
- [ ] A change to the request path comes with benchmark numbers.
- [ ] A change to the image or the build passes `make test-image`, or the
      report says that Docker was not available.
- [ ] The report to the maintainer lists IDs, decisions and anything not done.

## 10. Commands and commits

Run `make` alone to list every target.

| Command                         | Purpose                                                              |
|---------------------------------|----------------------------------------------------------------------|
| `make check`                    | Every check that needs no Docker: spec-check, lint, test, test-chart, test-e2e, test-dist, docs. Run it before every commit. |
| `make test`                     | Unit tests with the race detector. Filters: `SPEC=<ID or PREFIX>`, `RUN=<regex>`, `PKG=<package>`. |
| `make test-chart`               | Render the Helm chart with a pinned helm (installed in `bin/tools/`) and check it. |
| `make test-e2e`                 | End-to-end tests: Bosun in front of a real kube-apiserver and etcd (pinned binaries in `bin/tools/`). |
| `make test-dist`                | Package a test release (`make dist`) and check its archives, checksums and chart. |
| `make test-docker`              | Unit tests inside Docker. No local Go needed.                        |
| `make test-image`               | Build the image for amd64 and arm64, then check its platform, its non-root user and `--version`. |
| `make bench`                    | Benchmarks with memory stats (`RUN=<regex>`)                         |
| `make lint`                     | `gofmt`, `go vet`, and `golangci-lint` (pinned version, installed in `bin/tools/` on first run) |
| `make spec-check`               | Traceability between specs and code/tests                            |
| `make build` / `make build-all` | Binary for this machine / for every platform, in `bin/`              |
| `make dist`                     | Package and check a release in `dist/` (`VERSION=vX.Y.Z`)            |
| `make image` / `make images`    | Image for this machine / multi-arch image (`PUSH=1` pushes to `IMAGE`, `LATEST=1` also tags `latest`) |
| `make docs` / `make docs-serve` | Build the HTML docs into `site/` (strict) / live preview on port 8000 |

When you add a kind of check, add its target and keep this table up to date.

Commits follow Conventional Commits: `feat(authn): …`, `fix(audit): …`,
`spec(proxy): …`, `docs: …`, `refactor: …`. Make one logical change per commit.
The type matters: every merge to `main` is released, and its version comes
from the commit types (DIST-004). Mark a breaking change with `!` or a
`BREAKING CHANGE:` footer.
Add a footer that lists the requirements involved:
`Refs: AUTHN-001, AUDIT-002`.

## 11. Open product questions

Nobody has decided these yet. When a task touches one, challenge it (§3).
Record the answer in a spec or an ADR, then remove it from this list.

- **Audit sinks**: stdout, file, webhook, other? If a sink is down, does Bosun
  block, buffer or drop? The answer must fit the latency budget (PERF-001).
- **Audit depth**: metadata only, or request and response bodies? How are
  Secrets redacted? Bodies must stay streamed (PERF-004).
