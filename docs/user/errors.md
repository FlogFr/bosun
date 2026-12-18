# Fix access errors

When Bosun refuses a request, its message starts with `Bosun:`. A message
without this prefix comes from the Kubernetes cluster itself.

## You must be logged in to the server

```text
error: You must be logged in to the server (Bosun: <reason>)
```

Bosun could not check who you are. The reason says why:

| Reason | What to do |
|--------|------------|
| `missing bearer token` | Your kubeconfig sends no login. Check the `users` entry of your context: see [Log in with kubectl](login.md). |
| `malformed token` | Your kubeconfig sends something that is not an ID token, for example a cluster token. Use the kubelogin configuration of [Log in with kubectl](login.md). |
| `token expired` | Run `kubectl oidc-login clean`, then your command again. If it comes back right away, check that your computer's clock is right. |
| `token not valid yet (nbf)` | Your computer's clock is late. Set it right, then try again. |
| `token issuer "…" is not trusted` | The `--oidc-issuer-url` of your kubeconfig is not one that Bosun trusts. Ask your administrator for the right one. |
| `token audience does not include the client ID of identity provider "…"` | The `--oidc-client-id` of your kubeconfig is wrong. Ask your administrator for the right one. |
| `token email is not verified (email_verified)` | Your account's email address is not verified at the identity provider. Ask your identity provider's administrator to verify it. |
| `token hosted domain (hd) is not allowed` | You logged in with a Google account outside your organization. Run `kubectl oidc-login clean`, then log in with your work account. |
| `token claim "…" is missing, empty or not a string` | Your account lacks the attribute that Bosun uses as your name. Ask your administrator. |
| `token claim "…" is neither a string nor a list of strings` | The identity provider sends your groups in a form Bosun does not read. Ask your administrator. |
| `Kubernetes username starts with "system:"`, `Kubernetes group starts with "system:"` | Names starting with `system:` are reserved for Kubernetes. Ask your administrator. |
| `invalid token signature`, `token signing algorithm "…" is not allowed`, `malformed token claims` | The token is damaged or comes from the wrong place. Run `kubectl oidc-login clean`, log in again, and tell your administrator if it persists. |

## Forbidden

```text
Error from server (Forbidden): Bosun: impersonation (kubectl --as, --as-group) is not supported through Bosun
```

You used `kubectl --as` or `--as-group`, or your kubeconfig sets `as:` or
`as-groups:` in its `users` entry. Remove them: Bosun alone decides who you
are.

```text
Error from server (Forbidden): pods is forbidden: User "keycloak:alice@example.com" cannot list resource "pods" in API group "" in the namespace "payments"
```

This one comes from Kubernetes: you are logged in, but your user and your
groups have no right to do this. Ask your administrator for access, and give
them the user name of the message. `kubectl auth whoami` shows your user and
your groups.

## Service unavailable

```text
Error from server (ServiceUnavailable): Bosun: the signing keys of identity provider "keycloak" are not available yet
```

Bosun cannot reach your identity provider. Try again in a minute. If it lasts,
tell your administrator.

```text
Error from server (ServiceUnavailable): Bosun: no credential for the Kubernetes API server
```

Bosun is not able to authenticate to the cluster. Tell your administrator.

## Cannot reach the Kubernetes API server

```text
Error from server: Bosun: cannot reach the Kubernetes API server
```

Bosun is up but cannot connect to the cluster. Try again in a minute. If it
lasts, tell your administrator.

## Too many requests

```text
Error from server (TooManyRequests): Bosun: too many requests in progress, retry later
```

Bosun is busy. `kubectl` retries on its own; if you see this message, wait a
moment and run your command again.
