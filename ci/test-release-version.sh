#!/usr/bin/env bash
# Tests ci/release-version.sh: bash ci/test-release-version.sh
set -euo pipefail

script="$(dirname "$0")/release-version.sh"
failed=0

expect() {
  local want="$1" got
  shift
  if ! got="$(bash "$script" "$@" 2>&1)" || [[ "$got" != "$want" ]]; then
    echo "FAIL: $* gave '$got', want '$want'" >&2
    failed=1
  fi
}

expect_newer() {
  if ! bash "$script" newer "$1" "$2"; then
    echo "FAIL: $1 should be newer than $2" >&2
    failed=1
  fi
  if bash "$script" newer "$2" "$1"; then
    echo "FAIL: $2 should not be newer than $1" >&2
    failed=1
  fi
}

expect 4.0.1 next 4.0.0 feature
expect 4.0.0a next 4.0.0 fix
expect 4.0.0 next 4.0.0 none
expect 4.0.0 next 4.0.0
expect 4.0.24 next 4.0.23k feature
expect 4.0.24b next 4.0.23k fix feature none fix fix
expect 4.0.23n next 4.0.23k fix fix fix
expect 4.1.0 next 4.0.99 feature
expect 5.0.0 next 4.99.99f feature
expect 1.2.3z next 1.2.3y fix
expect 1.2.3aa next 1.2.3z fix
expect 1.2.3ab next 1.2.3aa fix
expect 1.2.3ba next 1.2.3az fix
expect 4.0.2 next v4.0.0 feature feature

expect_newer 4.0.1 4.0.0z
expect_newer 4.0.0a 4.0.0
expect_newer 4.0.0aa 4.0.0z
expect_newer 4.0.10 4.0.9
expect_newer 4.1.0 4.0.99
expect_newer 10.0.0 9.99.99
if bash "$script" newer 4.0.0 4.0.0; then
  echo "FAIL: 4.0.0 should not be newer than itself" >&2
  failed=1
fi

if ! got="$(printf '%s\n' 4.0.0 3.9.9f 4.0.23k 4.1.0-alpha 4.0.9 nightly | bash "$script" newest)" || [[ "$got" != 4.0.23k ]]; then
  echo "FAIL: newest gave '$got', want 4.0.23k" >&2
  failed=1
fi
if printf '%s\n' 4.1.0-alpha nightly | bash "$script" newest 2> /dev/null; then
  echo "FAIL: newest should fail without a release version" >&2
  failed=1
fi
if bash "$script" next 4.0 feature 2> /dev/null; then
  echo "FAIL: next should refuse 4.0" >&2
  failed=1
fi
if bash "$script" next 4.0.0 bogus 2> /dev/null; then
  echo "FAIL: next should refuse an unknown kind" >&2
  failed=1
fi

if ((failed)); then
  exit 1
fi
echo "release-version.sh: all tests passed"
