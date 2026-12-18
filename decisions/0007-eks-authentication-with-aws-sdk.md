# ADR-0007: EKS authentication with the AWS SDK for Go v2

- **Status:** proposed
- **Date:** 2026-12-18
- **Specs:** UPSTR-010, UPSTR-011, UPSTR-012

## Context

Outside an EKS cluster, Bosun must authenticate to the EKS API server with an
EKS token: a presigned STS `GetCallerIdentity` request, signed with AWS
credentials. Those credentials come from many sources: environment, profile
files, IRSA, EKS Pod Identity, EC2 instance metadata, SSO.

## Decision

Bosun signs EKS tokens with the AWS SDK for Go v2
(`github.com/aws/aws-sdk-go-v2/config` for the default credential chain and
`service/sts` for presigning).

## Consequences

- Good: every AWS credential source works, as with the AWS CLI, and the SDK
  keeps up with AWS changes.
- Bad / cost: about 15 more modules in the dependency graph, and +2.8 MB on
  the stripped amd64 binary (measured). The image stays far below PERF-006
  (about 14 MB of 40 MB).

## Alternatives considered

- **Our own SigV4 signing and credential chain** — security-critical code to
  maintain, and IRSA, Pod Identity, IMDSv2 and SSO to reimplement.
- **Running `aws eks get-token`** — needs the AWS CLI and Python in the
  image, against ADR-0004.
