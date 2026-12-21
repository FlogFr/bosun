#!/usr/bin/env bash
# next-version — print the version of the release for the commit checked out
# (HEAD), from the Conventional Commits since the last release tag.
#
# Spec: DIST-004
# Decision: ADR-0009 — Semantic Versioning from commit types; a commit that
# already carries a release tag keeps it, so a re-run republishes the same
# release instead of creating a new one.
#
# Usage: hack/next-version.sh        prints for example v0.4.1
set -euo pipefail

tag_glob='v[0-9]*.[0-9]*.[0-9]*'

# Already released: reuse the version.
current="$(git tag --points-at HEAD --list "$tag_glob" | sort -V | tail -n 1)"
if [ -n "$current" ]; then
  echo "$current"
  exit 0
fi

last="$(git describe --tags --abbrev=0 --match "$tag_glob" 2>/dev/null || true)"
if [ -n "$last" ]; then
  range="$last..HEAD"
  IFS=. read -r major minor patch <<<"${last#v}"
  patch="${patch%%[-+]*}"
else
  range=HEAD
  major=0 minor=0 patch=0
fi

# Subjects and bodies of the commits to release, one line each.
log="$(git log --format='%s%n%b' "$range")"

if grep -qE '^[a-z]+(\([^)]*\))?!:|^BREAKING[ -]CHANGE:' <<<"$log"; then
  bump=major
elif grep -qE '^feat(\([^)]*\))?:' <<<"$log"; then
  bump=minor
else
  bump=patch
fi
# Decision: before 1.0.0, a breaking change bumps the minor version, as
# Semantic Versioning allows for initial development (§4).
if [ "$bump" = major ] && [ "$major" -eq 0 ]; then
  bump=minor
fi

case "$bump" in
  major) major=$((major + 1)) minor=0 patch=0 ;;
  minor) minor=$((minor + 1)) patch=0 ;;
  patch) patch=$((patch + 1)) ;;
esac
echo "v$major.$minor.$patch"
