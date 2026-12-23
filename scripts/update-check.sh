#!/bin/sh
# Installs a version and updates it to a newer one through the API, as the button of the panel does, with the real releases of
# GitHub. For CI, or a Docker of your own that can be thrown away. The published images are for amd64 only.
#
#   scripts/update-check.sh path/to/install.sh 1.1.0    # the installer of the older version, and the newer number
set -eu
script=$1
to=$2
from=$(sed -n 's/^VERSION="\(.*\)"$/\1/p' "$script")
work=$(mktemp -d)
dir=$work/codice-update-check
port=18099
site=http://127.0.0.1:$port
password=only-for-this-check-1
token=""
empty="{}"
fail() { echo "FAILED: $*" >&2; exit 1; }
# One more turn of a wait, up to so many.
again() { i=$((i + 1)); [ "$i" -lt "$1" ] || fail "$2"; }
status() { docker compose exec -T updater cat /updates/status.json 2>/dev/null || true; }
end() {
  rc=$?
  if [ -f "$dir/.env" ]; then
    cd "$dir"
    [ "$rc" = 0 ] || { status; docker compose ps -a; docker logs --tail 40 codice-atualizacao-codice-update-check; } || true
    docker rm -f codice-atualizacao-codice-update-check >/dev/null 2>&1 || true
    docker compose down -v >/dev/null 2>&1 || true
  fi
  # The updater writes as root.
  rm -rf "$work" 2>/dev/null || sudo -n rm -rf "$work" || true
  exit "$rc"
}
trap end EXIT
version() { curl -fsS --max-time 5 "$site/device/info" 2>/dev/null | jq -r .version; }
api() { curl -fsS --max-time 60 -X "$1" "$site$2" -H "Authorization: Bearer $token" -H 'Content-Type: application/json' -d "${3:-$empty}"; }

sh "$script" --defaults --dir "$dir" --port $port --updater
cd "$dir"
token=$(curl -fsS "$site/auth/setup" -H 'Content-Type: application/json' \
  -d "{\"username\":\"owner\",\"email\":\"owner@example.com\",\"password\":\"$password\"}" | jq -r .token)

# GitHub answers a machine without an account only so many times an hour, and the ones of CI share addresses.
i=0
until [ "$(api POST /admin/updates/check | jq -r '.ready and (.checkFailed | not)')" = true ]; do
  again 20 "it does not get ready to update"
  sleep 6
done
secrets=$(grep -E '^(POSTGRES|REDIS|JWT|CODICE_SECRET)' .env | sha256sum)
api POST /admin/updates/run "{\"version\":\"$to\",\"password\":\"$password\"}" >/dev/null

i=0
while :; do
  case "$(status | jq -r .state 2>/dev/null)" in succeeded) break ;; failed | rolled_back | stuck) fail "the update did not go through" ;; esac
  again 120 "the update did not end"
  sleep 5
done
i=0
until [ "$(version)" = "$to" ]; do
  again 30 "the site does not answer as $to"
  sleep 2
done
[ "$(api GET /auth/me | jq -r .username)" = owner ] || fail "the owner had to sign in again"
grep -qx "CODICE_VERSION=$to" .env || fail "the .env was not updated"
[ "$(grep -E '^(POSTGRES|REDIS|JWT|CODICE_SECRET)' .env | sha256sum)" = "$secrets" ] || fail "the secrets changed"
old=$(docker compose ps --format '{{.Service}} {{.Image}}' | grep '/codice-' | grep -v ":$to\$" || true)
[ -z "$old" ] || fail "still on the old version: $old"
echo "all good: $from -> $to"
