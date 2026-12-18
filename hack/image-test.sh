#!/usr/bin/env bash
# image-test — build the Bosun container image for every platform and check it.
#
# Verifies: DIST-001, DIST-002
# Needs Docker with Buildx. Run with `make test-image` (PLATFORMS="..." to narrow).
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"

platforms="${PLATFORMS:-linux/amd64 linux/arm64}"
native="$(docker version --format '{{.Server.Os}}/{{.Server.Arch}}')"
version="image-test"

fail() { echo "FAIL $*" >&2; exit 1; }

for p in $platforms; do
  tag="bosun:test-${p//\//-}"
  echo "==> $p"
  docker buildx build --quiet --platform "$p" --build-arg VERSION="$version" \
    --load -t "$tag" . >/dev/null

  got="$(docker image inspect --format '{{.Os}}/{{.Architecture}}' "$tag")"
  [ "$got" = "$p" ] || fail "$tag is built for $got, want $p"

  user="$(docker image inspect --format '{{.Config.User}}' "$tag")"
  case "$user" in "" | 0 | 0:* | root | root:*) fail "$tag runs as root (User='$user')" ;; esac

  # Decision: only run the binary on the native platform; running the other
  # one would need QEMU binfmt, which is not always installed.
  if [ "$p" = "$native" ]; then
    out="$(docker run --rm "$tag" --version)"
    [ "$out" = "$version" ] || fail "$tag --version printed '$out', want '$version'"
  fi
  echo "ok   $p (user $user)"
done
