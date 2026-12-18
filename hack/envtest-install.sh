#!/usr/bin/env bash
# envtest-install — download the etcd and kube-apiserver binaries that
# `make test-e2e` runs, and check them against pinned SHA-512 hashes.
#
# Usage: hack/envtest-install.sh <kubernetes-version> <directory>
# Run through `make test-e2e`, which calls it once per version.
set -euo pipefail

version="$1"
dir="$2"

os="$(uname -s | tr '[:upper:]' '[:lower:]')"
case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
  *) echo "envtest-install: unsupported architecture $(uname -m)" >&2; exit 1 ;;
esac

# Decision: the hashes are pinned here, copied from the envtest-releases.yaml
# index of kubernetes-sigs/controller-tools, instead of read from that index at
# download time: a tampered release cannot change both the archive and the
# hash we trust. A version bump updates ENVTEST_K8S_VERSION and this table.
case "$version-$os-$arch" in
  1.37.0-linux-amd64) sum=1d1c453633b72c161a5d5a886cde7ac850be1a2ac796a9e1d4ffacacc64868295bdd2d57aa66cd0c158f5ce510f5dfe3fbc61ac21bd3dcfb875bd70658aa663a ;;
  1.37.0-linux-arm64) sum=ae6a670502988200b0131c943758cfd3d3a58cf4e6247ef7f0e6a6467f1cd9a333c802e86101f0446b1b92a0e327387224e1e44fe1a4693da0929c6e529cfe9a ;;
  1.37.0-darwin-amd64) sum=19a2a5376a8aa57a7b25ec5198834db29bf2ba0d6ff572d7f45ba683b13fb14c3ebec8069e92db66c39f1c7a9cff1bc2be879e2aacdc9fa8b8a7e861959bdf7b ;;
  1.37.0-darwin-arm64) sum=fb38cfacdd71b5e97a4d4cceac861af5f55069cf783f0e49cf181bfc32eb3e557c2091a534dc5d38f1b92c5ba142bc1979f215a5385b3630ea6a661be6fa161b ;;
  *) echo "envtest-install: no pinned hash for envtest $version on $os/$arch" >&2; exit 1 ;;
esac

name="envtest-v$version-$os-$arch.tar.gz"
url="https://github.com/kubernetes-sigs/controller-tools/releases/download/envtest-v$version/$name"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

echo "envtest-install: downloading $name"
curl -fsSL --retry 3 -o "$tmp/$name" "$url"

if command -v sha512sum >/dev/null; then
  got="$(sha512sum "$tmp/$name" | cut -d' ' -f1)"
else
  got="$(shasum -a 512 "$tmp/$name" | cut -d' ' -f1)"
fi
if [ "$got" != "$sum" ]; then
  echo "envtest-install: $name has SHA-512 $got, want $sum" >&2
  exit 1
fi

mkdir -p "$tmp/x"
tar -xzf "$tmp/$name" -C "$tmp/x"
mkdir -p "$dir"
for bin in etcd kube-apiserver; do
  install -m 0755 "$tmp/x/controller-tools/envtest/$bin" "$dir/$bin"
done
echo "envtest-install: installed etcd and kube-apiserver $version in $dir"
