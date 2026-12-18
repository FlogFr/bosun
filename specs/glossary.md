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
