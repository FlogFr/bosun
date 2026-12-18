# Connect Keycloak

Bosun trusts the ID tokens that Keycloak issues for one **client** of your
realm. Users log in to that client with kubelogin, in their browser.

## 1. Create the client

In the Keycloak admin console, in your realm (here `acme`):

1. **Clients** → **Create client**.
2. **Client type**: `OpenID Connect`. **Client ID**: `kubernetes`. **Next**.
3. **Client authentication**: off (a public client: kubelogin keeps no
   secret). **Standard flow**: on. Optionally **OAuth 2.0 Device
   Authorization Grant**: on, for users without a browser. **Next**.
4. **Valid redirect URIs**: `http://localhost:8000` and
   `http://localhost:18000` (kubelogin listens on one of them). **Save**.

## 2. Send the groups in the token

1. Open the client `kubernetes` → **Client scopes** → `kubernetes-dedicated`.
2. **Configure a new mapper** → **Group Membership**.
3. **Name**: `groups`. **Token Claim Name**: `groups`. **Full group path**:
   off, so that the group `/developers` arrives as `developers`.
   **Add to ID token**: on. **Save**.

## 3. Make sure emails are verified

Bosun uses the `email` claim as the user name, and refuses a token whose
`email_verified` is not `true`: anyone can type an unverified address.

- Users from a directory (LDAP, Active Directory): in **User federation**,
  turn on **Trust Email** for the provider.
- Local users: in **Users**, set **Email verified** on, or turn on **Verify
  email** in **Realm settings** → **Login**.

## 4. Configure Bosun

```yaml
identityProviders:
  - name: keycloak
    issuerURL: https://sso.example.com/realms/acme
    clientID: kubernetes
    # Only if Keycloak's HTTPS certificate comes from a private CA:
    # caFile: /etc/bosun/keycloak-ca.crt
```

The issuer URL is the realm URL: open
`https://sso.example.com/realms/acme/.well-known/openid-configuration` and
copy its `issuer` value. Bosun must reach this URL at start.

Users of this IdP reach Kubernetes as `keycloak:<email>`, in the groups
`keycloak:<group>`.

## 5. Give users their kubeconfig

Give users the issuer URL and the client ID, and point them to
[Log in with kubectl](../user/login.md).

## Troubleshooting

| Symptom | Cause |
|---------|-------|
| Bosun logs `cannot fetch the signing keys of the identity provider` with `the document's issuer "…" is not the configured issuerURL "…"` | `issuerURL` differs from the `issuer` of the discovery document, often by a trailing `/` or the host name. |
| Users get `token email is not verified (email_verified)` | See step 3. |
| Users have no group | The mapper of step 2 is missing, or **Add to ID token** is off. |
| Groups look like `keycloak:/developers` | **Full group path** is on. |
