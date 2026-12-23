#!/bin/sh
# Runs the installer for real and checks what it leaves. For CI, or a Docker of your own that can be thrown away: it starts a
# whole instance and removes it at the end.
#
#   scripts/install-check.sh path/to/install.sh    # one with the version filled in
set -eu
script=$(cd "$(dirname "$1")" && pwd)/$(basename "$1")
version=$(sed -n 's/^VERSION="\(.*\)"$/\1/p' "$script")
work=$(mktemp -d)
dir="$work/Codice Teste"
port=18099
ok() { echo "ok: $*"; }
fail() { echo "FAILED: $*" >&2; exit 1; }
# One more turn of a wait, up to so many.
again() { i=$((i + 1)); [ "$i" -lt "$1" ] || fail "$2"; }
end() {
  rc=$?
  [ ! -f "$dir/.env" ] || (cd "$dir" && { [ "$rc" = 0 ] || docker compose ps -a; docker compose down -v >/dev/null 2>&1; }) || true
  [ -z "${blocker:-}" ] || kill "$blocker" 2>/dev/null || true
  rm -rf "$work"
  exit "$rc"
}
trap end EXIT
# It must refuse, say why, and leave no folder behind.
refused() {
  why=$1 && shift
  if sh "$script" "$@" >"$work/out" 2>&1; then fail "accepted: $*"; fi
  grep -q "$why" "$work/out" || { cat "$work/out"; fail "refused for another reason: $*"; }
  ok "refused ($why)"
}

refused 'não conheço a opção' --nope
refused 'não pode ser a raiz' --defaults --dir /
refused 'de 1 a 65535' --defaults --dir "$dir" --port 70000
python3 -m http.server --bind 127.0.0.1 $port >/dev/null 2>&1 & blocker=$!
sleep 2
refused 'já está em uso' --defaults --dir "$dir" --port $port
kill $blocker
wait $blocker 2>/dev/null || true
blocker=""
[ ! -e "$dir" ] || fail "a refusal left a folder"
sed 's/^COMPOSE_SHA256=.*/COMPOSE_SHA256="0"/' "$script" >"$work/wrong.sh"
right=$script script="$work/wrong.sh"
refused 'não é o desta versão' --defaults --dir "$dir" --port $port
script=$right
[ ! -e "$dir" ] || fail "a wrong download left a folder"

# The default range is taken, and the terminal has a variable of the same name as one of the file.
docker network create --subnet 172.30.77.0/24 "install-check-$$" >/dev/null
rc=0
POSTGRES_PASSWORD=from-the-terminal CODICE_VERSION=0.0.1 sh "$script" --defaults --dir "$dir" --port $port --updater >"$work/out" 2>&1 || rc=$?
docker network rm "install-check-$$" >/dev/null
cat "$work/out"
[ $rc = 0 ] || fail "it did not install"
[ "$(curl -fsS "http://127.0.0.1:$port/device/info" | sed 's/.*"version":"\([^"]*\)".*/\1/')" = "$version" ] || fail "another version runs"
ok "version $version answers"
cd "$dir"
[ "$(find .env -perm 600)" = .env ] || fail "others can read the .env"
grep -q '^CODICE_SUBNET=172.30.78.0/24$' .env || fail "the range of the network"
for name in POSTGRES_PASSWORD REDIS_PASSWORD JWT_SECRET CODICE_SECRET_KEY; do
  value=$(sed -n "s/^$name=//p" .env)
  [ ${#value} -ge 48 ] || fail "$name is weak"
  ! grep -q "$value" "$work/out" || fail "$name was shown"
done
ok "secrets made, and not shown"
docker compose port frontend 8080 | grep -q "^127.0.0.1:$port$" || fail "it listens on more than this machine"
docker compose ps --services --status running | grep -q '^updater$' || fail "the updater does not run"
i=0
until docker compose exec -T backend cat /updates/alive.json >/dev/null 2>&1; do
  again 30 "the updater gives no sign"
  sleep 2
done
ok "the updater is on"

cp .env "$work/before"
refused 'já existe uma instalação' --defaults --dir "$dir" --port 18100
cmp -s .env "$work/before" || fail "the .env changed"
mkdir "$work/other" && refused 'já tem contêineres ou dados' --defaults --dir "$work/other/codiceteste" --port 18100
echo "all good"
