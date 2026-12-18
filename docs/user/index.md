# User guide

This guide is for people who reach Kubernetes clusters through Bosun.

Bosun checks who you are with your organization's single sign-on (Keycloak,
Google or another OpenID Connect provider), then forwards your `kubectl`
commands to the cluster **as you**. Kubernetes permissions (RBAC) then decide
what you may do, exactly as if you were connected to the cluster directly.

- [Log in with kubectl](login.md): install the login plugin and set up your
  kubeconfig, once per machine.
- [Fix access errors](errors.md): what each error message means and what to
  do about it.

## What changes for you

- You log in with your usual company account, in your browser. You never
  handle a cluster certificate or a long-lived token.
- Your name in Kubernetes carries a prefix that names your identity provider,
  for example `keycloak:alice@example.com`. Your groups carry the same prefix,
  for example `keycloak:developers`.
- `kubectl --as` and `kubectl --as-group` are refused: Bosun alone decides who
  you are.
- Everything else works as usual, including `kubectl exec`, `logs -f`,
  `port-forward` and `get --watch`.
