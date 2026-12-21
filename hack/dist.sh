#!/usr/bin/env bash
# dist — package a release in a directory: one .tar.gz archive per platform
# (the binary built by `make build-all`, and README.md), the Helm chart, and
# SHA256SUMS. Run it through `make dist VERSION=vX.Y.Z`.
#
# Spec: DIST-005
# Usage: hack/dist.sh <version> <directory> <helm> "<platforms>"
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"

version="$1" dir="$2" helm="$3" platforms="$4"
semver_re='^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$'
if ! [[ "$version" =~ $semver_re ]]; then
  echo "dist: VERSION must look like v1.2.3, got '$version'" >&2
  exit 1
fi

rm -rf "$dir"
mkdir -p "$dir"
stage="$(mktemp -d)"
trap 'rm -rf "$stage"' EXIT

for p in $platforms; do
  os="${p%/*}" arch="${p#*/}"
  mkdir -p "$stage/$os-$arch"
  cp "bin/bosun-$os-$arch" "$stage/$os-$arch/bosun"
  cp README.md "$stage/$os-$arch/"
  tar -czf "$dir/bosun_${version}_${os}_${arch}.tar.gz" -C "$stage/$os-$arch" bosun README.md
done

# Decision: ADR-0009 — the chart in the repository keeps a placeholder
# version; the release sets both versions when it packages the chart, so the
# chart runs the image of its own release (HELM-004).
"$helm" package charts/bosun --destination "$dir" \
  --version "${version#v}" --app-version "${version#v}" >/dev/null

(
  cd "$dir"
  if command -v sha256sum >/dev/null; then sum=(sha256sum); else sum=(shasum -a 256); fi
  "${sum[@]}" ./*.tar.gz ./*.tgz | sed 's| \./| |' >SHA256SUMS
)
echo "dist: $(ls "$dir" | tr '\n' ' ')in $dir"
