#!/usr/bin/env bash
# Prints the CHANGELOG.md section of a tag. v1.2.3-rc.1 uses the one of 1.2.3.
set -euo pipefail

tag="${1:?usage: release-notes.sh <tag>}"
version="${tag#v}"
version="${version%%-*}"

notes="$(awk -v head="## [${version}]" '
  index($0, "## ") == 1 { on = (index($0, head) == 1); next }
  on' "$(dirname "$0")/../CHANGELOG.md")"
if [[ -z "${notes//[[:space:]]/}" ]]; then
  echo "CHANGELOG.md has no section for ${version}" >&2
  exit 1
fi
printf '%s\n' "$notes"
