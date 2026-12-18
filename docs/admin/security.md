# Security

Bosun is a security boundary: it decides who each request comes from. Read
this page before you put it in front of a cluster.

## Bosun's credential is as powerful as a cluster administrator

Bosun tells the API server who the user is with Kubernetes impersonation. Its
credential has the `impersonate` verb on every user and every group. Bosun
itself refuses names that start with `system:`, but the **credential**, used
outside Bosun, could act as any user or group, `system:masters` included.

Protect it like an administrator credential:

- Run Bosun in its own namespace, and let only cluster administrators read its
  Secrets, `exec` into its pods or change its Deployment and ServiceAccount.
- Outside a cluster, make the credential files readable by Bosun's user only.
- Prefer credentials you can revoke or that expire: a client certificate, a
  short-lived token, or an IAM role.

## Close the other ways in

Bosun only protects the requests that go through it. Users who can still
reach the API server directly, with other credentials, bypass its
authentication and its logs.

- **Network**: let only Bosun reach the API server, for example with a
  firewall on Talos control plane nodes, or with a private EKS endpoint, or
  with public access restricted to Bosun's outbound addresses:

    ```sh
    aws eks update-cluster-config --name production \
      --resources-vpc-config endpointPublicAccess=true,publicAccessCidrs=203.0.113.20/32
    ```

- **Credentials**: remove the kubeconfigs, client certificates and tokens
  that users received before. Keep a break-glass administrator credential in
  a safe place.

## What Bosun enforces

- **Fail closed**: a request without a valid ID token is refused with `401`,
  and is never forwarded.
- **Full token validation**: signature against the IdP's published keys,
  allowed algorithms only (never `none` nor HMAC), issuer, audience, expiry
  and "not before", with 30 seconds of clock tolerance.
- **Bosun alone sets identity**: a request with an `Impersonate-*` header is
  refused with `403`. Bosun removes the client's `Authorization`, `Cookie` and
  `X-Remote-*` headers before forwarding, and replaces `X-Forwarded-For`.
- **Reserved names**: Bosun refuses user names and groups that start with
  `system:`, and refuses to start with a prefix that does.
- **Verified emails**: with the default `usernameClaim: email`, a token whose
  `email_verified` is not `true` is refused.
- **Google**: Bosun refuses to start without `hostedDomains`, so that only
  your Workspace accounts can log in.
- **TLS everywhere**: clients connect with TLS 1.2 or later. Bosun reaches the
  IdPs and the API server over HTTPS only, and verifies their certificates.
  There is no option to skip verification.
- **No secrets in logs**: tokens, credentials and query strings are never
  logged.
- **Bounded resources**: at most `limits.maxInFlightRequests` requests in
  progress, request headers of at most 1 MiB, and 10 seconds to send them.

## Hardening checklist

- [ ] Bosun runs in its own namespace, with access to it limited to
      administrators.
- [ ] Only Bosun can reach the API server.
- [ ] Old user credentials are revoked.
- [ ] Each IdP's `usernamePrefix` and `groupsPrefix` keep their default, or
      are unique: two IdPs must not produce the same names.
- [ ] Google is configured with `hostedDomains`, and Keycloak verifies emails.
- [ ] The health port is not exposed outside the cluster or host.
- [ ] RoleBindings grant users only what they need.
