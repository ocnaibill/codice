# Códice: guia de operação

Para quem **mantém uma instância no ar** (a sua, de uma família, de um grupo pequeno). Não é a especificação: é o que fazer no primeiro dia, o que olhar na rotina, como atualizar e como se recuperar. Os detalhes de instalação e de backup estão no [README](../README.md); aqui eles aparecem como roteiro, com o que é decisão sua marcada como tal.

Todos os comandos supõem a pasta do repositório e a pilha de `docker-compose.full.yml`. Para não repetir, o guia usa:

```bash
alias dc='docker compose -f docker-compose.full.yml'
```

## 1. Primeiro dia

**Instalou com o `install.sh`?** Os passos 1 e 2 já estão feitos (falta guardar a cópia do `.env`), e o alcance do passo 3 foi a sua resposta: para mudar, edite `CODICE_BIND` no `.env` e rode `docker compose up -d` na pasta. Para ligar ou desligar depois as atualizações pelo painel, é a linha `COMPOSE_PROFILES` (seção 3).

1. **Segredos.** `cp .env.example .env` e troque **todos** os valores de exemplo (`openssl rand -hex 24`; caracteres seguros para URL). Obrigatórios: `POSTGRES_PASSWORD`, `REDIS_PASSWORD`, `JWT_SECRET`. A API se recusa a subir com o `JWT_SECRET` de exemplo. **Guarde uma cópia do `.env` fora do servidor:** ele não vai em nenhum backup.
2. **Subir.** `dc up -d --build`. Abra `http://localhost:8080`; na primeira visita você cria o **dono**.
3. **Alcance.** O site só escuta em `127.0.0.1`. Para outros aparelhos da rede, `CODICE_BIND=0.0.0.0`. Para a internet, deixe em `127.0.0.1` e ponha na frente um proxy ou túnel com HTTPS (o Códice não termina TLS). Atrás de um proxy ou túnel defina `CODICE_PUBLIC_URL=https://seu.endereco` (senão os links do OPDS saem em `http://`) e, se o proxy roda **no próprio host**, `CODICE_TRUSTED_PROXIES` (ver a seção 6).
4. **Backup e ensaio, antes de pôr gente.** Configure o backup (seção 4) e **restaure uma vez num projeto separado** para ver funcionar e medir o tempo. Um backup que nunca foi restaurado não é garantia.
5. **Conferir a saúde.** `dc ps` deve mostrar tudo `healthy`; em *Administração → Sistema* a versão, o espaço livre e o estado do backup.
6. **Convidar.** *Administração → Contas*: convites e papéis. Quem entra por diretório (Authentik/LDAP) está em *Login externo* (só o dono) e no README.

## 2. Rotina: o que olhar

| Onde | O que mostra | Quando olhar |
|---|---|---|
| `dc ps` | estado e saúde de cada serviço | depois de qualquer mudança, e se algo parecer lento |
| *Administração → Sistema* | versão, espaço livre, último backup (idade, se foi verificado, se está no mesmo disco do acervo) | uma vez por semana; o aviso fica vermelho depois de um dia e meio sem backup |
| *Administração → Trabalhos* | a fila: o que está rodando, o que falhou e por quê | depois de enviar muita coisa, ou se um livro ficar "Na fila" |
| *Administração → Entradas* | quem tentou entrar, de onde, com que resultado | se suspeitar de tentativas de invasão; o prazo de guarda (90 dias por padrão, de 7 a 3650) é ajustável pelo dono |
| *Administração → Lixeira* e *Armazenamento* | o que está para ser apagado e o que sobrou órfão | de vez em quando, antes de o disco apertar |
| `GET /healthz` | `ok`, `degraded` (Redis fora, nada se perde) ou `down` (sem banco) | para um monitor externo (Uptime Kuma, etc.) |

**Um livro que fica "Na fila" para sempre** quase sempre é o **worker parado**: `dc ps worker`, `dc logs --tail 100 worker`. O envio e a leitura continuam funcionando sem o worker; só a extração de metadados e capas espera.

## 3. Atualizar e voltar atrás

```bash
scripts/backup.sh /mnt/backups/codice        # SEMPRE antes (com CODICE_BACKUP_PASSPHRASE definida)
git pull
CODICE_VERSION=$(git rev-parse --short HEAD) dc up -d --build
dc ps                                         # tudo healthy?
```

**Com uma versão publicada** (as imagens vêm prontas, sem compilar no servidor): faça o backup, ponha o número em `CODICE_VERSION` no `.env` e rode `dc pull && dc up -d`. As imagens são para `linux/amd64`; em outra arquitetura, construa a partir do código, como acima. As novidades de cada versão estão no [CHANGELOG](../CHANGELOG.md) e na página de releases do GitHub.

### Pelo botão, em *Administração → Sistema → Atualizações*

O painel avisa quando sai uma versão nova e mostra as novidades. Para **instalar por ali**, com backup antes e volta automática, ligue o serviço de atualização. Ele precisa de uma instância que já rode uma **versão publicada** (não uma construída do código):

1. No `.env`: `COMPOSE_PROFILES=updater` (com outros perfis, separe por vírgula: `ocr,updater`) e `CODICE_VERSION` com a versão em uso.
2. `dc up -d`. Em menos de um minuto o botão **Atualizar…** aparece para o dono, que confirma com a senha.

**Saiba o que está ligando.** O serviço `updater` recebe o socket do Docker, que vale tanto quanto ser root nesta máquina. Por isso ele vem desligado, é o único serviço que o tem, não abre porta nem fica na rede dos outros (só o contêiner que nasce para uma atualização, e some do caminho depois dela, acessa a internet), e só aceita da API o número de uma versão: ele mesmo confere se ela está publicada e é mais nova, e baixa as imagens pela impressão digital (digest) do release. Quem prefere não ligar continua atualizando pelo comando acima.

**Num contêiner LXC (Proxmox)** em que os serviços só sobem com `apparmor=unconfined`, dê o mesmo ao `updater`, no seu arquivo de ajustes; o contêiner que faz a troca herda dele. Precisa da 1.0.1 ou mais nova:

```yaml
services:
  updater:
    security_opt:
      - apparmor=unconfined
```

Os perfis podem estar em `COMPOSE_PROFILES` ou na linha de comando (`--profile`): ele conta o que está rodando.

**O que acontece:** com o Códice no ar, ele confere a instalação e baixa tudo. Depois para os serviços que gravam no banco, faz e verifica um backup, copia o banco, troca os serviços e espera a versão nova ficar saudável. São alguns minutos fora do ar; num banco grande, a cópia e as migrações levam mais. **Se a versão nova não ficar saudável, ele volta sozinho** às imagens, aos arquivos e ao banco de antes, e ninguém precisa entrar de novo. Se o servidor cair no meio, ele retoma quando voltar. O pacote do backup fica na pasta de backups (sem `CODICE_BACKUP_PASSPHRASE_FILE`, ele **não** é criptografado).

**Atualizar sozinho de madrugada** é uma opção do painel, desligada por padrão. Uma versão que muda o primeiro número (de 1 para 2) sempre espera pelo dono.

| O painel diz | O que fazer |
|---|---|
| o `docker-compose.full.yml` foi alterado à mão | pegue o arquivo da versão nova na página do release, refaça nele o seu ajuste, e atualize pelo comando. Para não acontecer de novo, ponha os ajustes num arquivo à parte (`-f docker-compose.full.yml -f meu-ajuste.yml`) |
| o que está rodando não é o que os arquivos dizem | algo foi passado pela linha de comando, ou o `.env` mudou depois do último `up`. Rode `dc up -d`, confira, tente de novo |
| está rodando, e os arquivos não têm | um serviço que saiu do compose continua no ar. Se não precisa mais dele, remova o contêiner |
| falta espaço | a cópia precisa de umas duas vezes o tamanho do banco, mais 512 MB, no disco do Docker |
| a versão nova usa outro PostgreSQL | é feito à mão; as novidades da versão dizem como |
| parou no meio e não conseguiu voltar | `docker logs codice-atualizacao-NOME-DO-PROJETO` diz em que passo. O banco de antes está no pacote do backup e, se a volta parou no banco, também na cópia `codice_db_antes_da_atualizacao`. Restaure pela seção 4 |

A consulta às versões é uma leitura da lista pública no GitHub, uma vez por dia, sem nada sobre a sua instância; o painel a desliga. Um fork aponta para as suas com `CODICE_UPDATE_URL`.

### O que vale para qualquer forma

- As **migrações do banco rodam sozinhas** quando a API sobe. Elas são feitas para ir **para frente**: a imagem de produção não traz um comando para desfazê-las.
- **Voltar atrás depois**, por um problema que só apareceu com o uso, é, portanto, **restaurar o backup feito antes de atualizar** com o código da versão anterior (`git checkout` da versão antiga, `dc up -d --build`, restaurar; ver a seção 4). O `restore` recusa um pacote de um Códice **mais novo** que o código em uso: é por isso que a ordem importa.
- Anote a versão em uso antes (a tela "Sobre", ou `git rev-parse --short HEAD`); ela é o que você precisa para voltar.
- Atualizar em horário calmo: durante o `up -d --build` o site cai por alguns segundos.

## 4. Backup e restauração

O essencial (o detalhe, as opções e as medidas de tempo estão no README, seção "Backup e restauração"):

- **O Códice não agenda backup; você agenda.** Um por dia, no `cron`: `0 3 * * * CODICE_BACKUP_PASSPHRASE="$(cat /etc/codice-frase)" /caminho/do/codice/scripts/backup.sh /mnt/backups/codice`. O script grava com permissão `600`, aplica a retenção (7 diários, 4 semanais, 3 mensais) e não deixa arquivo parcial.
- **A frase-senha** criptografa o pacote. **Sem ela o pacote não abre**: guarde-a fora do servidor, junto do `.env`.
- **Decisão sua:** o destino. Um backup **no mesmo disco** do acervo protege de engano, **não** de disco que morre; o painel avisa quando está no mesmo disco. O ideal é outro disco ou outra máquina.
- **Pelo painel:** o dono pode *fazer um backup agora* e *verificar* um pacote (precisa da pasta e do arquivo com a frase configurados; ver `.env.example`). **Restaurar e baixar o pacote ficam fora do navegador, de propósito.**
- **Verificar** de vez em quando: `verify-backup --deep` ensaia a restauração num banco temporário e diz quanto tempo levou.
- **Restaurar:** `dc up -d postgres redis`, depois `codice-admin restore --in - < pacote`, depois `dc up -d`. Numa instância que já tem dados, só com `--overwrite`, e mesmo assim o banco atual é **renomeado e guardado**, não apagado. Pare a API e o worker antes.
- **O que o pacote não tem e é seu guardar:** o `.env`, a pasta `ldap/` (segredos e certificado), as pastas da biblioteca externa (modo referenciado). Sessões, tokens de aplicativo, convites e o registro de entradas **nunca** entram; depois de restaurar, todos precisam entrar de novo.

## 5. Contas e acesso

- **O dono perdeu a senha ou o segundo fator:** só quem controla o servidor resolve.
  `dc exec backend codice-admin recover-owner --base-url https://seu.endereco` encerra as sessões do dono e imprime um link de redefinição válido por **uma hora**.
- **O dono está indisponível:** `codice-admin transfer-owner --to USUARIO` (o antigo dono vira leitor, a não ser que `--former-role` diga outra coisa). Os dois comandos ficam no **log de auditoria** e **aparecem para as pessoas afetadas** no próximo login.
- **Um aparelho perdido ou uma sessão suspeita:** a própria pessoa encerra em *Minha conta → Sessões e dispositivos*; o dono ou um administrador pode encerrar as de outra conta em *Administração → Contas* (encerrar não bloqueia: a pessoa entra de novo com a senha). Para cortar o acesso de vez, use **Bloquear** (*Administração → Contas*): encerra na hora as sessões, os tokens de aplicativo e as conexões abertas, guarda as notas e o progresso, e se desfaz com *Desbloquear*.
- **Auditoria:** as ações administrativas ficam na tabela `audit_log`, ainda **sem tela própria**. Para lê-la:
  ```bash
  dc exec postgres psql -U codice_user -d codice_db \
    -c "select at, actor_username, action, target_type, target_id from audit_log order by at desc limit 50"
  ```
  (troque o usuário e o banco se você mudou `POSTGRES_USER` e `POSTGRES_DB`.) A tabela só aceita inserir, não alterar nem apagar.
- **Exportar meus dados:** cada pessoa gera o próprio ZIP em *Minha conta → Preferências → Meus dados*; os arquivos ficam no máximo 24 horas (`CODICE_EXPORT_DIR`).

## 6. Rede, HTTPS e quem é o cliente

- **Só o site tem porta publicada.** A API, o banco e o Redis ficam na rede interna da pilha.
- **O login tem limite por cliente.** A API só acredita no `X-Forwarded-For` do contêiner do site (endereço fixo `CODICE_FRONTEND_IP`). Se o seu proxy ou túnel roda **no mesmo host**, as conexões dele chegam do gateway da rede (o `.1` de `CODICE_SUBNET`) e, sem aviso, **todos os usuários dividiriam um limite só**: defina `CODICE_TRUSTED_PROXIES=172.30.77.10,172.30.77.1` (ajuste ao seu `CODICE_SUBNET`), sabendo que isso significa "acredite no que o proxy do host disser". Confira em *Administração → Entradas* se o endereço mostrado é o das pessoas e não o do proxy.
- **Sub-rede em conflito:** mude `CODICE_SUBNET` e `CODICE_FRONTEND_IP` (um endereço dentro dela, que não seja o `.1`).
- **A página sai com política de conteúdo (CSP)** e cabeçalhos de segurança do próprio nginx do site; **um proxy na frente não deve removê-los nem sobrescrevê-los**.
- **Endereço público:** `CODICE_PUBLIC_URL` vale para **todos** os links do OPDS. Se o domínio atende também em `http://`, ative o redirecionamento para HTTPS no proxy.

## 6b. Conectar um leitor externo (KOReader, Moon+ Reader)

Dois endereços, os dois pelo mesmo site e atrás do mesmo HTTPS:

- **`https://seu.endereco/opds/v1.2/catalog`**: o catálogo OPDS (navegar e baixar livros), com sete seções: Continuar lendo, Adicionados recentemente, Favoritos, Minhas listas, Séries, Autores e Categorias.
- **`https://seu.endereco/kosync`**: a **sincronização do ponto onde a pessoa parou**, com o protocolo de progresso do KOReader (KOSync). Livros, anotações e a conta continuam sendo do Códice.

**O que a pessoa faz** (*Minha conta → Aplicativos*):
1. Cria um acesso e escolhe **KOReader**: ela recebe uma **senha curta** (16 letras e números, para digitar na tela de um leitor). Para outros aplicativos, o acesso é a senha longa.
2. Baixa o **`opds.lua`** e o **`kosync.lua`** que a tela oferece e os copia, por USB, para a pasta `koreader/settings` do aparelho (com o KOReader fechado). Cada um **substitui** o arquivo de mesmo nome que já estiver lá. Sem os arquivos, dá para digitar: o usuário é o do Códice e a senha é a curta.
3. No leitor, abre o livro e vira umas páginas. A sincronização é automática; o KOReader **pergunta** antes de pular para um ponto mais novo vindo do Códice.

**Conectar o leitor por código (DEC-194).** Com o plugin do Códice no Kindle (repositório `ocnaibill/codice-ereader-plugin`), os arquivos acima não são necessários:
1. No Kindle, abra o plugin do Códice e escolha **Conectar**. Digite o endereço da instância e o leitor mostra um código de oito letras e números (e, se o QR estiver ligado, um QR).
2. No site, entre em **Minha conta → Aplicativos → Conectar um leitor** (ou abra o endereço do QR) e digite o código. A página mostra qual aparelho pediu, de onde e quando.
3. Confira que o código é o que está agora na tela do leitor e escolha **Aprovar**; se quiser, dê um nome ao aparelho antes. O leitor recebe sozinho o acesso e a configuração (catálogo e sincronização) e aparece em Aplicativos, onde se remove.

O pedido vale 10 minutos; cada endereço pode ter 5 esperando. O dono liga e desliga isso em **Administração → Sistema → Conectar leitores por código** (ligado por padrão); desligado, nenhum leitor novo se conecta assim, os acessos que já existem seguem funcionando e os arquivos continuam como plano B. A auditoria registra o pedido, a aprovação, a negação e a entrega, nunca os códigos nem o acesso.

| Sintoma | Causa provável | O que fazer |
|---|---|---|
| "Pedido não encontrado ou vencido" ao digitar o código | passaram 10 minutos, o código foi digitado errado, ou o leitor pediu outro | conferir o código na tela do leitor; pedir um novo no plugin |
| O leitor diz que o pareamento está desligado | o dono desligou em *Sistema* | ligar de novo, ou usar os arquivos `opds.lua` e `kosync.lua` |
| "Há pedidos demais esperando deste endereço" | cinco pedidos abertos da mesma rede | esperar alguns minutos, ou aprovar/negar os pendentes |
| Aprovou, mas o leitor continua esperando | o Wi-Fi do Kindle caiu ou o aparelho suspendeu | acordar o Kindle e ligar o Wi-Fi; se o pedido venceu, pedir outro |
| O link ou o QR abre o login | a pessoa não estava logada | entrar: depois do login a aprovação abre sozinha |

**O que o servidor faz:** o worker calcula, para cada arquivo, o hash pelo qual o KOReader o conhece (no tempo ocioso, 100 por rodada: num acervo grande, alguns livros ainda não sincronizam nas primeiras horas). O livro é o **mesmo arquivo**: um EPUB convertido ou outra edição não sincroniza. O ponto é o **parágrafo** (EPUB) ou a página (PDF e quadrinho). Um envio de um aparelho que leu sem rede **não apaga** o ponto que a pessoa gravou no web nesse meio-tempo: fica à parte, e o web pergunta. Terminar o livro no aparelho (95%) o marca como terminado.

**Quando não sincroniza:**

| Sintoma | Causa provável | O que fazer |
|---|---|---|
| O KOReader diz "usuário ou senha inválidos" | digitou a senha da conta, ou um acesso criado antes de 16/10/2026, ou o acesso foi removido | criar um acesso novo como KOReader; a senha da conta nunca vale aqui |
| Entra, mas um livro não sincroniza | o hash do arquivo ainda não foi calculado, ou o arquivo no aparelho não é o do Códice | esperar o worker (`dc logs worker`: "koreader hash"); baixar o livro de novo pelo catálogo |
| Aparece na aba *Entradas* como "aplicativo com senha errada" | senha digitada errada | conferir; a senha curta não distingue maiúscula nem separadores |
| A aba *Aplicativos* mostra "usado pela última vez há semanas" | o aparelho está sem Wi-Fi ou o `auto_sync` está desligado | ligar a rede ao fechar o livro; o menu do KOReader tem "Enviar progresso agora" e "Puxar progresso agora" |
| O Kindle não alcança o servidor | `http://` com redirecionamento, ou endereço só do computador | usar `https://`; conferir `CODICE_PUBLIC_URL` (seção 6) |

**Enviar um livro por e-mail (opcional).** O Kindle também recebe livros por um endereço de e-mail da Amazon. Para ligar:
1. Defina `CODICE_SECRET_KEY` (32 caracteres ou mais, por exemplo `openssl rand -hex 16`) se o servidor de e-mail pede senha: ela é guardada selada com essa chave. Trocar a chave obriga a digitar a senha de novo.
2. Na administração, aba **E-mail** (só o dono): servidor, porta, proteção da conexão, usuário, senha, remetente e o tamanho máximo. **Enviar teste** manda uma mensagem curta pelo servidor salvo.
3. Na conta Amazon, em *Conteúdo e dispositivos → Preferências → Documentos pessoais*, inclua o remetente na lista de e-mails aprovados e anote o endereço `@kindle.com` do aparelho.
4. Cada pessoa põe esse endereço em *Preferências*; a ficha da obra passa a mostrar **Enviar para o Kindle** nos arquivos EPUB, PDF e TXT.

| Sintoma | Causa provável | O que fazer |
|---|---|---|
| O botão não aparece | o envio está desligado, ou o arquivo é CBZ ou outro formato | ligar na aba *E-mail*; só EPUB, PDF e TXT vão |
| "o servidor recusou o usuário ou a senha" | senha errada, ou o provedor exige uma senha de aplicativo | gerar uma senha de aplicativo no provedor e digitar de novo |
| "não abre com a chave mestra" | a `CODICE_SECRET_KEY` mudou | digitar a senha de novo na aba *E-mail* |
| Enviou, mas o livro não chega | o remetente não está na lista aprovada da Amazon, ou o arquivo passa de 50 MB | aprovar o remetente; a Amazon não entrega |
| "limite de envio" | o livro passa do tamanho máximo da aba *E-mail* | subir o limite (até 50 MB) ou baixar o livro e passar por cabo |

**Testado em:** Kindle de 10ª geração (firmware 5.17.1.0.3, com jailbreak e KOReader) e Moon+ Reader (catálogo). Ver a matriz na especificação (QA-018).

## 7. Disco e crescimento

| O que | Onde | Como cresce | O que fazer |
|---|---|---|---|
| A biblioteca e as capas | volume `codice_storage` | com cada envio | olhe o espaço livre em *Sistema*; a *Lixeira* guarda antes de apagar |
| O banco | volume `codice_pgdata` | notas, destaques e, principalmente, **o texto para a busca** | o índice de busca pesa **cerca de 7 vezes o texto** dos livros (medido com texto real: 4 GB para 573 MB de texto), os vetores do modelo local, cerca de 5 vezes, e os dicionários, cerca de 3,5 GB: **um acervo de ~3 mil PDFs de 41 GB resultou num banco de 10 GB**; reserve espaço. O backup não leva o índice de busca nem os vetores, e eles são refeitos depois de restaurar |
| Pacotes de backup | volume `codice_backups` ou `CODICE_BACKUP_HOST_DIR` | um por dia, até a retenção | de preferência em **outro disco** |
| Modelos locais (opcional) | volume `codice_model_cache` | só se o dono ligar a IA local | baixa só o modelo escolhido |
| Registro de entradas | tabela `login_events` | uma linha por tentativa | teto de linhas e prazo ajustável pelo dono (7 a 3650 dias) |

Os serviços opcionais (`embeddings` e `ocr`) **sobem parados** e só trabalham quando o dono os liga no app; se a máquina é pequena, dá para não os subir (`dc up -d postgres redis backend worker frontend`).

## 8. Logs

```bash
dc logs --tail 200 backend          # a API (inclui migrações e o que ela entende de proxy/LDAP ao subir)
dc logs -f worker                   # o worker, em tempo real
dc logs --since 1h frontend         # os acessos (nginx)
```

Ao subir, a API registra se o LDAP está ligado, em quantos proxies confia e o endereço público dos links: é o primeiro lugar para conferir uma configuração.

## 9. Os números da sua instância

`scripts/relatorio-rodada.sh` lê o servidor e escreve um relatório em Markdown: serviços (com reinícios e falta de memória), o acervo por formato e tamanho, a fila (tempo por tipo de trabalho e **por que os trabalhos falharam**), texto e OCR, tamanho do banco e da biblioteca, memória e CPU dos contêineres, contas e entradas. **Só lê**: a sessão do banco é aberta como somente leitura. Por padrão traz só contagens e motivos, sem o título de nenhuma obra nem o nome de arquivo, então dá para compartilhar; com `--com-nomes` lista também o que falhou, com nomes, para uso seu. É o que alimenta o relatório de uma rodada de testes reais (modelo em [`Codice_Rodada_de_Testes_MODELO.md`](Codice_Rodada_de_Testes_MODELO.md)), e serve também para olhar a saúde da instância de vez em quando.

### Durante uma importação grande

Enquanto o worker lê milhares de arquivos, **cada aba aberta** do app vê as obras mudando de estado. O app agrupa o que o servidor avisa (uma atualização imediata e, depois, no máximo uma a cada 4 segundos por aba; abas escondidas não pedem nada, e as notificações viram "N obras prontas"), e o servidor **limita quantas leituras pesadas do catálogo** (a lista, as contagens, a busca, os favoritos) correm ao mesmo tempo: o excesso espera um pouco e, se a espera for longa, recebe "ocupado" na hora, em vez de segurar o banco. Assim a entrada, a saúde e o ponto de leitura nunca ficam atrás da fila. O limite é ajustado em **Administração → Sistema → Desempenho** (veja abaixo); `CODICE_CATALOG_CONCURRENCY` é o valor com que a instalação começa (padrão 8, de um conjunto de 25 conexões; `0` desliga, e `0` é **sem limite nenhum**, não "o máximo que a máquina aguenta"). Numa máquina muito mais rápida pode subir; numa mais fraca, descer. Uma tela que mostre "o servidor está ocupado" durante a importação é esperada e passa sozinha.

### Ajustar o desempenho sem reiniciar

Em **Administração → Sistema → Desempenho** o **dono** (os administradores veem os valores e não editam) escolhe quanto o servidor faz ao mesmo tempo. **Vale na hora, sem editar o `.env` e sem reiniciar nada**; o que já está rodando termina como estava, e a mudança vale a partir do **próximo** trabalho (no OCR, do próximo PDF). Cada mudança fica no registro de auditoria.

| Ajuste | O que faz | Padrão | Máximo |
|---|---|---|---|
| Leituras pesadas das telas | quantas listas, contagens e buscas o servidor monta juntas; o excesso espera e, se a fila encher, recebe "ocupado" | 8 | 20 |
| Comparações de duplicatas ao mesmo tempo | quantas obras o servidor compara por vez; é trabalho do banco | 1 | 4 (ou os núcleos) |
| Páginas lidas ao mesmo tempo pelo OCR | quantas páginas de um PDF escaneado o OCR lê juntas; é o que mais encurta a fila do OCR | 1 | 8 (ou os núcleos) |
| Núcleos por página do OCR | quantos núcleos o motor usa em uma página | 1 | 8 (ou os núcleos) |

A tela mostra os núcleos e a memória da máquina e **avisa** quando o que você pediu passa do que ela tem (páginas do OCR vezes núcleos acima dos núcleos, ou o OCR sozinho acima de metade da memória, a ~340 MiB por página). **Medido** com um PDF escaneado de 18 páginas numa máquina de 10 núcleos: 8,4 s com 1 página por vez e **2,9 s com 4** (2,9 vezes mais rápido). **Como escolher:** suba um valor de cada vez, rode `scripts/relatorio-rodada.sh` e olhe o tempo dos trabalhos, a CPU e a memória; se as telas ficarem lentas, volte. "Voltar ao padrão" devolve o valor que a instalação traz (`.env`).

**O que ainda não dá para ajustar:** a ingestão e o texto do worker e os embeddings correm **um trabalho de cada vez**, e subir o `JOBS_MAX_CONCURRENT` num contêiner só **não muda isso** (esse número é só um teto por conjunto de tipos entre contêineres; um processo executa um trabalho por vez). Para esses dois seria preciso o worker rodar mais de um trabalho junto, e isso fica para depois de medir se ajudaria (os embeddings já usam vários núcleos por trabalho).

## 10. Quando algo dá errado

| Sintoma | Causa provável | O que fazer |
|---|---|---|
| A API não sobe | `JWT_SECRET` de exemplo, ausente, ou `CODICE_PUBLIC_URL`/LDAP inválidos | `dc logs backend`: a mensagem diz qual variável |
| Todo mundo trava no limite de login | proxy do host não está em `CODICE_TRUSTED_PROXIES` | seção 6 |
| Links do OPDS em `http://` atrás de HTTPS | falta `CODICE_PUBLIC_URL` | definir; reiniciar a API |
| Livros ficam "Na fila" | worker parado ou sem alcançar o banco | `dc ps worker`; `dc logs worker`; ele volta sozinho quando o banco volta |
| Os botões de backup do painel estão desligados | falta a pasta de backups **ou** o arquivo da frase | o painel diz qual; ver `.env.example` |
| `restore` recusa | há conexões abertas, o banco já tem dados, ou o pacote é de um Códice mais novo | parar `backend worker frontend`; `--overwrite` só se for isso mesmo; usar o código da versão do pacote |
| `restore` ou `verify-backup` não abre o pacote | frase errada, ou pacote corrompido | a frase é a do **momento do backup**; tentar o pacote anterior |
| Contêiner `unhealthy` | o worker não alcança o banco, ou a API não responde em `/healthz` | `dc logs`; o worker volta a `healthy` sozinho |
| Não consigo entrar como dono | senha ou segundo fator perdidos | seção 5 (`recover-owner`) |
| Conflito de rede ao subir | a sub-rede padrão já existe | seção 6 |

## 11. O que este guia ainda não cobre

Dito com franqueza, para ninguém achar que existe:

- **Não há tela de auditoria** (só a consulta no banco, acima), nem agendamento de backup pela interface.
- **Não há monitoramento embutido**: use `GET /healthz` com um monitor seu.
- **O tempo de restauração com o acervo real do mantenedor ainda não foi medido** (as medidas do README são sintéticas); faça o ensaio da seção 1 com o **seu** acervo.
- **Não há guia de capacidade fechado** (quantas obras e quantas pessoas cabem em que máquina). Há uma primeira medição com 10.000 obras em [`Codice_Teste_de_Escala_2026-10-04.md`](Codice_Teste_de_Escala_2026-10-04.md): a lista, a busca e o OPDS respondem em menos de 0,6 s, e trazer o acervo leva ~3 obras por segundo; **o índice de busca ocupa muito mais disco que o texto** (6,5 vezes, com texto sintético: o número real depende dos seus livros), então **reserve espaço no banco** (`codice_pgdata`) para isso.
- **Atualizar sem parada** (a atualização pelo painel tira o Códice do ar por alguns minutos) e **alta disponibilidade** não existem: é uma instância, em uma máquina.

## 12. Publicar uma versão (quem mantém o projeto)

1. No `CHANGELOG.md`, troque "Não lançado" por `## X.Y.Z (dd/mm/aaaa)`, revise o texto (é o que as pessoas leem) e deixe uma seção "Não lançado" vazia acima. Leve à `main` por um PR.
2. Crie a etiqueta no commit da `main`: `git tag vX.Y.Z && git push origin vX.Y.Z`.
3. O GitHub roda todos os testes, publica as sete imagens no `ghcr.io` e, **só se tudo passar**, cria o release com as novidades, o `docker-compose.full.yml` e o `install.sh` daquela versão, e por fim instala de verdade com ele e atualiza pelo painel uma instância da versão anterior. Se só esse último passo ("Installer") falhar, a versão já está publicada: corrija numa versão nova. Uma etiqueta fora da `main` ou sem seção no `CHANGELOG.md` é recusada.

**Num fork, confira na primeira vez** se os sete pacotes `codice-*` estão públicos, em *Packages*; se não estiverem, ninguém de fora consegue baixá-los. Os deste projeto já nasceram públicos.
