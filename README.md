# Códice 📚

> Estado atual, decisões e próximos passos: [documentação do projeto](docs/README.md). O histórico abaixo descreve os sprints iniciais; consulte também a [validação da base de 19/09/2026](docs/Codice_Validacao_Base_2026-09-19.md).

A complete, modern, and open-source system for managing and consuming digital libraries (Homelab). Códice supports fiction books (EPUB, PDF), manga/comic collections (CBZ, CBR), plain text (TXT, MD), and audiobooks — with a specialized metadata extraction pipeline and OPDS 1.2 catalog for mobile app compatibility.

## 🏗️ Architecture

Códice is built with a focus on performance, resilience, and low resource consumption, ideal for running on local servers (Homelabs).

| Layer | Technology | Purpose |
|-------|-----------|---------|
| **Backend (API & OPDS)** | Go (Chi router, PostgreSQL, Redis) | REST API, auth, page streaming, file serving, OPDS 1.2 |
| **Worker** | Python (PyMuPDF, lxml, Redis Streams) | Metadata extraction + enrichment via external providers |
| **Database** | PostgreSQL (with GIN indexes) | Works, tags, authors, user progress, media status |
| **Queue** | Redis Streams + Redis PubSub | Async ingestion tasks + real-time WebSocket events |
| **Frontend** | React (Vite) + TanStack Query + Zustand + Tailwind CSS | UI: library, readers (PDF/EPUB/CBZ/TXT/MD/audio), metadata editor |

## ✨ Features

- **Multi-format readers**: PDF, EPUB, CBZ, CBR, TXT, MD, MP3, M4A, OGG, FLAC
- **Server-side page streaming**: CBZ/CBR pages served individually via `archive/zip`, no full download to browser
- **4 reading modes**: LTR, RTL (manga), Webtoon (scroll), Double-page spread
- **Metadata extraction**: Format-specific extractors (EPUB OPF, PDF Document Info, ComicInfo.xml, filename-based)
- **Metadata enrichment**: Google Books API, OpenLibrary, ComicVine (pluggable provider registry)
- **Media status lifecycle**: UNKNOWN → ANALYZING → READY / ERROR (inspired by Komga)
- **OPDS 1.2 catalog**: Compatible with Panels, Chunky, Mihon, KOReader, Moon+ Reader
- **Security**: JWT auth, rate limiting, controlled registration, environment-based middleware
- **Server-side search & pagination**: SQL LIKE queries, paginated responses

## 🐳 Instalação com Docker Compose

> Para manter uma instância no ar (rotina, atualização, backup, recuperação, problemas comuns), veja o [guia de operação](docs/Codice_Guia_de_Operacao.md).

O `docker-compose.full.yml` sobe a pilha inteira em contêineres: PostgreSQL, Redis, a API, o worker e o site (nginx). Precisa de Docker com o plugin Compose v2.

### Com o instalador

Numa máquina com processador x86-64 (amd64) e uns 6 GB livres, fora os livros:

```bash
curl -fLO https://github.com/ocnaibill/codice/releases/latest/download/install.sh
```

```bash
sh install.sh
```

É um script só, para ler antes de rodar se quiser. Ele pergunta em que pasta instalar, em que porta, se os outros aparelhos da rede podem abrir e se as versões novas podem ser instaladas pelo painel (o serviço que faz isso controla o Docker da máquina; desligado, a menos que você diga sim). Depois gera as senhas, baixa a versão mais recente e liga tudo. Não instala o Docker e não mexe numa instalação que já existe. Para rodar sem perguntas, veja `sh install.sh --help`.

No fim, **guarde uma cópia do `.env` fora da máquina** e agende o backup. Na pasta da instalação, `docker compose ps`, `logs` e `up -d` funcionam sem mais nada: onde este texto e o guia usam `-f docker-compose.full.yml`, pode deixar de fora.

### À mão

```bash
cp .env.example .env
```

Edite o `.env` e troque **todos os valores de exemplo** por segredos seus, ao menos `POSTGRES_PASSWORD`, `REDIS_PASSWORD` e `JWT_SECRET` (por exemplo com `openssl rand -hex 24`; use caracteres seguros para URL, porque as duas senhas vão em endereços de conexão). A API se recusa a subir com o `JWT_SECRET` de exemplo. Depois:

```bash
docker compose -f docker-compose.full.yml up -d --build
```

**Com uma versão publicada**, sem compilar (imagens para `linux/amd64`): use o `docker-compose.full.yml` que vem nos arquivos do [release](https://github.com/ocnaibill/codice/releases), escreva o número dela no `.env` (`CODICE_VERSION=X.Y.Z`) e, no lugar do comando acima, rode `docker compose -f docker-compose.full.yml pull` e `docker compose -f docker-compose.full.yml up -d`. As novidades de cada versão estão no [CHANGELOG](CHANGELOG.md), e o [guia de operação](docs/Codice_Guia_de_Operacao.md) explica como atualizar pelo painel.

Abra `http://localhost:8080`: na primeira visita você cria o **dono** da instância. As migrações do banco rodam sozinhas quando a API sobe, e os serviços esperam uns pelos outros (banco e Redis saudáveis, depois a API, depois o site e o worker).

**Onde ficam os dados.** Em dois volumes do Docker: `codice_pgdata` (banco) e `codice_storage` (a biblioteca e as capas). Derrubar (`down`) não os apaga; `down -v` apaga. **O Códice não agenda backups: você agenda o comando abaixo.** Faça um backup **antes de atualizar**: depois de `git pull`, um `up -d --build` refaz as imagens e aplica as migrações novas.

### Backup e restauração

O comando `codice-admin` (dentro da imagem da API) faz um pacote com o banco, a lista de todos os arquivos com seus hashes e, com `--include-files`, os arquivos e as capas. O banco e a lista saem do **mesmo instantâneo**, então concordam mesmo que alguém envie um livro durante o backup. **Sessões, tokens de aplicativo, convites e links de redefinição nunca entram no pacote**: uma restauração não pode reviver uma credencial que foi revogada depois do backup. **O registro de entradas** (Administração → Entradas: endereços e tentativas de login, guardados por um prazo que o dono define) **também não entra**: um pacote que sobrevivesse a esse prazo quebraria a promessa de apagar. Com uma frase-senha, o pacote é criptografado (com [age](https://age-encryption.org)); **guarde a frase fora do servidor**, porque sem ela o pacote não abre. Sem criptografia, o pacote guarda os hashes de senha e as notas de todo mundo.

**Fazer um backup.** O script `scripts/backup.sh` faz o pacote (banco, lista de arquivos **e os próprios arquivos**), grava-o com permissão `600` na pasta que você indicar, com o nome `codice-backup-AAAAMMDD-HHMMSS.tar.age`, e aplica a retenção (7 diários, 4 semanais e 3 mensais; `--daily`, `--weekly` e `--monthly` mudam isso). Um backup que falha não deixa arquivo parcial e sai com erro.

```bash
export CODICE_BACKUP_PASSPHRASE='uma frase longa, guardada fora do servidor'
scripts/backup.sh /mnt/backups/codice
```

O backup roda **como o usuário do contêiner (10001)**, que é dono da biblioteca: os arquivos são gravados com permissão `600` e só ele os lê. Por isso não rode o backup com `--user "$(id -u)"` (o comando recusa, dizendo que não consegue ler um arquivo, em vez de fazer um pacote sem a biblioteca). O pacote segue para um arquivo seu pela saída padrão (`codice-admin backup --out -`), e as mensagens vão para a saída de erro. Sem `--include-files`, o pacote leva só o banco e a lista de arquivos: use isso se você já copia a biblioteca com outra ferramenta (snapshots, restic, Borg); nesse caso chame `codice-admin backup` você mesmo.

**Agendar.** O padrão é um por dia: em *Administração → Sistema* aparecem a data do último backup, o nome do pacote (o dono vê o caminho), se ele já foi **verificado** (`verify-backup`, e se foi só lido ou também ensaiado), se está **no mesmo disco do acervo** e o espaço livre; o aviso fica vermelho depois de um dia e meio. A página só **mostra**: fazer e restaurar o backup continuam sendo comandos no servidor. O `scripts/backup.sh` já registra o caminho do pacote (`--as-path`); se você chamar `codice-admin backup --out -` à mão, acrescente `--as-path CAMINHO` para o painel saber onde ele está. Por exemplo, no `cron` (`crontab -e`), todo dia às 3h:

```
0 3 * * * CODICE_BACKUP_PASSPHRASE="$(cat /etc/codice-frase)" /caminho/do/codice/scripts/backup.sh /mnt/backups/codice
```

**Fazer e verificar pelo painel (o dono).** Em *Administração → Sistema* o dono pode **fazer um backup agora** e **verificar** um pacote da pasta (`verify-backup --deep`: lê o pacote inteiro e ensaia a restauração num banco temporário). Para isso o servidor precisa de **duas coisas**: a pasta dos pacotes (`CODICE_BACKUP_DIR`, que na pilha é o volume `/backups`; use `CODICE_BACKUP_HOST_DIR` para outro disco, numa pasta do usuário 10001) e **um arquivo com a frase de segurança** (`CODICE_BACKUP_PASSPHRASE_FILE`, por exemplo `./ldap/backup-passphrase`, visto como `/app/ldap/backup-passphrase`; 8 caracteres no mínimo; guarde uma cópia **fora** do servidor). Sem o arquivo os botões ficam desligados e o painel diz o que falta. As regras: **o pacote sai sempre criptografado** (a frase nunca passa pelo navegador), vai **só** para a pasta configurada (nenhum pedido escolhe caminho), **a senha do dono é pedida de novo** a cada ação, **um trabalho de cada vez**, e tudo vai para o log de auditoria. **Restaurar e baixar o pacote continuam fora do navegador**: restaurar troca o banco que está no ar, e baixar entregaria o banco inteiro a quem roubar uma sessão. O trabalho roda no processo da API (que tem o `pg_dump`) e, enquanto dura, outros trabalhos de arquivos da API esperam. A retenção (apagar os antigos) **não** é feita pelo painel: use `scripts/backup.sh` ou `codice-admin prune-backups`.

A retenção só considera arquivos com o nome de um pacote e, chamada à mão (`codice-admin prune-backups`), sem `--yes` só mostra o plano.

**Conferir sem restaurar.** `verify-backup` lê o pacote inteiro e confere cada hash contra o manifesto; com `--deep` ele **ensaia a restauração** num banco temporário (que apaga em seguida), compara o que voltou e diz quanto tempo levou. Faça isso de vez em quando: um backup que nunca foi restaurado não é uma garantia.

```bash
docker compose -f docker-compose.full.yml run --rm --no-deps -T --user "$(id -u):$(id -g)" \
  -e CODICE_BACKUP_PASSPHRASE -v /mnt/backups/codice:/backups:ro \
  backend codice-admin verify-backup --deep /backups/codice-backup-AAAAMMDD-HHMMSS.tar.age
```

**Restaurar** (numa máquina nova, ou depois de perder os volumes). Traga o seu `.env` (os segredos **não** vão no pacote), suba só o banco e o Redis, restaure e então suba o resto:

```bash
docker compose -f docker-compose.full.yml up -d postgres redis
docker compose -f docker-compose.full.yml run --rm --no-deps -T -e CODICE_BACKUP_PASSPHRASE backend \
  codice-admin restore --in - < /mnt/backups/codice/codice-backup-AAAAMMDD-HHMMSS.tar.age
docker compose -f docker-compose.full.yml up -d
```

Antes de tocar em qualquer coisa, o comando lê e confere o pacote **inteiro** (hashes, formato, versão do esquema, nomes de arquivo perigosos) e recusa um pacote corrompido, incompleto ou de um Códice mais novo. Os arquivos entram sem sobrescrever nenhum diferente; depois ele confere o hash de cada arquivo da lista (os que faltam ficam marcados como ausentes na biblioteca) e migra o esquema para a versão atual. Todos precisam entrar de novo, e tokens de aplicativo e convites precisam ser emitidos de novo; o dono vê um aviso de que a instância foi restaurada.

Numa instância que **já tem dados**, a restauração é recusada até você pedir `--overwrite` (e digitar o nome do banco, a não ser que use `--yes`). Mesmo assim o banco atual **não é apagado**: é renomeado para `<banco>_before_restore_<hora>` e fica lá, e o comando diz como apagá-lo quando você tiver certeza. Pare a API e o worker antes (`docker compose ... stop backend worker frontend`): o comando recusa se houver alguém conectado.

### Ensaio de restauração e quanto tempo ela leva

Um backup só vale se você já viu a restauração funcionar, e o tempo dela (o seu RTO) depende do tamanho do **seu** acervo. Faça o ensaio num projeto de compose separado, com volumes, rede e porta próprios, sem tocar na instância que está no ar. Os segredos do ensaio podem ser outros (o pacote não os leva):

```bash
cat > /tmp/ensaio.env <<EOF
POSTGRES_PASSWORD=$(openssl rand -hex 16)
REDIS_PASSWORD=$(openssl rand -hex 16)
JWT_SECRET=$(openssl rand -hex 32)
CODICE_PORT=18081
CODICE_SUBNET=172.30.78.0/24
CODICE_FRONTEND_IP=172.30.78.10
EOF
E="docker compose -p codice-ensaio --env-file /tmp/ensaio.env -f docker-compose.full.yml"
$E up -d postgres redis
time $E run --rm --no-deps -T -e CODICE_BACKUP_PASSPHRASE backend \
  codice-admin restore --in - < /mnt/backups/codice/codice-backup-AAAAMMDD-HHMMSS.tar.age
$E up -d      # e abra http://127.0.0.1:18081: entre com a conta do dono e confira a biblioteca
```

O `time` é o tempo de restauração; o próprio comando também o divide (leitura e conferência do pacote, arquivos, banco). Para descartar o ensaio: `$E down -v` (o `-p codice-ensaio` garante que só os volumes do ensaio vão embora: confira que `$E` está definido antes). Se você só quer saber se o pacote está íntegro e quanto o banco leva, sem montar outra pilha, `verify-backup --deep` (acima) faz isso; ele **não** conta o tempo de gravar os arquivos.

**O que medimos** (sintético, num Mac com Docker Desktop e PostgreSQL 16; o disco do seu servidor decide a maior parte):

| Acervo | Pacote | Backup | Restauração |
|---|---|---|---|
| 1.500 obras, 188 MiB em arquivos de 128 KiB | 189 MiB | 0,5 s | 1,6 s (arquivos 0,5 s, banco 0,6 s) |
| 20.000 obras, 200 mil notas, arquivos de 1 KiB | 41 MiB | 1,4 s | 5,2 s (arquivos 2,1 s, banco 1,5 s) |
| 60.000 obras, 600 mil notas, arquivos de 1 KiB | 122 MiB | 6,6 s | 23,5 s (arquivos 14,0 s, banco 2,6 s) |

A forma importa mais que os números: com **arquivos grandes** o tempo é o do disco (aqui, algumas centenas de MiB/s); com **muitos arquivos pequenos** é por arquivo (cerca de 0,25 ms cada, entre gravar e conferir o hash); o **banco** leva poucos segundos mesmo com centenas de milhares de registros; a criptografia soma uma fração de segundo fixa. Ou seja, para um acervo grande a restauração dura, na prática, o tempo de copiar os arquivos para o disco novo (num HDD ou numa rede, muito mais que aqui). **Ainda não foi medido com o acervo real do mantenedor.**

**O texto para a busca por conteúdo não vai no pacote** (é derivado dos arquivos e grande): depois de restaurar, o Códice o extrai de novo em segundo plano, e a busca por conteúdo volta quando isso termina (acompanhe em *Administração → Trabalhos*). **A exceção é o que o OCR leu das páginas escaneadas** (`ocr_pages`): refazê-lo levaria horas e é só texto, então ele **vai no pacote** (o manifesto conta as páginas, e o restore e o `verify-backup --deep` conferem a contagem), e o texto de um PDF escaneado volta a ser feito a partir dessas páginas, sem ler imagem nenhuma e sem precisar do serviço de OCR no ar. **O que o pacote não tem, e você precisa guardar por conta própria:** o `.env` e os segredos (`JWT_SECRET`, senhas), a pasta `ldap/`, as pastas da sua biblioteca externa (modo referenciado), e o Redis (não guarda nada que se perca). **Versões:** o `pg_dump` precisa ser da mesma versão principal do servidor (a imagem já traz o cliente 15, igual ao `postgres:15` do compose); se você trocar a versão do PostgreSQL, troque o pacote `postgresql15-client` no `backend/Dockerfile`. O comando recusa fazer um backup com um `pg_dump` mais novo que o servidor, porque ele não restauraria. Fora de contêiner, use `go run ./cmd/codice-admin backup ...` (ou o binário) com `DATABASE_URL`, `CODICE_STORAGE_PATH` e, se preciso, `PG_DUMP` e `PG_RESTORE`.

**Rede e HTTPS.** Por padrão o site só escuta em `127.0.0.1`. Para abrir a outros aparelhos da sua rede, defina `CODICE_BIND=0.0.0.0`. Para a internet, deixe em `127.0.0.1` e ponha na frente um proxy reverso ou um túnel (Caddy, Traefik, Cloudflare Tunnel...) apontando para `http://127.0.0.1:8080`, e use HTTPS lá: o Códice não termina TLS. Só o site tem porta publicada; a API, o banco e o Redis ficam na rede interna.

**Quem é o cliente.** O login tem limite de 10 tentativas por minuto por cliente. Atrás do nginx, a API só acredita no cabeçalho `X-Forwarded-For` que vem do contêiner do site (endereço fixo `CODICE_FRONTEND_IP`), então um cabeçalho forjado não escapa do limite. Se o seu proxy ou túnel roda **no próprio host**, as conexões dele chegam ao contêiner vindas do gateway da rede (o endereço `.1` de `CODICE_SUBNET`, por padrão `172.30.77.1`): sem avisar a API, todos os usuários dividiriam o mesmo limite. Nesse caso defina `CODICE_TRUSTED_PROXIES=172.30.77.10,172.30.77.1`, sabendo que isso significa "acredite no que o proxy do host disser". Se a sub-rede padrão colidir com uma rede sua, mude `CODICE_SUBNET` e `CODICE_FRONTEND_IP`.

**Endereço público e os links do OPDS.** Os aplicativos de leitura seguem os links do catálogo OPDS **exatamente como estão escritos**, e não são navegadores: nada os sobe de `http://` para `https://`. Atrás de um proxy ou túnel que termina o TLS, a API só vê HTTP puro e, sem aviso, escreveria `http://` nos links (o token do aplicativo e o livro iriam em texto claro até o proxy). Há duas formas de acertar, e a primeira vale mais: **(1)** defina `CODICE_PUBLIC_URL=https://livros.example.com` (só esquema, endereço e porta, sem caminho; um valor errado impede a API de subir, com a mensagem dizendo o porquê): é o que vai em **todos** os links, sem depender do proxy; **(2)** sem ela, o site repassa o `X-Forwarded-Proto` que o proxy mandar e a API acredita nele **só** dos proxies de `CODICE_TRUSTED_PROXIES` (o mesmo critério do cabeçalho `X-Forwarded-For`); o proxy ou túnel precisa enviar o cabeçalho (o Cloudflare Tunnel envia). Se o domínio atende também em `http://`, vale ativar o redirecionamento para HTTPS no proxy (na Cloudflare, "Always Use HTTPS").

**Saúde.** `GET /healthz` (público) responde `ok`, `degraded` (o Redis caiu, mas nada se perde: os jobs vivem no PostgreSQL) ou `down` (sem banco, com HTTP 503), por componente e sem detalhes internos. É o que o healthcheck da API usa. **O worker**, que não tem porta, escreve um arquivo de batimento a cada vez que conversa com sucesso com a fila de jobs (parado, a cada consulta; rodando um job, a cada renovação do lease), e o healthcheck da imagem confere a idade dele: o contêiner fica `unhealthy` quando o processo está vivo mas **não alcança o banco** (na configuração padrão, depois de cerca de 3 minutos), e volta a `healthy` sozinho quando o banco volta. Isso não detecta um job que trava enquanto o worker continua renovando o lease. O limite de idade (`WORKER_HEALTH_MAX_AGE`) é derivado dos tempos do worker e raramente precisa mudar.

**Recuperar o acesso do dono** (só quem controla o servidor consegue):

```bash
docker compose -f docker-compose.full.yml exec backend codice-admin recover-owner --base-url https://seu.endereco
```

**Biblioteca que já existe no disco.** Para catalogar pastas sem copiá-las (modo referenciado), monte-as **no backend, no worker e no serviço de OCR**, com o mesmo caminho nos três, num arquivo `docker-compose.override.yml` ao lado, e depois autorize a pasta como dono em *Administração → Armazenamento*. **O OCR também precisa dela**: ele lê os PDFs escaneados no lugar onde estão, e sem a pasta os trabalhos de OCR falham com `FileNotFoundError` (foi o que a primeira rodada real no alpha mostrou, com 56 trabalhos). Somente leitura basta no OCR:

```yaml
services:
  backend:
    volumes:
      - /mnt/livros:/mnt/livros
  worker:
    volumes:
      - /mnt/livros:/mnt/livros
  ocr:
    volumes:
      - /mnt/livros:/mnt/livros:ro
```

Se o OCR já falhou por isso, monte a pasta e use "tentar de novo" na administração: os trabalhos que falharam por arquivo não encontrado passam.

Os contêineres rodam como o usuário 10001, então essa pasta precisa ser legível por ele (e gravável, se você quiser mover arquivos para dentro do acervo ou remover os originais).

**Limites de hoje.** O OCR (só a detecção existe) não roda. O backup não agenda a si mesmo (o `cron` acima é seu), e a data do último backup aparece na interface só para os backups feitos nesta instância depois da última restauração.

## 🔐 Login com Authentik (LDAP)

O Códice pode autenticar quem já tem conta no seu [Authentik](https://goauthentik.io) pelo protocolo LDAP. É opcional e vem desligado. O dono da instância **sempre** entra por senha local, e quem entra pelo diretório vira **leitor**: só o dono promove alguém a administrador.

O Authentik não fala LDAP sozinho. Quem fala é o **outpost LDAP**, um contêiner à parte que lê os usuários do Authentik e os apresenta como um diretório:

```
Códice (API) ──LDAPS──▶ outpost LDAP ──HTTPS (saída)──▶ seu Authentik
```

O outpost pode rodar em qualquer máquina que alcance o Authentik por HTTPS. Num homelab, o mais simples é rodá-lo na mesma máquina do Códice, publicando as portas só no `127.0.0.1`. **Não exponha 389/636 na rede nem na internet:** é a porta de login das suas contas.

Os exemplos usam `authentik.example.com` e `dc=ldap,dc=example,dc=com`; troque pelos seus. Feito e testado com o Authentik 2024.12; em outras versões os nomes dos campos podem mudar um pouco.

### 1. No Authentik

1. **Provider** (*Applications → Providers → Create → LDAP Provider*):
   - **Bind mode** e **Search mode**: *Direct*. No modo em cache, quem foi desativado pode continuar entrando até o cache renovar.
   - **Code-based MFA support**: desligado (o Códice não envia código TOTP junto da senha).
   - **Bind flow**: `default-authentication-flow` para começar; se o bind falhar por causa de captcha ou MFA no fluxo, crie um fluxo próprio só com identificação, senha e login. **Unbind flow**: `default-invalidation-flow`.
   - **Base DN**: um nome interno qualquer, por exemplo `dc=ldap,dc=example,dc=com`. Não precisa existir no DNS.
2. **Application** (*Applications → Applications → Create*): crie uma aplicação (por exemplo `Códice`) e ligue a ela o provider. Sem isso os binds são negados. Se quiser limitar quem entra, use os *Policy bindings* da aplicação.
3. **Conta de serviço** (*Directory → Users → Create Service Account*), por exemplo `codice-svc`. O Authentik mostra uma senha (token de app) **uma única vez**: guarde-a. No provider, em permissões, dê a essa conta a permissão **Search full LDAP directory**; sem ela a conta só enxerga a si mesma e ninguém consegue entrar.
4. **Certificado** (*System → Certificates → Generate*): gere um com o nome que o Códice usará para chegar ao outpost (`localhost`, se ele roda na mesma máquina), marcando o mesmo nome como nome alternativo (SAN). No provider, escolha esse certificado em **Certificate** e ponha o mesmo nome em **TLS Server name**. Baixe o certificado público (**não** a chave): será o `LDAP_CA_FILE` do Códice. Se for testar com `openssl`, use `-partial_chain`: o emissor dos certificados gerados pelo Authentik não vem no arquivo. O Códice exige LDAPS ou StartTLS e confere o certificado e o nome.
5. **Outpost** (*Applications → Outposts → Create*): tipo **LDAP**, selecionando o provider. Copie o token do outpost. Ele só serve ao contêiner do outpost; não vai para o Códice.

### 2. No servidor do Códice

Este é o caminho para quando a API roda direto na máquina (veja "Como rodar" em [`docs/README.md`](docs/README.md)), com **o outpost em contêiner**. Foi o testado contra um Authentik real. Para a pilha em Docker Compose, veja o fim desta seção.

**a) O outpost**, numa pasta fora do repositório (o token nunca deve entrar num repositório):

```bash
mkdir -p ~/authentik-outpost && cd ~/authentik-outpost
touch outpost.env && chmod 600 outpost.env
```

Escreva você mesmo, com `nano outpost.env`, o endereço e o token do outpost (passo 5 acima):

```
AUTHENTIK_HOST=https://authentik.example.com
AUTHENTIK_TOKEN=<token do outpost>
```

Crie o `docker-compose.yml` ao lado. O outpost publica as portas **só no localhost**:

```yaml
services:
  ldap-outpost:
    image: ghcr.io/goauthentik/ldap:${AUTHENTIK_TAG:?defina AUTHENTIK_TAG no arquivo .env desta pasta}
    restart: unless-stopped
    env_file: ./outpost.env
    ports:
      - "127.0.0.1:3389:3389"   # LDAP (com StartTLS)
      - "127.0.0.1:6636:6636"   # LDAPS
```

`AUTHENTIK_TAG` deve ser **exatamente a versão do seu Authentik** (aparece no menu da administração; o outpost precisa ser da mesma versão). Ela vai num `.env` desta pasta, sem segredo:

```bash
echo "AUTHENTIK_TAG=2024.12.1" > .env
docker compose up -d
```

Confira o log (`docker compose logs ldap-outpost`): devem aparecer `Starting LDAP server` e `Starting LDAP SSL server`. Se aparecerem avisos `websocket: bad handshake`, veja a tabela no fim.

**b) O certificado.** No passo 4, dê ao certificado o nome `localhost` (é o nome pelo qual a API vai chegar ao outpost, que roda na mesma máquina). Guarde o certificado público baixado, por exemplo em `~/authentik-outpost/localhost.pem`.

**c) O `.env` da raiz do Códice** (escreva você mesmo; o arquivo não vai para o git). O caminho do certificado é absoluto:

```
LDAP_URL=ldaps://localhost:6636
LDAP_BIND_DN=cn=codice-svc,ou=users,dc=ldap,dc=example,dc=com
LDAP_BIND_PASSWORD=<senha da conta de serviço>
LDAP_BASE_DN=ou=users,dc=ldap,dc=example,dc=com
LDAP_USER_FILTER=(cn={username})
LDAP_USERNAME_ATTR=cn
LDAP_ID_ATTR=uid
LDAP_EMAIL_ATTR=mail
LDAP_CA_FILE=/caminho/absoluto/para/localhost.pem
```

(`LDAP_BIND_PASSWORD_FILE=/caminho/arquivo` lê a senha de um arquivo, em vez de pô-la no `.env`.) Reinicie a API.

Três detalhes que importam (foram confirmados num Authentik real):
- **`LDAP_BASE_DN` termina em `ou=users`.** O Authentik cria para cada usuário um *grupo virtual* com o mesmo nome e o mesmo `uid`; buscar na árvore inteira acha duas entradas, e o Códice recusa a ambiguidade em vez de adivinhar.
- **`LDAP_ID_ATTR=uid`.** É o identificador estável a que a conta é ligada. O padrão do Códice (`entryUUID`) não existe no Authentik. Como a ligação é por esse valor, renomear alguém no Authentik não cria conta nova nem perde a antiga.
- **`LDAP_BIND_DN` mora sob `ou=users`** e usa o `cn` da conta de serviço.

**Na pilha em Docker Compose** (seção acima) o outpost pode ser um serviço do próprio compose, do perfil `ldap`: sem porta publicada e acessível à API como `ldap-outpost:6636`. Crie a pasta `ldap/` (está no `.gitignore` e é montada só para leitura na API) com `outpost.env` (o token do outpost), `bind_password` (a senha da conta de serviço, numa linha) e `ca.pem` (o certificado do passo 4, que aqui deve ter o nome `ldap-outpost`), defina `AUTHENTIK_TAG`, `LDAP_URL=ldaps://ldap-outpost:6636`, `LDAP_BIND_PASSWORD_FILE=/app/ldap/bind_password` e `LDAP_CA_FILE=/app/ldap/ca.pem` no `.env` e suba com `docker compose -f docker-compose.full.yml --profile ldap up -d`. **O que foi testado, e o que falta.** Com um diretório LDAPS de teste no lugar do outpost (`backend/cmd/ldaptestd`, que responde como `ldap-outpost` na rede do compose, com certificado próprio) foi exercitado tudo que é do compose: a API lê a senha do arquivo, confia no `ca.pem` montado, alcança `ldap-outpost:6636`, "Testar conexão" passa, uma conta é criada no primeiro login (como leitor), senha errada dá 401 e, com o diretório fora do ar, quem entra por ele recebe o aviso próprio (503) enquanto o dono segue entrando. **Não foi exercitado com o contêiner do Authentik dentro do compose.** Para conferir na sua instalação, depois de criar `ldap/outpost.env`, `ldap/bind_password` e `ldap/ca.pem` e de preencher o `.env` como acima: `docker compose -f docker-compose.full.yml --profile ldap up -d`; o log do `ldap-outpost` deve mostrar `Starting LDAP SSL server` e nenhum `websocket: bad handshake`; o log da API, `LDAP sign-in enabled: ldaps://ldap-outpost:6636`; e *Administração → Login externo → Testar conexão* deve passar. Se falhar, a tabela abaixo diz onde olhar.

### 3. Conferir

1. Nos logs da API deve aparecer `LDAP sign-in enabled: ldaps://localhost:6636`. Se aparecer `LDAP configuration: …`, a API parou por uma configuração incompleta ou insegura, e a mensagem diz o quê.
2. Entre como **dono**, abra *Administração → Login externo* e clique em **Testar conexão**. Se falhar, o motivo real aparece no log da API (`LDAP connection test failed: …`).
3. Na mesma aba, decida a política: **"Permitir criar conta no primeiro login"** (desligada por padrão: sem ela só entra quem já tem conta ou convite) e por quanto tempo uma conta do diretório pode ficar entrando sem o Authentik reconfirmá-la (24 h por padrão; quem for desativado no Authentik perde o acesso no máximo depois desse prazo).
4. Entre com um usuário do Authentik. Em *Contas* ele aparece como leitor, com o selo "Diretório".

Bloquear uma conta no Códice vale na hora, sem esperar o Authentik. Se já existir uma conta local com o mesmo nome (ou o mesmo e-mail) de alguém do Authentik, o Códice não junta as duas sozinho: pede também a senha local, e só então liga a conta ao diretório. Depois disso a conta entra só pelo diretório.

### Se algo der errado

| Sintoma | Causa provável |
|---|---|
| A API não sobe: `LDAP configuration: …` | `ldap://` sem StartTLS, falta a conta de serviço ou a base, ou o filtro não tem `{username}`. |
| "Testar conexão" falha | Veja `LDAP connection test failed: …` no log. Costuma ser certificado que não cobre o nome usado em `LDAP_URL`, `LDAP_CA_FILE` errado ou senha da conta de serviço recusada. |
| Ninguém consegue entrar, ou `more than one entry matches` no log | `LDAP_BASE_DN` sem `ou=users`, ou a conta de serviço sem a permissão *Search full LDAP directory*. |
| `Invalid credentials (49)` numa busca de teste | Senha ou DN da conta de serviço errados. Um `502` no log do outpost no mesmo instante é o proxy do Authentik falhando, e passa numa nova tentativa. |
| O outpost mostra `websocket: bad handshake` | O proxy na frente do Authentik não repassa WebSocket (no nginx: `Upgrade` e `Connection`; no Cloudflare: WebSockets ligados e nenhuma regra bloqueando `/ws/`). O LDAP funciona assim mesmo, mas o Authentik mostra o outpost como desconectado e mudanças de configuração exigem reiniciá-lo. |
| Diretório fora do ar | Quem entra pelo diretório recebe um aviso próprio (não um "senha errada"). Contas locais, inclusive a do dono, seguem entrando. |

Mais detalhes, decisões e o que foi testado: [`docs/README.md`](docs/README.md).

## 🧪 Running Tests

```bash
# Run all tests (backend Go + worker Python + frontend JS)
make test-all

# Run tests for a specific stack only
make test-backend    # go test ./... — discovers all *_test.go
make test-worker     # pytest tests/ — discovers all test_*.py
make test-frontend   # npx vitest run — discovers all *.test.js / *.test.jsx
```

**Latest validation (2026-09-19):**
- Backend: 232 passing cases/subcases, including PostgreSQL integration tests
- Frontend: 54 passing tests
- Worker: 82 passing tests
- These are passing test counts, not coverage percentages. Integration tests require an isolated `TEST_DATABASE_URL`; see `docs/README.md`.

## 🙏 Inspirations & References

This project studies and adapts architectural patterns from two excellent open-source projects. **No code was copied** — only design approaches are used as reference.

### 📚 Calibre-Web ([GPL-3.0](https://github.com/janeczku/calibre-web))
- **Metadata provider pattern**: Pluggable providers (Google Books, OpenLibrary, ComicVine) with structured dataclass responses
- **Format-specific extractors**: Dedicated extractors per format (EPUB OPF via lxml, PDF via PyMuPDF, ComicInfo.xml, etc.)
- **Cover handling**: Local caching, download from providers, fallback to first page

### 📖 Komga ([MIT](https://github.com/gotson/komga))
- **Server-side page streaming**: CBZ/CBR pages served individually from ZIP archives (never sends full archive to browser)
- **Media status lifecycle**: `UNKNOWN → QUEUED → ANALYZING → READY | ERROR | OUTDATED`
- **Metadata lock columns**: `title_lock`, `author_lock`, `cover_lock` — manually edited fields aren't overwritten on rescan
- **ComicInfo.xml parsing**: Series, Writer, Penciller, genre tags extraction

> [!NOTE]
> Códice is licensed under **AGPL-3.0**, which is compatible with GPL-3.0 (Calibre-Web) and MIT (Komga).

## 🚀 Project Status

Currently in active development. All 6 planned sprints have been completed (Sprint 0 through 6). See the [Issues](https://github.com/ocnaibill/codice/issues) for upcoming tasks.

## 📄 License

This project is licensed under **GNU AGPLv3** - see the [LICENSE](LICENSE) file for details. Códice is copyleft: feel free to host, use, and modify, as long as any modified source code remains public.
