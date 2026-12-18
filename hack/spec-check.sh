#!/usr/bin/env bash
# spec-check — enforce traceability between functional specs and code.
#
# Decision: ADR-0001 — requirements live in specs/*.md as EARS lines with
# stable IDs; code references them with "Spec:" tags and tests with
# "Verifies:" tags. This script fails when the two drift apart.
# Rules: CLAUDE.md §4–§6.
#
# Checks:
#   - every requirement ID is well-formed, unique, and matches its file prefix;
#   - every spec file declares a valid prefix and status in its front matter;
#   - every tag in code/tests points to an existing, non-removed requirement;
#   - every in-force requirement of a non-draft spec has at least one "Spec:"
#     tag and one "Verifies:" tag.
#
# Usage: hack/spec-check.sh        exit 0 = in sync, 1 = drift found
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# 1. Requirements and front matter of every spec file.
#    Files starting with "_" (templates), README.md and glossary.md hold no
#    requirements.
: >"$work/records"
for f in specs/*.md; do
  [ -e "$f" ] || continue
  case "$(basename "$f")" in _* | README.md | glossary.md) continue ;; esac
  awk -v file="$f" '
    NR == 1 && /^---[ \t]*$/ { fm = 1; next }
    fm && /^---[ \t]*$/      { fm = 0; next }
    fm && /^prefix:/         { prefix = $2 }
    fm && /^status:/         { status = $2 }
    /^- \*\*[A-Za-z0-9]+-[0-9]+\*\*/ {
      id = $2; gsub(/\*/, "", id)
      state = "inforce"
      if ($0 ~ /^- \*\*[^*]+\*\*[ \t]+\*?\(planned\)/) state = "planned"
      if ($0 ~ /^- \*\*[^*]+\*\*[ \t]+\*?\(removed\)/) state = "removed"
      print "REQ", id, state, file, NR
    }
    END {
      print "FILE", (prefix == "" ? "-" : prefix), (status == "" ? "-" : status), file
    }
  ' "$f" >>"$work/records"
done

# 2. Tags in code, tests and config. Markdown, specs, ADRs and docs are
#    excluded: they contain tag examples, not implementations.
#    IDs are captured with any number of digits so that malformed IDs are
#    reported instead of silently truncated.
tag_re='(Spec|Verifies):[[:space:]]*[A-Z][A-Z0-9]*-[0-9]+([[:space:]]*,[[:space:]]*[A-Z][A-Z0-9]*-[0-9]+)*'
git grep --untracked -I -n -o -E "$tag_re" -- . \
  ':(exclude)*.md' ':(exclude)specs/' ':(exclude)decisions/' \
  ':(exclude)docs/' ':(exclude)hack/spec-check.sh' \
  >"$work/raw" || [ $? -eq 1 ]

awk '{
  file = $0; sub(/:.*/, "", file)
  rest = $0; sub(/^[^:]*:/, "", rest)
  line = rest; sub(/:.*/, "", line)
  sub(/^[^:]*:/, "", rest)                 # rest = "Spec: A-001, B-002"
  kind = rest; sub(/:.*/, "", kind)
  ids = rest; sub(/^[^:]*:/, "", ids); gsub(/[ \t]/, "", ids)
  n = split(ids, a, ",")
  for (i = 1; i <= n; i++) print "REF", kind, a[i], file ":" line
}' "$work/raw" >>"$work/records"

# 3. Cross-check. Records are fed in dependency order: FILE (spec status and
#    prefix), then REQ (definitions), then REF (tags).
for kind in FILE REQ REF; do
  awk -v k="$kind" '$1 == k' "$work/records"
done | awk '
  function err(msg) { print "ERROR " msg; errors++ }
  function warn(msg) { print "WARN  " msg }

  $1 == "FILE" {
    prefix[$4] = $2; status[$4] = $3
    if ($2 !~ /^[A-Z][A-Z0-9]*$/) err($4 ": front matter needs \"prefix:\" (uppercase, e.g. AUTHN)")
    if ($3 !~ /^(draft|active|deprecated)$/) err($4 ": front matter needs \"status:\" draft|active|deprecated")
    next
  }
  $1 == "REF" {
    nref++
    kind = $2; id = $3; loc = $4
    if (!(id in def))            err(loc ": \"" kind ": " id "\" references an unknown requirement")
    else if (st[id] == "removed") err(loc ": \"" kind ": " id "\" references a removed requirement")
    if (kind == "Spec") impl[id]++; else ver[id]++
    next
  }
  $1 == "REQ" {
    id = $2; loc = $4 ":" $5; file = $4
    if (id !~ /^[A-Z][A-Z0-9]*-[0-9][0-9][0-9]$/) err(loc ": malformed requirement ID " id " (expected PREFIX-NNN)")
    if (id in def) { err(loc ": duplicate requirement " id " (first defined at " def[id] ")"); next }
    p = id; sub(/-[0-9]+$/, "", p)
    if (prefix[file] != "-" && p != prefix[file]) err(loc ": " id " does not match the file prefix " prefix[file])
    def[id] = loc; st[id] = $3; spec[id] = file
    nreq++; count[$3]++
    next
  }
  END {
    for (id in def) {
      s = status[spec[id]]
      if (st[id] == "inforce" && (s == "active" || s == "deprecated")) {
        if (!(id in impl)) err(def[id] ": " id " is in force but no code carries \"Spec: " id "\"")
        if (!(id in ver))  err(def[id] ": " id " is in force but no test carries \"Verifies: " id "\"")
      }
      if (st[id] == "planned" && (id in impl)) warn(def[id] ": " id " is marked planned but code implements it; drop the marker?")
      if (s == "draft" && (id in impl)) warn(def[id] ": " id " is implemented but its spec is still draft")
    }
    printf "SUMMARY %d requirement(s) (%d in force, %d planned, %d removed), %d tag(s), %d error(s)\n", \
      nreq, count["inforce"], count["planned"], count["removed"], nref, errors
    exit(errors > 0)
  }
' >"$work/report" && rc=0 || rc=$?

grep -E '^(ERROR|WARN)' "$work/report" | sort || true
summary="$(grep '^SUMMARY' "$work/report" | sed 's/^SUMMARY /spec-check: /')"
if [ "$rc" -eq 0 ]; then
  echo "$summary — OK"
else
  echo "$summary — FAILED" >&2
  exit 1
fi
