# Bosun

![Bosun logo: a brass boatswain's call on a navy badge](assets/logo.svg){ width="120" }

Bosun is an open-source gateway for the Kubernetes API. It sits between your
clients (`kubectl`, CI jobs, dashboards) and the Kubernetes API server, and makes
sure every request is:

- **authenticated** with your OIDC identity provider (Keycloak, Google, …),
- **logged, traced and audited** with the real user identity,
- **forwarded** to the Kubernetes API, where Kubernetes RBAC still applies.

!!! warning "Early development"
    Bosun is in early development. Authentication with Keycloak, Google and
    other OIDC providers, request logs and the Helm chart are available; audit
    events and traces are not yet.

## Where to start

- **You use a cluster through Bosun** → [User guide](user/index.md)
- **You install and operate Bosun** → [Administrator guide](admin/index.md)
