<p align="center">
  <img src="docs/assets/logo.svg" alt="Bosun logo: a brass boatswain's call on a navy badge" width="160">
</p>

<h1 align="center">Bosun</h1>

<p align="center">
  <strong>Single sign-on for the Kubernetes API.</strong><br>
  Log in to your clusters with Keycloak or Google. Every request runs as you,
  under Kubernetes RBAC, and is logged with your name.
</p>

<p align="center">
  <a href="https://github.com/FlogFr/bosun/actions/workflows/ci.yml"><img alt="CI and release" src="https://github.com/FlogFr/bosun/actions/workflows/ci.yml/badge.svg?branch=main"></a>
  <a href="https://github.com/FlogFr/bosun/releases/latest">Latest release</a> ·
  <a href="docs/user/index.md">User guide</a> ·
  <a href="docs/admin/index.md">Administrator guide</a>
</p>

---

Bosun is an open-source gateway that sits between your clients (`kubectl`, CI
jobs, dashboards) and the Kubernetes API server. It makes sure that every
request is:

- **authenticated** with your OpenID Connect identity provider: Keycloak,
  Google, or any standard OIDC provider;
- **forwarded as the real user**, through Kubernetes impersonation, so that
  Kubernetes RBAC decides what each person may do;
- **logged** with the user's name and groups.

Nobody handles cluster certificates or long-lived tokens any more: users log
in with their company account in a browser, and administrators manage access
with ordinary RoleBindings on the user's groups.

```mermaid
flowchart LR
    user["kubectl + kubelogin"] -- "1. log in (browser)" --> idp["Keycloak / Google"]
    user -- "2. request + ID token" --> bosun["Bosun"]
    idp -. "signing keys" .-> bosun
    bosun -- "3. request as the user<br>(impersonation)" --> api["Kubernetes API server<br>(RBAC)"]
```

## Features

- **Identity providers**: Keycloak, Google Workspace, any OIDC provider, several at once.
- **Full token validation**: signature, algorithms, issuer, audience, expiry, verified email, Google Workspace domain.
- **Bosun alone sets identity**: `kubectl --as` and forged identity headers are refused.
- **Everything `kubectl` does**: `get`, `apply`, `watch`, `logs -f`, `exec`, `attach`, `port-forward`.
- **Any conformant cluster**, in the cluster or from outside it: Talos, Amazon EKS (with AWS credentials), kubeadm, k3s, …
- **Small and fast**: one static binary of about 11 MB, a distroless image, `linux/amd64` and `linux/arm64`.
- **Operable**: JSON logs, health and readiness endpoints, certificate and credential rotation without restart, graceful shutdown.

Bosun is in early development. Audit events and traces are planned and not
available yet; the request logs record who did what in the meantime.

## For users: log in to a cluster

Your administrator gives you the address of Bosun and the settings of your
identity provider. Then:

1. Install [kubelogin](https://github.com/int128/kubelogin), the `kubectl`
   login plugin:

    ```sh
    kubectl krew install oidc-login    # or: brew install kubelogin
    ```

2. Add Bosun to your kubeconfig (`~/.kube/config`), here with Keycloak:

    ```yaml
    apiVersion: v1
    kind: Config
    clusters:
      - name: production
        cluster:
          server: https://bosun.example.com
    users:
      - name: keycloak
        user:
          exec:
            apiVersion: client.authentication.k8s.io/v1
            command: kubectl
            args:
              - oidc-login
              - get-token
              - --oidc-issuer-url=https://sso.example.com/realms/acme
              - --oidc-client-id=kubernetes
              - --oidc-extra-scope=email
            interactiveMode: IfAvailable
    contexts:
      - name: production
        context: {cluster: production, user: keycloak}
    current-context: production
    ```

3. Run any command. Your browser opens on your company's login page the first
   time:

    ```console
    $ kubectl auth whoami
    ATTRIBUTE   VALUE
    Username    keycloak:alice@example.com
    Groups      [keycloak:developers system:authenticated]
    ```

Google, machines without a browser, and logging out: see
[Log in with kubectl](docs/user/login.md). Something refused? Every error
message is explained in [Fix access errors](docs/user/errors.md).

## For administrators: install Bosun

Each [release](https://github.com/FlogFr/bosun/releases) ships the Helm chart,
the container image `ghcr.io/flogfr/bosun` and binaries for `linux/amd64` and
`linux/arm64`.

Install Bosun in the cluster it protects, with a TLS certificate in the
Secret `bosun-tls`:

```yaml
# values.yaml
tls:
  secretName: bosun-tls
config:
  identityProviders:
    - name: keycloak
      issuerURL: https://sso.example.com/realms/acme
      clientID: kubernetes
service:
  type: LoadBalancer
```

```sh
VERSION=v0.1.0
helm install bosun \
  "https://github.com/FlogFr/bosun/releases/download/$VERSION/bosun-${VERSION#v}.tgz" \
  --namespace bosun --create-namespace --values values.yaml
```

Then grant rights to your users' groups, prefixed with the identity
provider's name:

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: developers-edit
  namespace: payments
roleRef: {apiGroup: rbac.authorization.k8s.io, kind: ClusterRole, name: edit}
subjects:
  - {apiGroup: rbac.authorization.k8s.io, kind: Group, name: "keycloak:developers"}
```

Bosun can also run outside the cluster, as a binary or a container, and
connect to a Talos or EKS API server with a token, a client certificate or AWS
credentials.

| Guide | What it covers |
|-------|----------------|
| [Install with Helm](docs/admin/install-helm.md) | Certificate, values, exposure, every chart value |
| [Run outside a cluster](docs/admin/outside-cluster.md) | Container or systemd service on any Linux host |
| [Download a release](docs/admin/releases.md) | Versions, archives, checksums, image tags |
| [Connect Keycloak](docs/admin/keycloak.md) · [Connect Google](docs/admin/google.md) | Identity provider setup |
| [Connect a Talos cluster](docs/admin/talos.md) · [Connect Amazon EKS](docs/admin/eks.md) | Cluster credentials and RBAC |
| [Configuration reference](docs/admin/configuration.md) | Every key, its type, default and an example |
| [Logs and health checks](docs/admin/logs.md) | Log fields, probes |
| [Security](docs/admin/security.md) | What Bosun protects, and what you must protect |

The documentation also builds as a website: `make docs-serve`, then open
<http://localhost:8000>.

## Develop Bosun

You need Go (see `go.mod`), GNU Make, Git and Python 3 for the docs. Docker is
only needed for the container image.

```sh
make            # list every target
make check      # everything below, before every commit
make test       # unit tests, in seconds, no network
make test-e2e   # Bosun in front of a real kube-apiserver and etcd (no Docker)
make build      # bin/bosun for this machine
```

Bosun is built spec-first: every behavior is an EARS requirement in
[`specs/`](specs/), every significant choice an ADR in
[`decisions/`](decisions/), and `make spec-check` keeps code and tests tagged
with the requirements they implement and verify. Read [CLAUDE.md](CLAUDE.md)
for the full set of contribution rules.

Every merge to `main` that passes the checks becomes a release, numbered from
its [Conventional Commits](https://www.conventionalcommits.org/) (`feat:`
→ minor, `fix:` and others → patch).

| Path | Content |
|------|---------|
| `cmd/`, `internal/` | The Go code of Bosun |
| `charts/bosun/` | The Helm chart |
| `test/` | Chart, end-to-end and release tests |
| `specs/`, `decisions/` | Requirements and architecture decisions |
| `docs/` | User and administrator documentation |
| `hack/` | Build, release and check scripts |
| `.github/workflows/` | Continuous integration and releases |
