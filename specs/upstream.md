---
prefix: UPSTR
title: Upstream connection
status: active
---

# Upstream connection

**Goal:** Bosun reaches the API server of one cluster (Talos, Amazon EKS or
any conformant Kubernetes) from inside or outside that cluster, with its own
least-privilege upstream credential.

## Scope

- In: the upstream address, TLS trust, the upstream credential (service
  account token, token file, client certificate, EKS token) and its renewal.
- Out:
  - Several upstreams behind one Bosun (ADR-0005).
  - kubeconfig files and kubectl `exec` credential plugins: the administrator
    gives the server, CA and credential explicitly.
  - Finding an EKS cluster's endpoint and CA through the AWS API.
  - AWS settings other than the AWS default credential chain and the region.

## Requirements

### In the cluster

- **UPSTR-001** Where `upstream.server` is not set, Bosun shall forward requests to the API server of the cluster it runs in, with its pod's service account token, trusting the cluster CA.
- **UPSTR-002** If `upstream.server` is not set and Bosun does not run in a Kubernetes pod, then Bosun shall refuse to start.

### Outside the cluster

- **UPSTR-003** Where `upstream.server` is set, Bosun shall forward requests to that URL.
- **UPSTR-004** If `upstream.server` is set and does not start with `https://`, then Bosun shall refuse to start.
- **UPSTR-005** Where `upstream.server` is set, Bosun shall verify the upstream's certificate against `upstream.caFile`, or against the system CAs where `upstream.caFile` is not set.
- **UPSTR-006** If `upstream.server` is set and not exactly one of `upstream.tokenFile`, `upstream.clientCertificateFile` or `upstream.eks` is set, then Bosun shall refuse to start.
- **UPSTR-007** Where `upstream.tokenFile` is set, Bosun shall authenticate to the upstream with the bearer token read from that file.
- **UPSTR-008** Where `upstream.clientCertificateFile` is set, Bosun shall authenticate to the upstream with that TLS client certificate and the private key in `upstream.clientKeyFile`.
- **UPSTR-009** When a token, certificate, private key or CA file used for the upstream changes, Bosun shall use its new content within `60 s`, without restart.

### Amazon EKS

- **UPSTR-010** Where `upstream.eks.clusterName` is set, Bosun shall authenticate to the upstream with an EKS token for that cluster, signed with the credentials of the AWS default credential chain.
- **UPSTR-011** Where `upstream.eks` is set, Bosun shall sign the EKS token for the AWS region `upstream.eks.region`, or for the region of the AWS default configuration where it is not set.
- **UPSTR-012** Where `upstream.eks` is set, Bosun shall generate a new EKS token at most `14 min` after it generated the previous one.

### Failures

- **UPSTR-013** If Bosun cannot obtain its upstream credential (unreadable file, no AWS credentials), then Bosun shall respond to requests with `503 Service Unavailable`.

## Examples

```yaml
# Talos (or any cluster), Bosun outside the cluster, service account token
upstream:
  server: https://talos-cp.example.com:6443
  caFile: /etc/bosun/upstream/ca.crt
  tokenFile: /etc/bosun/upstream/token
```

```yaml
# Amazon EKS, Bosun outside the cluster, AWS credentials from the environment
upstream:
  server: https://ABCDEF0123456789.gr7.eu-west-1.eks.amazonaws.com
  caFile: /etc/bosun/upstream/ca.crt
  eks:
    clusterName: prod
    region: eu-west-1
```

Inside the cluster, on Talos, EKS or any other distribution, `upstream` is
left out.

## Open questions

## Related

- ADR-0005 (impersonation, one Bosun per cluster), ADR-0007 (EKS with the AWS
  SDK).
- HELM-001: the upstream credential needs only the `impersonate` verb.
- UPSTR-009 also covers the in-cluster service account token, which the
  kubelet rotates.
- UPSTR-012: EKS accepts a token for 15 minutes after it is signed.
