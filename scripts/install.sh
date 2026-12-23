#!/bin/sh
# Installs Códice on this machine, from a published version.
#
#   curl -fLO https://github.com/ocnaibill/codice/releases/latest/download/install.sh
#   sh install.sh
#
# It asks where to install, on which port, who may reach it and whether the panel may install new versions; makes the secrets;
# and starts everything. It never touches an installation that is already there, and it does not install Docker.
# `sh install.sh --help` shows how to run it without questions.
#
# The release fills in the two lines below. A copy from the repository does not have them, and says so.
VERSION=""
COMPOSE_SHA256=""

set -eu

REPO=https://github.com/ocnaibill/codice
GUIDE=$REPO/blob/main/docs/Codice_Guia_de_Operacao.md
FILE=docker-compose.full.yml
NEEDS_GB=6 # about 1.2 GB to download, 3.5 GB unpacked, and room for the database to start
TMP=""
NET=""
FAILED="Não instalei"

usage() {
  cat <<TXT
Uso: sh install.sh [opções]

Sem opções, pergunta o que precisa. Com elas, não pergunta o que já foi dito:

  --dir PASTA    onde instalar (padrão: $HOME/codice)
  --port PORTA   porta do site (padrão: 8080)
  --lan          outros aparelhos da rede podem abrir (padrão: só esta máquina)
  --updater      liga as atualizações pelo painel. O serviço que as faz controla o
                 Docker desta máquina, o que vale tanto quanto ser root nela
  --defaults     não pergunta nada: o que não foi dito fica no padrão
  --help         mostra isto
TXT
}

say() { printf '%s\n' "$*"; }
die() {
  printf '\n%s: %s\n' "$FAILED" "$*" >&2
  exit 1
}
cleanup() {
  [ -z "$TMP" ] || rm -rf "$TMP"
  [ -z "$NET" ] || docker network rm "$NET" >/dev/null 2>&1 || true
}

# The answers come from the terminal, not from the standard input, which is this very script in `curl ... | sh`.
ask() {
  printf '%s' "$1" >/dev/tty
  IFS= read -r REPLY </dev/tty || REPLY=""
}
secret() { od -An -N"$1" -tx1 /dev/urandom | tr -d ' \n'; }
sha256() { if command -v sha256sum >/dev/null; then sha256sum "$1"; else shasum -a 256 "$1"; fi | cut -d' ' -f1; }
valid_port() {
  case "$1" in '' | *[!0-9]* | 0* | ??????*) return 1 ;; esac
  [ "$1" -le 65535 ]
}
# Nobody answers on a free port: curl then says 7, connection refused.
port_free() {
  rc=0
  curl -s -o /dev/null --noproxy '*' --max-time 3 "http://127.0.0.1:$1/" || rc=$?
  [ "$rc" = 7 ]
}
dc() { (cd "$DIR" && docker compose "$@"); }

check_machine() {
  command -v curl >/dev/null || die "falta o curl nesta máquina."
  command -v docker >/dev/null || die "falta o Docker. Instale por https://docs.docker.com/engine/install/ e rode de novo."
  if ! info=$(docker info --format '{{.OSType}}/{{.Architecture}} {{.DockerRootDir}}' 2>/dev/null); then
    die "o Docker está instalado, mas não respondeu. Veja se ele está rodando e se este usuário pode usá-lo (ou rode com sudo)."
  fi
  docker compose version >/dev/null 2>&1 || die "falta o Compose v2 (o comando 'docker compose'). Veja https://docs.docker.com/compose/install/"
  case "$info" in
    linux/x86_64\ * | linux/amd64\ *) ;;
    *) die "as imagens publicadas são para processadores x86-64 (amd64), e aqui é ${info%% *}. Dá para construir a partir do código: $REPO#readme" ;;
  esac
  # With Docker Desktop the folder is inside its virtual machine: the disk that counts is then the one of the home folder.
  disk=${info#* }
  [ -d "$disk" ] || disk=$HOME
  free=$(df -Pk "$disk" | awk 'NR == 2 { print int($4 / 1048576) }')
  [ "$free" -ge "$NEEDS_GB" ] || die "há $free GB livres em $disk, e são precisos ao menos $NEEDS_GB GB, fora os seus livros."
}

# Everything that would mean an installation is already there. Sets DIR (absolute) and PROJECT.
check_folder() {
  # A ~ typed as an answer is only text.
  # shellcheck disable=SC2088
  case "$DIR" in
    "~") DIR=$HOME ;;
    "~/"*) DIR=$HOME/${DIR#"~/"} ;;
  esac
  case "$DIR" in /*) ;; *) DIR=$(pwd)/$DIR ;; esac
  DIR=${DIR%/}
  case "$DIR" in '' | *[:,]*) die "a pasta não pode ser a raiz nem ter dois-pontos ou vírgula no nome." ;; esac
  [ ! -e "$DIR" ] || [ -d "$DIR" ] || die "$DIR existe e não é uma pasta."
  for f in "$DIR"/.env "$DIR"/docker-compose*.y*ml "$DIR"/compose*.y*ml; do
    [ ! -e "$f" ] || die "já existe uma instalação em $DIR (achei ${f##*/}), e não mexo nela.
Se foi este instalador que parou no meio, continue com:
  cd '$DIR' && docker compose pull && docker compose up -d
Para atualizar uma que já funciona, veja a seção 3 de $GUIDE"
  done
  PROJECT=$(basename "$DIR" | tr '[:upper:]' '[:lower:]' | tr -cd 'a-z0-9_-' | sed 's/^[_-]*//')
  PROJECT=${PROJECT:-codice}
  label=label=com.docker.compose.project=$PROJECT
  used=$(docker ps -aq --filter "$label" && docker volume ls -q --filter "$label") || die "o Docker não respondeu."
  [ -z "$used" ] || die "o Docker já tem contêineres ou dados de um projeto chamado '$PROJECT', e não mexo neles.
Escolha uma pasta com outro nome."
}

# The network has a fixed range, which another one of this machine may already use. Only Docker can tell: it refuses the overlap.
pick_subnet() {
  n=77
  while [ "$n" -le 99 ]; do
    NET=codice-instalador-$$
    if docker network create --subnet "172.30.$n.0/24" "$NET" >/dev/null 2>&1; then
      docker network rm "$NET" >/dev/null
      NET=""
      SUBNET=172.30.$n
      return
    fi
    n=$((n + 1))
  done
  NET=""
  die "não achei uma faixa de rede livre para o Docker entre 172.30.77.0 e 172.30.99.0."
}

write_env() {
  (
    umask 077
    set -C # never over a file that appeared meanwhile
    cat >"$DIR/.env" <<TXT
# Feito pelo instalador do Códice. Guarde uma cópia deste arquivo FORA desta máquina:
# ele tem as senhas da instância e não vai em nenhum backup.
# Tudo o que dá para ajustar: $REPO/blob/main/.env.example

COMPOSE_PROJECT_NAME=$PROJECT
COMPOSE_FILE=$FILE
COMPOSE_PROFILES=$PROFILES

# A versão instalada. Quem atualiza pelo painel não precisa mexer aqui.
CODICE_VERSION=$VERSION

# 127.0.0.1: só esta máquina abre o site. 0.0.0.0: os outros aparelhos da rede também.
CODICE_BIND=$BIND
CODICE_PORT=$PORT
CODICE_SUBNET=$SUBNET.0/24
CODICE_FRONTEND_IP=$SUBNET.10

POSTGRES_PASSWORD=$(secret 24)
REDIS_PASSWORD=$(secret 24)
JWT_SECRET=$(secret 32)
CODICE_SECRET_KEY=$(secret 32)
TXT
  )
}

main() {
  DIR="" PORT="" BIND="" PROFILES="" UPDATER="" ASK=yes
  while [ $# -gt 0 ]; do
    case "$1" in
      --dir | --port)
        [ -n "${2:-}" ] || die "falta o valor de $1."
        if [ "$1" = --dir ]; then DIR=$2; else PORT=$2; fi
        shift
        ;;
      --lan) BIND=0.0.0.0 ;;
      --updater) UPDATER=yes ;;
      --defaults) ASK=no ;;
      --help | -h) usage; return ;;
      *) usage >&2; die "não conheço a opção $1." ;;
    esac
    shift
  done
  [ -n "$VERSION" ] && [ -n "$COMPOSE_SHA256" ] || die "esta cópia veio do código e não sabe que versão instalar.
Pegue a publicada: $REPO/releases/latest/download/install.sh"
  if [ "$ASK" = yes ] && ! (: </dev/tty) 2>/dev/null; then
    die "não há um terminal para as perguntas. Use --defaults (veja --help)."
  fi
  trap cleanup EXIT
  trap 'exit 130' INT TERM HUP

  say "Códice $VERSION: conferindo esta máquina..."
  check_machine

  if [ -z "$DIR" ] && [ "$ASK" = yes ]; then
    ask "
Em que pasta instalar? [$HOME/codice] "
    DIR=$REPLY
  fi
  DIR=${DIR:-$HOME/codice}
  check_folder

  if [ -z "$PORT" ] && [ "$ASK" = yes ]; then
    while :; do
      ask "Em que porta o site abre? [8080] "
      PORT=${REPLY:-8080}
      if ! valid_port "$PORT"; then
        say "A porta é um número de 1 a 65535."
      elif ! port_free "$PORT"; then
        say "A porta $PORT já está em uso."
      else
        break
      fi
    done
  fi
  PORT=${PORT:-8080}
  valid_port "$PORT" || die "a porta é um número de 1 a 65535."
  port_free "$PORT" || die "a porta $PORT já está em uso. Escolha outra com --port."

  if [ -z "$BIND" ] && [ "$ASK" = yes ]; then
    ask "
Quem pode abrir o site?
  1) só esta máquina (ou um proxy com HTTPS que rode nela)
  2) também os outros aparelhos da sua rede
Escolha [1] "
    [ "$REPLY" != 2 ] || BIND=0.0.0.0
  fi
  BIND=${BIND:-127.0.0.1}

  if [ -z "$UPDATER" ] && [ "$ASK" = yes ]; then
    ask "
Instalar versões novas pelo painel?
  O serviço que faz isso controla o Docker desta máquina, o que vale tanto
  quanto ser root nela. Sem ele, o painel avisa da versão nova e você atualiza
  por comando. Dá para ligar ou desligar depois.
Digite sim para ligar, ou só Enter para deixar desligado: "
    case "$REPLY" in [Ss][Ii][Mm] | [Ss]) UPDATER=yes ;; esac
  fi
  [ "$UPDATER" != yes ] || PROFILES=updater

  say ""
  say "Baixando a configuração da versão $VERSION..."
  TMP=$(mktemp -d)
  curl -fsSL --retry 3 -o "$TMP/$FILE" "$REPO/releases/download/v$VERSION/$FILE" || die "não consegui baixar o $FILE do GitHub."
  [ "$(sha256 "$TMP/$FILE")" = "$COMPOSE_SHA256" ] || die "o $FILE baixado não é o desta versão. Tente de novo; se repetir, avise em $REPO/issues"
  pick_subnet

  # What is set in this terminal would win over the .env, now and not in the next start.
  # shellcheck disable=SC2046,SC2016
  unset $(grep -oE '\$\{[A-Z_0-9]+' "$TMP/$FILE" | tr -d '${' | sort -u) COMPOSE_FILE COMPOSE_PROFILES COMPOSE_PROJECT_NAME COMPOSE_ENV_FILES

  mkdir -p "$DIR/ldap" || die "não consegui criar a pasta $DIR."
  cp "$TMP/$FILE" "$DIR/$FILE"
  write_env || die "não consegui escrever o arquivo $DIR/.env."

  FAILED="A instalação parou"
  say "Baixando os programas (cerca de 1,2 GB)..."
  dc pull || die "o download parou. A pasta $DIR está pronta; para continuar:
  cd '$DIR' && docker compose pull && docker compose up -d"
  say "Ligando..."
  if ! dc up -d --wait --wait-timeout 300; then
    dc ps -a || true
    die "algum serviço não ficou saudável. Nada foi apagado. Para ver o motivo:
  cd '$DIR' && docker compose logs --tail 50
O que costuma ser: $GUIDE"
  fi
  curl -fsS -o /dev/null --noproxy '*' --max-time 10 "http://127.0.0.1:$PORT/healthz" || die "os serviços subiram, mas o site não respondeu na porta $PORT. Veja: cd '$DIR' && docker compose ps"

  say ""
  say "Pronto: o Códice $VERSION está no ar."
  say ""
  say "  Abra agora  http://localhost:$PORT"
  if [ "$BIND" = 0.0.0.0 ]; then
    ip=$(hostname -I 2>/dev/null | cut -d' ' -f1) || ip=""
    say "  Na rede     http://${ip:-ENDEREÇO-DESTA-MÁQUINA}:$PORT"
    say ""
    say "  Quem abrir primeiro cria a conta de dono: faça isso já."
    say "  Não exponha esta porta à internet: para isso, ponha um proxy com HTTPS na frente."
  else
    say "  A primeira visita cria a conta de dono."
  fi
  say ""
  say "  Guarde uma cópia de $DIR/.env fora desta máquina: ele tem as senhas da"
  say "  instância e não vai em nenhum backup."
  say "  Os backups são com você. Como agendar, e o resto da rotina:"
  say "  $GUIDE"
}

main "$@"
