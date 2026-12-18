# Configuration reference

Bosun reads one YAML file, named with `--config`:

```sh
bosun --config /etc/bosun/config.yaml
```

Bosun reads the file once, at start. To apply a change, restart Bosun (the
Helm chart does it for you when the configuration changes). If the file cannot
be read, has a key Bosun does not know, or has a missing or invalid value,
Bosun prints every problem to standard error and exits with code `1`, without
serving anything.

Certificate, key, token and CA **files** named in the configuration are
different: Bosun watches them and uses their new content within 60 seconds,
without restart. This lets cert-manager, Kubernetes or your own tooling renew
them in place.

## Complete example

```yaml
listen:
  address: ":8443"
  tlsCertFile: /etc/bosun/tls/tls.crt
  tlsKeyFile: /etc/bosun/tls/tls.key
health:
  address: ":8081"
limits:
  maxInFlightRequests: 1000
identityProviders:
  - name: keycloak
    issuerURL: https://sso.example.com/realms/acme
    clientID: kubernetes
  - name: google
    issuerURL: https://accounts.google.com
    clientID: 123456789012-abcdef.apps.googleusercontent.com
    hostedDomains: [example.com]
upstream:
  server: https://203.0.113.10:6443
  caFile: /etc/bosun/upstream/ca.crt
  tokenFile: /etc/bosun/upstream/token
```

## `listen`: the gateway listener

Clients (`kubectl`) connect here, over HTTPS only, TLS 1.2 or later.

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| `listen.address` | string | `:8443` | Address and port to listen on, `host:port`. An empty host listens on every interface. |
| `listen.tlsCertFile` | string | required | PEM file with the server certificate, followed by its intermediate certificates. |
| `listen.tlsKeyFile` | string | required | PEM file with the certificate's private key. |

```yaml
listen:
  address: ":8443"
  tlsCertFile: /etc/bosun/tls/tls.crt
  tlsKeyFile: /etc/bosun/tls/tls.key
```

## `health`: the health listener

Plain HTTP, no authentication. Do not expose it outside the cluster or host.

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| `health.address` | string | `:8081` | Address of the health checks: `GET /healthz` (Bosun runs) and `GET /readyz` (Bosun can serve requests). |

```yaml
health:
  address: "127.0.0.1:8081"
```

## `limits`

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| `limits.maxInFlightRequests` | integer | `1000` | Most requests in progress at once, long-running ones included (`watch`, `exec`, `logs -f`). Bosun answers further requests with `429 Too Many Requests` and `Retry-After: 1`. |

```yaml
limits:
  maxInFlightRequests: 2000
```

## `identityProviders`: who can log in

A list of trusted OpenID Connect identity providers (IdPs). At least one is
required. Bosun picks the IdP of each request by the token's issuer.

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| `name` | string | required | Short name of the IdP: lowercase letters, digits and `-`, up to 63 characters. Appears in logs and in the default prefixes. Unique. |
| `issuerURL` | string | required | Issuer URL of the IdP, `https://` only. Must equal the `iss` claim of its tokens. Unique. |
| `clientID` | string | required | Client ID of the login application at the IdP. Bosun accepts a token only if its audience (`aud`) contains it. |
| `caFile` | string | system CAs | PEM file of the CA that signs the IdP's HTTPS certificate, for an IdP with a private certificate. |
| `signingAlgorithms` | list of strings | `[RS256]` | Token signature algorithms to accept, among `RS256`, `RS384`, `RS512`, `PS256`, `PS384`, `PS512`, `ES256`, `ES384`, `ES512` and `EdDSA`. |
| `usernameClaim` | string | `email` | Claim that holds the user's name. With `email`, Bosun also requires `email_verified: true`. |
| `usernamePrefix` | string | `<name>:` | Text put before the user name, to tell users of different IdPs apart. `""` for none. Must not start with `system:`. |
| `groupsClaim` | string | `groups` | Claim that holds the user's groups: a string or a list of strings. A token without it gives a user with no group. |
| `groupsPrefix` | string | `<name>:` | Text put before each group. `""` for none. Must not start with `system:`. |
| `hostedDomains` | list of strings | none | Google Workspace domains whose users may log in, checked against the `hd` claim. Required when `issuerURL` is `https://accounts.google.com`. |

```yaml
identityProviders:
  - name: keycloak
    issuerURL: https://sso.example.com/realms/acme
    clientID: kubernetes
    caFile: /etc/bosun/keycloak-ca.crt
    usernameClaim: email
    groupsClaim: groups
```

With this example, Alice of the Keycloak group `developers` reaches Kubernetes
as the user `keycloak:alice@example.com` in the group `keycloak:developers`.
Write your RoleBindings for these names.

Bosun refuses any token whose user name or group starts with `system:`, the
names Kubernetes reserves for itself.

For each IdP, Bosun fetches `<issuerURL>/.well-known/openid-configuration`
at start, then the signing keys it points to. It fetches them again every
hour, and when a token names a key Bosun does not know, at most once every
10 seconds. See [Keycloak](keycloak.md) and [Google](google.md).

## `upstream`: the Kubernetes API server

Where Bosun forwards requests, and how it authenticates there.

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| `upstream.server` | string | the cluster Bosun runs in | URL of the API server, `https://` only. Leave it unset to forward to the cluster of Bosun's pod, with the pod's service account. |
| `upstream.caFile` | string | system CAs | PEM file of the CA that signs the API server's certificate. Only with `upstream.server`. |
| `upstream.tokenFile` | string | none | File with the bearer token Bosun authenticates with, for example a service account token. |
| `upstream.clientCertificateFile` | string | none | PEM file of the client certificate Bosun authenticates with. Goes with `upstream.clientKeyFile`. |
| `upstream.clientKeyFile` | string | none | PEM file of the client certificate's private key. |
| `upstream.eks.clusterName` | string | none | Name of an Amazon EKS cluster: Bosun authenticates with AWS credentials. |
| `upstream.eks.region` | string | AWS default | AWS region of the EKS cluster. Defaults to the region of the AWS configuration (`AWS_REGION`, profile). |

With `upstream.server` set, set **exactly one** of `upstream.tokenFile`,
`upstream.clientCertificateFile` (with `upstream.clientKeyFile`) or
`upstream.eks`. Without `upstream.server`, set none of the `upstream` keys.

=== "In the cluster"

    ```yaml
    # Nothing to set: Bosun uses its pod's service account.
    upstream: {}
    ```

=== "Token"

    ```yaml
    upstream:
      server: https://203.0.113.10:6443
      caFile: /etc/bosun/upstream/ca.crt
      tokenFile: /etc/bosun/upstream/token
    ```

=== "Client certificate"

    ```yaml
    upstream:
      server: https://203.0.113.10:6443
      caFile: /etc/bosun/upstream/ca.crt
      clientCertificateFile: /etc/bosun/upstream/bosun.crt
      clientKeyFile: /etc/bosun/upstream/bosun.key
    ```

=== "Amazon EKS"

    ```yaml
    upstream:
      server: https://0123456789ABCDEF0123456789ABCDEF.gr7.eu-west-1.eks.amazonaws.com
      caFile: /etc/bosun/upstream/ca.crt
      eks:
        clusterName: production
        region: eu-west-1
    ```

Whatever the method, Bosun's identity at the API server needs the right to
impersonate users and groups: see [Talos](talos.md) and
[Amazon EKS](eks.md).

## Command line

| Flag | Description |
|------|-------------|
| `--config <file>` | Configuration file to read. Required to serve. |
| `--version` | Print the version and exit. |
| `--help`, `-h` | Print the usage and exit. |

Exit codes: `0` after a clean stop (`SIGTERM` or `SIGINT`), `1` when the
configuration is invalid or Bosun cannot start, `2` for a usage error.
