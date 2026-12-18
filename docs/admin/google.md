# Connect Google

Bosun trusts the ID tokens that Google issues for one OAuth client of your
Google Cloud project. Users log in with their Google Workspace account.

## 1. Create the OAuth client

In the [Google Cloud console](https://console.cloud.google.com/), in a project
of your organization:

1. **APIs & Services** → **OAuth consent screen**: set **User type** to
   **Internal**, so that only accounts of your Workspace organization can log
   in.
2. **APIs & Services** → **Credentials** → **Create credentials** → **OAuth
   client ID**.
3. **Application type**: **Desktop app**. **Name**: `Kubernetes`. **Create**.
4. Note the **Client ID** and the **Client secret**.

Google requires the client secret of a desktop application, but does not treat
it as a secret: it is shared with every user, in their kubeconfig. It does not
give access to the cluster on its own.

## 2. Configure Bosun

```yaml
identityProviders:
  - name: google
    issuerURL: https://accounts.google.com
    clientID: 123456789012-abcdef.apps.googleusercontent.com
    hostedDomains: [example.com]
```

`hostedDomains` is required: it lists the Workspace domains whose accounts may
log in. Without it, any Google account in the world could log in, and get the
rights that Kubernetes gives to every authenticated user. Bosun refuses to
start without it.

Bosun does not need the client secret.

## 3. Grant rights to users

Google ID tokens carry no groups. Users of this IdP reach Kubernetes as
`google:<email>`, with no group other than `system:authenticated`, so bind
roles to users:

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: alice-edit
  namespace: payments
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: edit
subjects:
  - apiGroup: rbac.authorization.k8s.io
    kind: User
    name: google:alice@example.com
```

To manage access by group, connect Google Workspace to Keycloak (or another
IdP that emits groups) and connect Bosun to that IdP instead.

## 4. Give users their kubeconfig

Give users the client ID and the client secret, and point them to
[Log in with kubectl](../user/login.md).

## Troubleshooting

| Symptom | Cause |
|---------|-------|
| Users get `token hosted domain (hd) is not allowed` | They logged in with a personal account or an account of another domain. |
| Users get `token claim "email" is missing, empty or not a string` | kubelogin did not ask for the `email` scope: add `--oidc-extra-scope=email`. |
| Users get `token audience does not include the client ID …` | Their kubeconfig uses another OAuth client than `clientID`. |
