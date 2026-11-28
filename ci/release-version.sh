#!/usr/bin/env bash
# Release version numbers, as the Release workflow uses them and as
# docs/development.md describes them:
#
#   release-version.sh newest              the newest release version of the
#                                          versions on stdin, one per line
#                                          (others, such as 1.2.3-alpha, are left out)
#   release-version.sh newer A B           succeeds when version A is newer than B
#   release-version.sh next LAST KIND...   the version after LAST, for the pull
#                                          requests since then in merge order,
#                                          each KIND feature, fix or none
#
# A feature raises the last number and drops the letters: 4.0.9c becomes 4.0.10.
# After 99 the middle number goes up instead (4.0.99 becomes 4.1.0), and after
# 99.99 the first one (4.99.99 becomes 5.0.0). A fix adds a letter or moves it
# on: 4.0.10 becomes 4.0.10a, then 4.0.10b; after z comes aa.
set -euo pipefail

# The version as four numbers, the letters of a bugfix as the fourth, as in the
# other release workflows: 1.2.3 is 1 2 3 0, 1.2.3a 1 2 3 1, 1.2.3aa 1 2 3 27.
# Fails on a version that is no release, such as 1.2 or 1.2.3-alpha.
version_key() {
  local letters i code bugfix=0
  [[ "${1#v}" =~ ^([0-9]+)\.([0-9]+)\.([0-9]+)([a-z]*)$ ]] || return 1
  letters="${BASH_REMATCH[4]}"
  for ((i = 0; i < ${#letters}; i++)); do
    code="$(printf '%d' "'${letters:i:1}")"
    bugfix=$((bugfix * 26 + code - 96))
  done
  echo "$((10#${BASH_REMATCH[1]})) $((10#${BASH_REMATCH[2]})) $((10#${BASH_REMATCH[3]})) $bugfix"
}

# Whether the version key $1 is newer than the key $2.
newer_key() {
  local -a a b
  local i
  read -ra a <<< "$1"
  read -ra b <<< "$2"
  for i in 0 1 2 3; do
    ((a[i] > b[i])) && return 0
    ((a[i] < b[i])) && return 1
  done
  return 1
}

# The letters for a bugfix number: 1 is a, 26 z, 27 aa.
letters() {
  local n="$1" out="" alphabet=abcdefghijklmnopqrstuvwxyz
  while ((n > 0)); do
    n=$((n - 1))
    out="${alphabet:n % 26:1}$out"
    n=$((n / 26))
  done
  echo "$out"
}

usage() {
  echo "Usage: $0 newest | newer A B | next LAST feature|fix|none..." >&2
  exit 2
}

case "${1:-}" in
  newest)
    best="" best_key=""
    while IFS= read -r version; do
      key="$(version_key "$version")" || continue
      if [[ -z "$best" ]] || newer_key "$key" "$best_key"; then
        best="$version" best_key="$key"
      fi
    done
    [[ -n "$best" ]] || { echo "No release version among the versions given." >&2; exit 1; }
    echo "$best"
    ;;
  newer)
    (($# == 3)) || usage
    first="$(version_key "$2")" || { echo "$2 is not a release version." >&2; exit 2; }
    second="$(version_key "$3")" || { echo "$3 is not a release version." >&2; exit 2; }
    newer_key "$first" "$second"
    ;;
  next)
    (($# >= 2)) || usage
    key="$(version_key "$2")" || { echo "$2 is not a release version." >&2; exit 2; }
    read -r major minor patch bugfix <<< "$key"
    shift 2
    for kind in "$@"; do
      case "$kind" in
        feature)
          bugfix=0
          if ((patch < 99)); then
            patch=$((patch + 1))
          elif ((minor < 99)); then
            minor=$((minor + 1)) patch=0
          else
            major=$((major + 1)) minor=0 patch=0
          fi
          ;;
        fix) bugfix=$((bugfix + 1)) ;;
        none) ;;
        *) usage ;;
      esac
    done
    echo "$major.$minor.$patch$(letters "$bugfix")"
    ;;
  *) usage ;;
esac
