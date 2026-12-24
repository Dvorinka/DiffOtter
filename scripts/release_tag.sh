#!/usr/bin/env bash
set -euo pipefail

if [ "$#" -ne 1 ]; then
  echo "usage: $0 <tag>  (reads existing tags on stdin)" >&2
  exit 1
fi

tag="$1"
stable_re='^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
if [[ ! "$tag" =~ $stable_re ]]; then
  echo "release_tag: refusing non-stable tag '$tag' (expected vX.Y.Z without leading zeros or a suffix)" >&2
  exit 1
fi

version="${tag#v}"
IFS=. read -r tag_major tag_minor tag_patch <<< "$version"

latest=true
while IFS= read -r existing || [ -n "$existing" ]; do
  existing="${existing#"${existing%%[![:space:]]*}"}"
  existing="${existing%"${existing##*[![:space:]]}"}"
  [ -z "$existing" ] && continue
  [[ "$existing" =~ $stable_re ]] || continue
  existing_version="${existing#v}"
  IFS=. read -r existing_major existing_minor existing_patch <<< "$existing_version"
  if (( 10#$existing_major > 10#$tag_major )) \
    || (( 10#$existing_major == 10#$tag_major && 10#$existing_minor > 10#$tag_minor )) \
    || (( 10#$existing_major == 10#$tag_major && 10#$existing_minor == 10#$tag_minor && 10#$existing_patch > 10#$tag_patch )); then
    latest=false
  fi
done

echo "version=$version"
echo "latest=$latest"
