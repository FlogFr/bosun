# Glossary

Specs, docs and code use these terms with exactly these meanings. Add a term
here before using a new concept in a spec.

| Term | Meaning |
|------|---------|
| **Bosun** | The gateway described by these specs. |
| **Client** | A program that sends Kubernetes API requests through Bosun (`kubectl`, CI job, controller, dashboard). |
| **User** | The person or workload on whose behalf a client acts, as identified by the IdP. |
| **Groups** | The group memberships of a user, as asserted by the IdP or resolved by Bosun. |
| **Identity provider (IdP)** | An OIDC provider that authenticates users, such as Keycloak or Google. |
| **ID token** | The OIDC JSON Web Token that a client presents to Bosun as a bearer token. |
| **Upstream** | The Kubernetes API server to which Bosun forwards requests. |
| **Administrator** | A person who installs, configures and operates Bosun. |
| **Audit event** | One structured record of one request handled by Bosun: who, what, when, result. |
| **Audit sink** | A destination that receives audit events. |
| **Trace** | The OpenTelemetry spans that describe one request through Bosun. |
| **Credential** | Any secret that proves identity: token, password, cookie, client secret, private key. |
| **Kubernetes username** | The username that Bosun derives from an ID token, prefix included, and sends to the upstream through impersonation. |
| **Kubernetes groups** | The groups that Bosun derives from an ID token, prefixes included, and sends to the upstream through impersonation. |
| **Impersonation** | The Kubernetes API mechanism (`Impersonate-User` and `Impersonate-Group` headers) by which Bosun asks the upstream to process a request as the user. |
| **Signing keys** | The public keys that an IdP publishes (JWKS) to verify the signature of its ID tokens. |
| **Upstream credential** | The credential that Bosun uses to authenticate itself to the upstream: a service account token, a client certificate or an EKS token. |
| **EKS token** | A bearer token for Amazon EKS, prefixed with `k8s-aws-v1.`, derived from AWS credentials and accepted for 15 minutes. |
| **Gateway listener** | The HTTPS address where clients send Kubernetes API requests to Bosun. |
| **Health listener** | The HTTP address where Bosun answers health checks (`/healthz`, `/readyz`). |
| **Request log line** | The JSON log line that Bosun writes for each request on the gateway listener. It is an operational log, not an audit event. |
| **Refuse to start** | Print the error to standard error and exit with code `1` without serving (CLI-005). |
| **Release** | A numbered version of Bosun (`v<major>.<minor>.<patch>`), published from one commit of `main` with its binaries, container image and Helm chart. |
| **Release pipeline** | The automated workflow that checks each commit of `main` and publishes its release. |
