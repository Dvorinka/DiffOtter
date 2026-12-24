#!/usr/bin/env bash
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
script="${here}/release_tag.sh"
passed=0
failed=0

fail() {
  echo "FAIL: $*" >&2
  failed=$((failed + 1))
}

pass() {
  passed=$((passed + 1))
}

expect_ok() {
  local name="$1" tag="$2" tags="$3" version="$4" latest="$5"
  local out err status
  out="$(mktemp)"
  err="$(mktemp)"
  status=0
  printf '%s\n' "$tags" | "${script}" "${tag}" >"${out}" 2>"${err}" || status=$?
  local expected
  expected="$(printf 'version=%s\nlatest=%s\n' "${version}" "${latest}")"
  if [ "${status}" -ne 0 ]; then
    fail "${name}: exit ${status}, stderr: $(cat "${err}")"
  elif [ "$(cat "${out}")" != "${expected}" ]; then
    fail "${name}: output was '$(cat "${out}")', expected '${expected}'"
  elif [ -s "${err}" ]; then
    fail "${name}: unexpected stderr: $(cat "${err}")"
  else
    pass
  fi
  rm -f "${out}" "${err}"
}

expect_reject() {
  local name="$1" tag="$2"
  local out err status
  out="$(mktemp)"
  err="$(mktemp)"
  status=0
  printf 'v1.0.0\n' | "${script}" "${tag}" >"${out}" 2>"${err}" || status=$?
  if [ "${status}" -ne 1 ]; then
    fail "${name}: expected exit 1, got ${status}"
  elif [ -s "${out}" ]; then
    fail "${name}: rejected tag wrote stdout: $(cat "${out}")"
  elif [ ! -s "${err}" ]; then
    fail "${name}: rejected tag wrote no stderr message"
  else
    pass
  fi
  rm -f "${out}" "${err}"
}

expect_ok "stable" "v1.0.1" "v1.0.0" "1.0.1" "true"
expect_ok "stable without prior tags" "v1.0.1" "" "1.0.1" "true"
expect_ok "older line not latest" "v1.0.1" "v1.0.0
v1.1.0" "1.0.1" "false"
expect_ok "numeric ordering" "v1.0.10" "v1.0.9
v1.0.2" "1.0.10" "true"
expect_ok "minor compares numerically" "v1.9.0" "v1.10.0" "1.9.0" "false"
expect_ok "non-stable tags ignored for latest" "v2.0.0" "v1.0.0
v3.0.0-rc.1
v2.1.0-signed" "2.0.0" "true"

expect_reject "signed suffix" "v1.0.0-signed"
expect_reject "release candidate" "v1.1.0-rc.1"
expect_reject "missing patch" "v1.0"
expect_reject "leading zero" "v01.0.0"
expect_reject "missing v prefix" "1.0.0"
expect_reject "four parts" "v1.0.0.1"

status=0
"${script}" >/dev/null 2>&1 || status=$?
if [ "${status}" -ne 1 ]; then
  fail "missing tag argument: expected exit 1, got ${status}"
else
  pass
fi

if [ "${failed}" -ne 0 ]; then
  echo "release_tag_test: ${passed} passed, ${failed} failed" >&2
  exit 1
fi
echo "release_tag_test: ${passed} passed"
