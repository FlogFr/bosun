# Logs and health checks

## Logs

Bosun writes its logs to standard output, one JSON object per line. Every line
has `time`, `level` (`INFO`, `WARN` or `ERROR`) and `msg`. Collect them like
the logs of any container: `kubectl logs`, `journalctl`, or your log
pipeline.

Bosun never writes a token, an `Authorization` or `Cookie` header, a private
key or an AWS secret key to its logs. It never writes the query string of a
request either: query strings can carry the commands of `kubectl exec`, and
the secrets typed in them.

These logs are operational logs. They are not an audit trail: a line can be
lost if the process stops abruptly.

### Start

```json
{"time":"2026-12-18T09:00:00.000Z","level":"INFO","msg":"Bosun started","version":"v0.1.0","gateway_address":"[::]:8443","health_address":"[::]:8081","issuers":["https://sso.example.com/realms/acme"],"upstream":"https://203.0.113.10:6443"}
```

On `SIGTERM` or `SIGINT`, Bosun logs `Bosun is shutting down`, and
`closing requests still in progress` with their `count` if some are still
running after 25 seconds.

### One line per request

```json
{"time":"2026-12-18T09:01:12.345Z","level":"INFO","msg":"request","remote_addr":"198.51.100.7:52114","user_agent":"kubectl/v1.37.0 (linux/amd64) kubernetes/abcdef0","method":"GET","path":"/api/v1/namespaces/payments/pods","status":200,"duration_ms":12.4,"idp":"keycloak","user":"keycloak:alice@example.com","groups":["keycloak:developers"]}
```

| Field | Content |
|-------|---------|
| `remote_addr` | Client address and port, as Bosun sees it. |
| `user_agent` | Client's `User-Agent`. |
| `method`, `path` | HTTP method and path, without the query string. |
| `status` | HTTP status sent to the client, whether Bosun or the API server chose it. `499` means the client closed the connection before the response ended. |
| `duration_ms` | Time from the request to the end of the response, in milliseconds. For `watch`, `exec` and `logs -f`, the whole session. |
| `idp`, `user`, `groups` | Identity provider, Kubernetes user name and groups, once the request is authenticated. |
| `error` | Why Bosun refused or could not forward the request, for example `token expired` or the network error towards the API server. |

### Errors with dependencies

| Message | Fields | Meaning |
|---------|--------|---------|
| `cannot fetch the signing keys of the identity provider` | `idp`, `error` | Bosun could not fetch the discovery document or the signing keys. It retries every 10 seconds while it has no keys, and keeps its current keys otherwise. |
| `cannot read the upstream token file`, `cannot read the upstream TLS files`, `cannot use the upstream TLS files` | `upstream`, `error` | A credential or CA file for the API server is missing or invalid. Bosun keeps the last valid content, and retries every 10 seconds. |
| `cannot generate an EKS token` | `upstream`, `error` | Bosun found no AWS credentials, or they are invalid. |
| `cannot load the gateway certificate` | `error` | The certificate or key of `listen` is invalid. Bosun keeps serving the previous one. |

## Health checks

The health listener (`health.address`, default `:8081`) serves plain HTTP
without authentication:

| Endpoint | Answer |
|----------|--------|
| `GET /healthz` | `200 ok` while the process runs. Use it as the liveness probe. |
| `GET /readyz` | `200 ok` once Bosun has the signing keys of every identity provider and its credential for the API server. Otherwise `503`, with the reasons, for example `not ready: no upstream credential`. Also `503` while Bosun shuts down. Use it as the readiness probe. |
