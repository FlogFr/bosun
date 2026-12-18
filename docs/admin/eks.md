# Connect an Amazon EKS cluster

Bosun runs either **in** the EKS cluster, or **outside** it and authenticates
to it with AWS credentials, like `aws eks get-token` does.

## Bosun in the EKS cluster

Install the Helm chart in the cluster: see [Install with Helm](install-helm.md).
Leave `config.upstream` empty: Bosun uses its service account, and the chart
grants it the right to impersonate users and groups.

To expose Bosun with a Network Load Balancer of the AWS Load Balancer
Controller, which passes TLS through to Bosun:

```yaml
service:
  type: LoadBalancer
  annotations:
    service.beta.kubernetes.io/aws-load-balancer-type: external
    service.beta.kubernetes.io/aws-load-balancer-nlb-target-type: ip
    service.beta.kubernetes.io/aws-load-balancer-scheme: internet-facing
```

## Bosun outside the EKS cluster

Bosun signs an EKS token with the AWS credentials it finds, renews it every
10 minutes, and sends it to the API server. EKS maps the IAM identity to a
Kubernetes user, which needs the right to impersonate.

### 1. Choose Bosun's IAM identity

Bosun reads AWS credentials like the AWS CLI, in this order:

- the environment variables `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY`,
- the shared files `~/.aws/config` and `~/.aws/credentials` (`AWS_PROFILE`),
- a web identity token (`AWS_ROLE_ARN` and `AWS_WEB_IDENTITY_TOKEN_FILE`), as
  set by IAM roles for service accounts in another EKS cluster,
- EKS Pod Identity, ECS task roles and EC2 instance profiles.

Prefer an IAM role, for example `arn:aws:iam::111122223333:role/bosun`. It
needs **no IAM policy**: the EKS token is a signed `sts:GetCallerIdentity`
request, which every identity may make.

### 2. Map the IAM role to a Kubernetes user

With access entries (cluster authentication mode `API` or
`API_AND_CONFIG_MAP`):

```sh
aws eks create-access-entry --cluster-name production \
  --principal-arn arn:aws:iam::111122223333:role/bosun --username bosun
```

With the `aws-auth` ConfigMap only, add the role to its `mapRoles` with the
user name `bosun`.

Do not associate an access policy: the next step grants Bosun the only right
it needs.

### 3. Grant Bosun the right to impersonate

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
  - apiGroup: rbac.authorization.k8s.io
    kind: User
    name: bosun
```

```sh
kubectl apply -f bosun-rbac.yaml
```

### 4. Find the API server address and CA

```sh
aws eks describe-cluster --name production --query cluster.endpoint --output text
aws eks describe-cluster --name production \
  --query cluster.certificateAuthority.data --output text | base64 -d > ca.crt
```

### 5. Configure Bosun

```yaml
upstream:
  server: https://0123456789ABCDEF0123456789ABCDEF.gr7.eu-west-1.eks.amazonaws.com
  caFile: /etc/bosun/upstream/ca.crt
  eks:
    clusterName: production
    region: eu-west-1
```

`region` defaults to the region of the AWS configuration (`AWS_REGION`, or
the profile's region).

If Bosun cannot get AWS credentials, it logs `cannot generate an EKS token`
with the cause, reports not ready on `/readyz`, and answers requests with
`503 Service Unavailable`.

### Example: Bosun in another EKS cluster

Bosun runs in a management cluster with an IAM role for its service account,
and fronts the cluster `production`:

```sh
kubectl -n bosun create configmap production-ca --from-file=ca.crt
```

```yaml
# values.yaml
tls:
  secretName: bosun-tls
rbac:
  create: false
serviceAccount:
  annotations:
    eks.amazonaws.com/role-arn: arn:aws:iam::111122223333:role/bosun
config:
  identityProviders:
    - name: keycloak
      issuerURL: https://sso.example.com/realms/acme
      clientID: kubernetes
  upstream:
    server: https://0123456789ABCDEF0123456789ABCDEF.gr7.eu-west-1.eks.amazonaws.com
    caFile: /etc/bosun/upstream/ca.crt
    eks:
      clusterName: production
      region: eu-west-1
extraVolumes:
  - name: upstream
    configMap:
      name: production-ca
extraVolumeMounts:
  - name: upstream
    mountPath: /etc/bosun/upstream
    readOnly: true
```

Finally, make sure users can no longer reach the API server directly: see
[Security](security.md).
