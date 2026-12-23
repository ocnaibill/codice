# Novidades do Códice

O que muda para quem usa e para quem mantém uma instância, por versão. Cada versão publicada tem uma seção `## X.Y.Z (data)`, e o texto dela é o que aparece no release do GitHub: sem seção, a versão não é publicada.

**Os números.** `X.Y.Z`: `Z` só corrige; `Y` traz coisas novas; `X` muda algo que exige atenção de quem mantém a instância.

## Não lançado

## 1.1.0 (23/12/2026)

Instalar o Códice ficou mais fácil. Para quem já tem uma instância, nada muda no uso, no acervo, no banco nem no `docker-compose.full.yml`.

### Novo

- **Instalador:** um script põe o Códice no ar numa máquina com Docker, sem editar arquivo nenhum. Ele pergunta a pasta, a porta, quem pode abrir o site e se você quer instalar as versões novas pelo painel; gera as senhas; e baixa e liga tudo. Não mexe numa instalação que já existe. É o `install.sh`, nos arquivos desta versão, para processadores x86-64 (amd64). O passo a passo está no [README](https://github.com/ocnaibill/codice#readme).

### Para quem já tem uma instância

Atualize pelo painel, em *Administração → Sistema*, se o serviço de atualização estiver ligado. Se não estiver, a mesma tela mostra o comando para rodar no servidor. O instalador é só para instalações novas.

Se a sua ainda está na 1.0.0, num contêiner LXC ou com serviços ligados por `--profile`, faça esta atualização no servidor: as novidades da 1.0.1 explicam.

## 1.0.1 (23/12/2026)

Corrige a atualização pelo painel em dois tipos de instalação. Nada muda no acervo, no banco nem no `docker-compose.full.yml`.

### Corrigido

- **Códice dentro de um contêiner LXC (Proxmox):** a atualização pelo painel não começava quando os serviços precisam de `apparmor=unconfined`. Quem faz a troca agora recebe as mesmas permissões do serviço `updater`.
- **Serviços ligados com `--profile` na linha de comando** (como o `comic-ocr`) ficavam de fora da atualização, que podia falhar ou parar no meio. Agora eles são parados, trocados e religados como os outros.
- Se algo rodando não estiver mais nos arquivos de configuração, a atualização é recusada antes de mexer em qualquer coisa.

### Para quem está num desses dois casos

Quem atualiza é o serviço da versão antiga, por isso **esta** atualização é feita no servidor: escreva `CODICE_VERSION=1.0.1` no `.env` e rode `pull` e `up -d`, com os mesmos arquivos e perfis de sempre. Dali em diante, o painel serve. Nos outros casos, o botão já funciona.

## 1.0.0 (23/12/2026)

A primeira versão numerada do Códice, com imagens prontas: não é mais preciso compilar no servidor. Até aqui, a versão era o commit de onde a instância foi construída.

### Para quem já tem uma instância

A passagem para a 1.0.0 é feita uma vez no servidor. O acervo e o banco continuam nos mesmos volumes.

1. Faça um backup.
2. Na mesma pasta de sempre, deixe o `docker-compose.full.yml` igual ao desta versão: ele está nos arquivos deste release, ou use `git fetch --tags && git checkout v1.0.0`.
3. No `.env`, escreva `CODICE_VERSION=1.0.0`. Para atualizar pelo painel daqui em diante, escreva também `COMPOSE_PROFILES=updater` (se já usa outros perfis, separe por vírgula). Esse serviço controla o Docker do servidor, e por isso vem desligado.
4. Rode `docker compose -f docker-compose.full.yml pull` e depois `docker compose -f docker-compose.full.yml up -d`.

As imagens são para `linux/amd64`; em outra arquitetura, continue construindo do código. O [guia de operação](https://github.com/ocnaibill/codice/blob/main/docs/Codice_Guia_de_Operacao.md) tem os detalhes.

### Novo

- **O Códice se atualiza:** *Administração → Sistema* avisa quando sai uma versão e mostra as novidades. Quem liga o serviço de atualização a instala com um botão, com backup antes e volta automática se algo der errado.
- **Série em massa:** envie de uma vez os capítulos ou volumes de um mangá ou quadrinho (até 500 arquivos, ou uma pasta). O número sai do nome do arquivo, e você revisa antes de enviar.
- **Séries na ordem da história:** cada volume diz quais capítulos reúne. A página da série mostra o que você leu, o que há no acervo e o que falta, e "Continuar" não volta ao que você já leu dentro de um volume.
- **Capa e fundo da série** escolhidos à mão, e a **editora** no cartão da série.
- **Levar para a série:** copie editora, autores, sinopse e outros dados de uma obra para as outras da série, só onde está em branco ou substituindo.
- **Leitor no Kindle (KOReader):** biblioteca, progresso e anotações nos dois sentidos, pareado por código.

### Corrigido

- **Restauração de backup:** parava numa instância em que um leitor KOReader já tinha sido usado. Os pacotes já feitos também voltam a restaurar.
