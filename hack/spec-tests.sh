#!/usr/bin/env bash
# spec-tests — print a `go test -run` regex that selects the tests carrying
# "Verifies: <ID>". The argument is a requirement ID (CLI-001) or a spec
# prefix (CLI). Used by `make test SPEC=...`.
#
# Decision: tests are found by their tag, not by name, so that test names
# stay free and the tag stays the single link to the spec (ADR-0001).
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"

id="${1:?usage: hack/spec-tests.sh <REQ-ID or PREFIX>}"

names="$(
  git grep --untracked -h -E '(Verifies:|^func Test)' -- '*_test.go' |
    awk -v id="$id" '
      /Verifies:/ { want = want || ($0 ~ ("(^|[^A-Z0-9])" id "([^A-Z0-9]|$)")); next }
      /^func Test/ {
        if (want) { name = $2; sub(/\(.*/, "", name); print name }
        want = 0
      }' |
    sort -u | paste -sd'|' -
)"
[ -n "$names" ] && echo "^($names)\$"
