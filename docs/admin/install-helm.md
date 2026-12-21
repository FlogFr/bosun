# Install with Helm

The Helm chart runs Bosun in a Kubernetes cluster. By default, Bosun forwards
requests to the API server of that same cluster, with its own service account.
To front another cluster, see [Talos](talos.md), [Amazon EKS](eks.md) or
[Run outside a cluster](outside-cluster.md).

## Requirements

- Helm 3 or later.
- An OpenID Connect identity provider: see [Keycloak](keycloak.md) or
  [Google](google.md).
- A TLS certificate for the address your users will reach, for example
  `bosun.example.com`, in a Secret of type `kubernetes.io/tls`.

## 1. Create the namespace and the certificate

=== "cert-manager"

    ```yaml
    apiVersion: cert-manager.io/v1
    kind: Certificate
    metadata:
      name: bosun-tls
      namespace: bosun
    spec:
      secretName: bosun-tls
      dnsNames: [bosun.example.com]
      issuerRef:
        kind: ClusterIssuer
        name: letsencrypt
    ```

    ```sh
    kubectl create namespace bosun
    kubectl apply -f certificate.yaml
    ```

=== "Existing certificate"

    ```sh
    kubectl create namespace bosun
    kubectl -n bosun create secret tls bosun-tls --cert=tls.crt --key=tls.key
    ```

Bosun picks up a renewed certificate within a minute, without restart.

## 2. Write your values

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

`config` takes the keys of the [configuration reference](configuration.md),
except `listen` and `health`, which the chart sets.

## 3. Install

Install the chart of a [release](releases.md). It runs the image of the same
release:

```sh
VERSION=v0.1.0
helm install bosun \
  "https://github.com/FlogFr/bosun/releases/download/$VERSION/bosun-${VERSION#v}.tgz" \
  --namespace bosun --values values.yaml
kubectl -n bosun rollout status deployment/bosun
```

## 4. Expose Bosun

Bosun terminates TLS itself. Put it behind a `LoadBalancer` Service, or an
Ingress or Gateway in **TLS passthrough**. A proxy that terminates TLS in front
of Bosun hides the client's address from Bosun's logs and adds a hop that sees
your users' tokens.

Then give your users the address and follow the [user guide](../user/login.md).

## 5. Grant rights to your users

Bosun gives each user a name prefixed by the IdP name, and so are the groups.
Bind your roles to these names:

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: developers-edit
  namespace: payments
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: edit
subjects:
  - apiGroup: rbac.authorization.k8s.io
    kind: Group
    name: keycloak:developers
```

## What the chart creates

- A Deployment of 2 replicas, as the non-root user `65532`, with a read-only
  root filesystem, no privilege escalation, every Linux capability dropped and
  the `RuntimeDefault` seccomp profile.
- Probes on the health port: liveness on `/healthz`, readiness on `/readyz`.
  A pod is ready once it has the signing keys of every IdP and its credential
  for the API server.
- A ConfigMap with the configuration file. Changing `config` rolls the pods.
- A ServiceAccount, and a ClusterRole with **only** the `impersonate` verb on
  `users` and `groups`, bound to it. Read [Security](security.md) before you
  install: this right is powerful.
- A Service on port `443`, to the gateway port `8443`.

## Values

| Value | Default | Description |
|-------|---------|-------------|
| `config.identityProviders` | `[]` | Required. The [identity providers](configuration.md#identityproviders-who-can-log-in). |
| `config.upstream` | `{}` | The [upstream](configuration.md#upstream-the-kubernetes-api-server). Empty: the cluster Bosun runs in. |
| `config.limits` | `{}` | The [limits](configuration.md#limits). |
| `tls.secretName` | `""` | Required. Secret of type `kubernetes.io/tls` with the gateway certificate. |
| `replicaCount` | `2` | Number of Bosun pods. |
| `image.repository` | `ghcr.io/flogfr/bosun` | Image to run. |
| `image.tag` | the chart's release, `v<appVersion>` | Image tag. |
| `image.pullPolicy` | `IfNotPresent` | Image pull policy. |
| `imagePullSecrets` | `[]` | Secrets to pull the image. |
| `serviceAccount.create` | `true` | Create the ServiceAccount. |
| `serviceAccount.name` | release full name | Name of the ServiceAccount. |
| `serviceAccount.annotations` | `{}` | Annotations, for example `eks.amazonaws.com/role-arn`. |
| `rbac.create` | `true` | Create the impersonation ClusterRole and its binding. Set `false` when Bosun fronts another cluster. |
| `service.type` | `ClusterIP` | Service type. |
| `service.port` | `443` | Service port. |
| `service.annotations` | `{}` | Service annotations, for example for a cloud load balancer. |
| `resources` | 50m CPU, 64Mi memory requested; 128Mi memory limit | Container resources. |
| `env` | `[]` | Extra environment variables, for example `AWS_REGION`. |
| `extraVolumes`, `extraVolumeMounts` | `[]` | Extra volumes, for example the CA and token of another cluster. |
| `nameOverride`, `fullnameOverride` | `""` | Names of the objects. |
| `podAnnotations`, `podLabels` | `{}` | Extra metadata on the pods. |
| `nodeSelector`, `tolerations`, `affinity`, `topologySpreadConstraints`, `priorityClassName` | empty | Pod scheduling. |

## Upgrade and uninstall

```sh
VERSION=v0.2.0
helm upgrade bosun \
  "https://github.com/FlogFr/bosun/releases/download/$VERSION/bosun-${VERSION#v}.tgz" \
  --namespace bosun --values values.yaml
helm uninstall bosun --namespace bosun
```

Read the release notes before you upgrade: see [Versions](releases.md#versions).

On `SIGTERM`, a pod stops being ready, stops accepting connections and gives
requests in progress up to 25 seconds to finish, so a rolling upgrade does not
cut short requests. Long `watch`, `exec` and `logs -f` sessions are closed at
the end of the 25 seconds; `kubectl` restarts watches on its own.
