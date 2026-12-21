#!/usr/bin/env bash
# dist-check — check a release directory built by hack/dist.sh: each archive
# holds a binary for its platform that reports the release version, the
# checksums match, and the chart runs the image of its release.
#
# Verifies: DIST-005, DIST-007, HELM-004
# Usage: hack/dist-check.sh <directory> <version> <helm> "<platforms>"
set -euo pipefail

dir="$1" version="$2" helm="$3" platforms="$4"
chart_version="${version#v}"
fail() { echo "FAIL $*" >&2; exit 1; }

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

native="linux/$(go env GOARCH)"
for p in $platforms; do
  os="${p%/*}" arch="${p#*/}"
  archive="$dir/bosun_${version}_${os}_${arch}.tar.gz"
  [ -f "$archive" ] || fail "missing $archive"
  mkdir -p "$work/$os-$arch"
  tar -xzf "$archive" -C "$work/$os-$arch"
  bin="$work/$os-$arch/bosun"
  [ -x "$bin" ] || fail "$archive holds no executable bosun"
  [ -f "$work/$os-$arch/README.md" ] || fail "$archive holds no README.md"
  meta="$(go version -m "$bin")"
  grep -q "GOOS=$os\$" <<<"$meta" || fail "$archive: binary is not built for $os"
  grep -q "GOARCH=$arch\$" <<<"$meta" || fail "$archive: binary is not built for $arch"
  grep -q "CGO_ENABLED=0\$" <<<"$meta" || fail "$archive: binary is built with cgo"
  if [ "$p" = "$native" ] && [ "$(go env GOOS)" = linux ]; then
    got="$("$bin" --version)"
    [ "$got" = "$version" ] || fail "$archive: --version printed '$got', want '$version'"
  fi
  echo "ok   $archive"
done

(
  cd "$dir"
  if command -v sha256sum >/dev/null; then sum=(sha256sum); else sum=(shasum -a 256); fi
  "${sum[@]}" -c SHA256SUMS >/dev/null || fail "SHA256SUMS does not match"
  for f in ./*.tar.gz ./*.tgz; do
    grep -q " ${f#./}\$" SHA256SUMS || fail "SHA256SUMS does not list ${f#./}"
  done
)
echo "ok   $dir/SHA256SUMS"

chart="$dir/bosun-$chart_version.tgz"
[ -f "$chart" ] || fail "missing $chart"
meta="$("$helm" show chart "$chart")"
grep -qx "version: $chart_version" <<<"$meta" || fail "$chart: version is not $chart_version"
grep -qx "appVersion: $chart_version" <<<"$meta" || fail "$chart: appVersion is not $chart_version"
image="$("$helm" template bosun "$chart" --set tls.secretName=bosun-tls \
  --set 'config.identityProviders[0].name=keycloak' \
  --set 'config.identityProviders[0].issuerURL=https://sso.example.com/realms/acme' \
  --set 'config.identityProviders[0].clientID=kubernetes' |
  sed -n 's/^ *image: *"\{0,1\}\([^"]*\)"\{0,1\}$/\1/p')"
[ "$image" = "ghcr.io/flogfr/bosun:$version" ] || fail "$chart runs image '$image', want ghcr.io/flogfr/bosun:$version"
echo "ok   $chart (image $image)"
