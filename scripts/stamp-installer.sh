#!/bin/sh
# The installer of a version: scripts/install.sh with the version and the hash of its compose file filled in.
#
#   scripts/stamp-installer.sh 1.1.0 docker-compose.full.yml > install.sh
set -eu
version="${1:?version}"
hash=$( (sha256sum "${2:?compose file}" 2>/dev/null || shasum -a 256 "$2") | cut -d' ' -f1)
out=$(sed -e "s/^VERSION=\"\"$/VERSION=\"$version\"/" -e "s/^COMPOSE_SHA256=\"\"$/COMPOSE_SHA256=\"$hash\"/" "$(dirname "$0")/install.sh")
if [ "$(printf '%s\n' "$out" | grep -Ecx 'VERSION="[0-9]+\.[0-9]+\.[0-9]+"|COMPOSE_SHA256="[0-9a-f]{64}"')" != 2 ]; then
  echo "stamp-installer: could not fill in the installer" >&2
  exit 1
fi
printf '%s\n' "$out"
