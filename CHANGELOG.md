# Novidades do Códice

O que muda para quem usa e para quem mantém uma instância, por versão. Cada versão publicada tem uma seção `## X.Y.Z (data)`, e o texto dela é o que aparece no release do GitHub: sem seção, a versão não é publicada.

**Os números.** `X.Y.Z`: `Z` só corrige; `Y` traz coisas novas; `X` muda algo que exige atenção de quem mantém a instância.

## Não lançado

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
