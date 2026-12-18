#!/usr/bin/env bash
# image-test — build the Bosun container image for every platform and check it.
#
# Verifies: DIST-001, DIST-002, PERF-006
# Needs Docker with Buildx. Run with `make test-image` (PLATFORMS="..." to narrow).
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"

platforms="${PLATFORMS:-linux/amd64 linux/arm64}"
native="$(docker version --format '{{.Server.Os}}/{{.Server.Arch}}')"
version="image-test"
max_bytes=40000000 # PERF-006: 40 MB, uncompressed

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

  # Decision: measure the uncompressed size by exporting the filesystem of a
  # container that is created but never started. It works for every platform
  # without emulation, whereas the size reported by `docker image inspect`
  # depends on the image store (compressed or not).
  cid="$(docker create --platform "$p" "$tag")"
  size="$(docker export "$cid" | wc -c | tr -d ' ')"
  docker rm "$cid" >/dev/null
  [ "$size" -le "$max_bytes" ] || fail "$tag is $size bytes uncompressed, budget is $max_bytes"

  # Decision: only run the binary on the native platform; running the other
  # one would need QEMU binfmt, which is not always installed.
  if [ "$p" = "$native" ]; then
    out="$(docker run --rm "$tag" --version)"
    [ "$out" = "$version" ] || fail "$tag --version printed '$out', want '$version'"
  fi
  echo "ok   $p (user $user, $size bytes uncompressed)"
done
