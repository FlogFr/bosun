# Log in with kubectl

`kubectl` gets your identity from **kubelogin**, a `kubectl` plugin. The first
time you run a command, kubelogin opens your browser on your organization's
login page. It then keeps your session and renews it in the background, so you
log in again only when your session at the identity provider ends.

## Before you start

You need:

- `kubectl`,
- kubelogin (see below),
- from your administrator:
    - the address of Bosun, for example `https://bosun.example.com`,
    - the **issuer URL** and the **client ID** of your identity provider,
    - for Google only, the **client secret** of the login application (it is
      not a personal secret: everyone in your organization uses the same one),
    - the CA certificate of Bosun, if its certificate is issued by a private
      certificate authority.

## Install kubelogin

=== "krew"

    ```sh
    kubectl krew install oidc-login
    ```

=== "Homebrew"

    ```sh
    brew install kubelogin
    ```

=== "Binary"

    Download the archive for your system from the
    [kubelogin releases](https://github.com/int128/kubelogin/releases), then
    put the binary on your `PATH` under the name `kubectl-oidc_login`.

Check that `kubectl` finds it:

```sh
kubectl oidc-login --help
```

## Set up your kubeconfig

Add a cluster, a user and a context to your kubeconfig (by default
`~/.kube/config`). Replace the example values with the ones your administrator
gave you.

=== "Keycloak"

    ```yaml
    apiVersion: v1
    kind: Config
    clusters:
      - name: production
        cluster:
          server: https://bosun.example.com
          # Only if Bosun uses a private certificate authority:
          # certificate-authority: /path/to/bosun-ca.crt
    users:
      - name: keycloak
        user:
          exec:
            apiVersion: client.authentication.k8s.io/v1
            command: kubectl
            args:
              - oidc-login
              - get-token
              - --oidc-issuer-url=https://sso.example.com/realms/acme
              - --oidc-client-id=kubernetes
              - --oidc-extra-scope=email
            interactiveMode: IfAvailable
    contexts:
      - name: production
        context:
          cluster: production
          user: keycloak
    current-context: production
    ```

=== "Google"

    ```yaml
    apiVersion: v1
    kind: Config
    clusters:
      - name: production
        cluster:
          server: https://bosun.example.com
          # Only if Bosun uses a private certificate authority:
          # certificate-authority: /path/to/bosun-ca.crt
    users:
      - name: google
        user:
          exec:
            apiVersion: client.authentication.k8s.io/v1
            command: kubectl
            args:
              - oidc-login
              - get-token
              - --oidc-issuer-url=https://accounts.google.com
              - --oidc-client-id=123456789012-abcdef.apps.googleusercontent.com
              - --oidc-client-secret=GOCSPX-example
              - --oidc-extra-scope=email
            interactiveMode: IfAvailable
    contexts:
      - name: production
        context:
          cluster: production
          user: google
    current-context: production
    ```

If you already have a kubeconfig, you can add the same entries with
`kubectl config set-cluster`, `kubectl config set-credentials` and
`kubectl config set-context` instead of editing the file.

## Check who you are

```console
$ kubectl auth whoami
ATTRIBUTE   VALUE
Username    keycloak:alice@example.com
Groups      [keycloak:developers system:authenticated]
```

The first command opens your browser. Log in, close the tab, and the command
finishes. If your browser does not open, kubelogin prints the address to open.

The groups come from your identity provider. With Google, you have no group:
your administrator grants rights to your user name instead.

## Without a browser

On a machine without a browser, such as a remote server, Keycloak can let you
log in from another device if your administrator enabled it. Add this
argument to the `args` list:

```yaml
              - --grant-type=device-code
```

kubelogin then prints an address and a code: open the address on any device,
enter the code and log in.

## Log out

```sh
kubectl oidc-login clean
```

This deletes the tokens that kubelogin keeps on your machine. The next command
asks you to log in again.
