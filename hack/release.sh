#!/usr/bin/env bash
# release — publish the release of the commit checked out. The release
# pipeline (.github/workflows/ci.yml) runs it on main, once every check has
# passed. DRY_RUN=1 builds and checks the release, and publishes nothing.
#
# Spec: DIST-003, DIST-005, DIST-006
# Decision: ADR-0009 — only the tip of main is released: when commits land
# faster than the pipeline, the newest one's run releases them all.
#
# Needs: git, make, Docker Buildx logged in to the image registry, and gh
# with GH_TOKEN (all but git and make only without DRY_RUN).
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"

head="$(git rev-parse HEAD)"
if [ -z "${DRY_RUN:-}" ]; then
  git fetch --quiet --tags origin main
  tip="$(git rev-parse FETCH_HEAD)"
  if [ "$head" != "$tip" ]; then
    echo "release: main has moved on to $tip, whose run releases $head too: nothing to do"
    exit 0
  fi
fi

version="$(hack/next-version.sh)"
echo "release: $version from $head"
make --no-print-directory dist VERSION="$version"

repo="${GITHUB_SERVER_URL:-https://github.com}/${GITHUB_REPOSITORY:-FlogFr/bosun}"
image="$(make --no-print-directory -s print-IMAGE)"
previous="$(git describe --tags --abbrev=0 --match 'v[0-9]*.[0-9]*.[0-9]*' "$head^" 2>/dev/null || true)"
notes="$(mktemp)"
trap 'rm -f "$notes"' EXIT
{
  echo "Container image: \`$image:$version\` (linux/amd64, linux/arm64)."
  echo
  echo "Install with Helm:"
  echo
  echo '```sh'
  echo "helm install bosun $repo/releases/download/$version/bosun-${version#v}.tgz \\"
  echo "  --namespace bosun --create-namespace --values values.yaml"
  echo '```'
  echo
  echo "## Changes"
  echo
  git log --no-merges --format='- %s (%h)' "${previous:+$previous..}$head"
} >"$notes"

if [ -n "${DRY_RUN:-}" ]; then
  echo "release: DRY_RUN is set: nothing pushed or published. Release notes:"
  cat "$notes"
  exit 0
fi

make --no-print-directory images PUSH=1 LATEST=1 VERSION="$version"
if gh release view "$version" >/dev/null 2>&1; then
  # A re-run of the same commit: refresh the assets of its release.
  gh release upload "$version" dist/* --clobber
else
  gh release create "$version" dist/* --target "$head" --title "$version" --notes-file "$notes"
fi
echo "release: published $version"
