# Download a release

Every change merged into Bosun's `main` branch becomes a release once all its
tests pass, on `linux/amd64` and `linux/arm64`. Releases are listed on the
[releases page](https://github.com/FlogFr/bosun/releases).

## Versions

Releases are numbered `v<major>.<minor>.<patch>`, following
[Semantic Versioning](https://semver.org/):

| Change since the previous release | Example |
|-----------------------------------|---------|
| A breaking change: a configuration key, a behavior or a default changes incompatibly | `v1.4.2` → `v2.0.0` |
| A new feature, compatible | `v1.4.2` → `v1.5.0` |
| Fixes, documentation and anything else | `v1.4.2` → `v1.4.3` |

Before `v1.0.0`, a breaking change increases the minor number (`v0.4.2` →
`v0.5.0`). Read the release notes before you upgrade to a new minor version.

`bosun --version` prints the release version of a binary or an image.

## What each release contains

| Artifact | Name |
|----------|------|
| Container image, `linux/amd64` and `linux/arm64` | `ghcr.io/flogfr/bosun:<version>`, and `ghcr.io/flogfr/bosun:latest` for the newest release |
| Helm chart | `bosun-<version without v>.tgz`, for example `bosun-0.1.0.tgz` |
| Binary for `linux/amd64` | `bosun_<version>_linux_amd64.tar.gz` |
| Binary for `linux/arm64` | `bosun_<version>_linux_arm64.tar.gz` |
| SHA-256 checksums of the files above | `SHA256SUMS` |

The chart of a release runs the image of the same release, unless you set
`image.tag`. Pin a version in production instead of `latest`.

## Install the chart of a release

```sh
VERSION=v0.1.0
helm install bosun \
  "https://github.com/FlogFr/bosun/releases/download/$VERSION/bosun-${VERSION#v}.tgz" \
  --namespace bosun --create-namespace --values values.yaml
```

See [Install with Helm](install-helm.md) for the values.

## Download and verify a binary

```sh
VERSION=v0.1.0
ARCH=amd64   # or arm64
curl -fsSLO "https://github.com/FlogFr/bosun/releases/download/$VERSION/bosun_${VERSION}_linux_${ARCH}.tar.gz"
curl -fsSLO "https://github.com/FlogFr/bosun/releases/download/$VERSION/SHA256SUMS"
sha256sum --check --ignore-missing SHA256SUMS
tar -xzf "bosun_${VERSION}_linux_${ARCH}.tar.gz"
./bosun --version
```

`sha256sum` must print `OK` for the archive. Then see
[Run outside a cluster](outside-cluster.md).
