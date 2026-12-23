#!/bin/sh
# The notes of a version, from CHANGELOG.md: what the release on GitHub says.
#
#   scripts/release-notes.sh 1.0.0
#
# Fails when the number is not MAJOR.MINOR.PATCH or the version has no section with something in it, so a
# version is never published without saying what is new.
set -eu
version="${1:-}"
file="${2:-$(dirname "$0")/../CHANGELOG.md}"
if ! printf '%s\n' "$version" | grep -Eq '^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'; then
  echo "release-notes: '$version' is not a version (1.0.0)" >&2
  exit 1
fi
notes=$(awk -v v="$version" '
  /^## / { on = ($2 == v); next }
  on { print }
' "$file" | sed -e '/./,$!d')
if [ -z "$notes" ]; then
  echo "release-notes: CHANGELOG.md has no '## $version' section, or it is empty" >&2
  exit 1
fi
printf '%s\n' "$notes"
