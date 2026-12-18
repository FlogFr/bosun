# Connect a Talos cluster

Bosun works with Talos Linux clusters like with any Kubernetes cluster. It
runs either **in** the Talos cluster, or **outside** it and connects to its
API server.

## Bosun in the Talos cluster

Install the Helm chart in the cluster: see [Install with Helm](install-helm.md).
Leave `config.upstream` empty: Bosun uses its service account, and the chart
grants it the right to impersonate users and groups.

The chart's pod complies with the `restricted` Pod Security Standard, so it
runs under the Pod Security admission defaults of Talos.

## Bosun outside the Talos cluster

Bosun needs three things from the cluster: the API server's address, the CA
that signs its certificate, and a credential with the right to impersonate.

### 1. Find the API server address and CA

The address is the control plane endpoint of your Talos machine
configuration (`cluster.controlPlane.endpoint`), for example
`https://203.0.113.10:6443`. With `talosctl`:

```sh
talosctl kubeconfig --nodes 203.0.113.11 ./admin.kubeconfig
kubectl --kubeconfig ./admin.kubeconfig config view --raw \
  -o jsonpath='{.clusters[0].cluster.server}'
kubectl --kubeconfig ./admin.kubeconfig config view --raw \
  -o jsonpath='{.clusters[0].cluster.certificate-authority-data}' | base64 -d > ca.crt
```

Do not give Bosun the administrator credential of this kubeconfig: create
one for Bosun alone, below.

### 2. Grant Bosun the right to impersonate

```yaml
# bosun-rbac.yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: bosun-impersonator
rules:
  - apiGroups: [""]
    resources: [users, groups]
    verbs: [impersonate]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: bosun-impersonator
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: bosun-impersonator
subjects:
  - kind: ServiceAccount
    name: bosun
    namespace: bosun
  - apiGroup: rbac.authorization.k8s.io
    kind: User
    name: bosun
```

```sh
kubectl --kubeconfig ./admin.kubeconfig create namespace bosun
kubectl --kubeconfig ./admin.kubeconfig -n bosun create serviceaccount bosun
kubectl --kubeconfig ./admin.kubeconfig apply -f bosun-rbac.yaml
```

The binding names both a ServiceAccount and a user `bosun`: keep the one of
the credential you choose next.

### 3. Create Bosun's credential

=== "Service account token"

    ```yaml
    # bosun-token.yaml
    apiVersion: v1
    kind: Secret
    metadata:
      name: bosun-token
      namespace: bosun
      annotations:
        kubernetes.io/service-account.name: bosun
    type: kubernetes.io/service-account-token
    ```

    ```sh
    kubectl --kubeconfig ./admin.kubeconfig apply -f bosun-token.yaml
    kubectl --kubeconfig ./admin.kubeconfig -n bosun get secret bosun-token \
      -o jsonpath='{.data.token}' | base64 -d > token
    ```

    This token does not expire: delete the Secret to revoke it. To use
    short-lived tokens instead, write a new one to the file regularly, for
    example with `kubectl create token bosun --duration=24h`: Bosun reads the
    file again within a minute.

    ```yaml
    upstream:
      server: https://203.0.113.10:6443
      caFile: /etc/bosun/upstream/ca.crt
      tokenFile: /etc/bosun/upstream/token
    ```

=== "Client certificate"

    ```sh
    openssl ecparam -genkey -name prime256v1 -noout -out bosun.key
    openssl req -new -key bosun.key -subj "/CN=bosun" -out bosun.csr
    cat <<EOF | kubectl --kubeconfig ./admin.kubeconfig apply -f -
    apiVersion: certificates.k8s.io/v1
    kind: CertificateSigningRequest
    metadata:
      name: bosun
    spec:
      request: $(base64 < bosun.csr | tr -d '\n')
      signerName: kubernetes.io/kube-apiserver-client
      expirationSeconds: 31536000
      usages: [client auth]
    EOF
    kubectl --kubeconfig ./admin.kubeconfig certificate approve bosun
    kubectl --kubeconfig ./admin.kubeconfig get csr bosun \
      -o jsonpath='{.status.certificate}' | base64 -d > bosun.crt
    ```

    The certificate names the user `bosun` and is valid for one year at
    most. Before it expires, issue a new one the same way and replace both
    files: Bosun uses them within a minute, without restart.

    ```yaml
    upstream:
      server: https://203.0.113.10:6443
      caFile: /etc/bosun/upstream/ca.crt
      clientCertificateFile: /etc/bosun/upstream/bosun.crt
      clientKeyFile: /etc/bosun/upstream/bosun.key
    ```

### 4. Run Bosun

Put the files where the configuration names them, then run Bosun in another
cluster with the Helm chart (set `rbac.create: false`, and mount the files
with `extraVolumes` and `extraVolumeMounts`), or on a host: see
[Run outside a cluster](outside-cluster.md).

Finally, make sure users can no longer reach the API server directly: see
[Security](security.md).
