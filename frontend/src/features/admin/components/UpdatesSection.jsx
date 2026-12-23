import { useState } from 'react';
import ReactMarkdown from 'react-markdown';
import { describeError, useCheckUpdates, useRunUpdate, useSetUpdates, useUpdates } from '../api/admin';
import { messageOf } from '../../../lib/serverMessage';
import { formatAge, formatDate } from '../format';
import { LoadError } from '../../../components/ui/LoadError';
import { Notice } from '../../../components/ui/Notice';
import { AskPassword } from './AskPassword';
import { CopyCommand } from './CopyCommand';
import { Btn, Loading, Section } from './ui';

const DAY = 24 * 60 * 60 * 1000;

const PHASE = {
  checking: 'conferindo a versão nova e esta instalação',
  downloading: 'baixando a versão nova (o Códice continua no ar)',
  backup: 'fazendo e conferindo um backup (o Códice fica fora do ar a partir daqui)',
  switching: 'trocando os serviços',
  migrating: 'preparando o banco para a versão nova',
  starting: 'esperando os serviços ficarem prontos',
  cleaning: 'funcionou: guardando as sobras da versão antiga',
  back: 'algo não deu certo: voltando à versão anterior',
};

// Why an update stopped, by the word the updater gives, with what to do about it.
const REASON = {
  not_healthy: 'Um dos serviços não estava funcionando antes de começar. Veja a saúde, acima, e tente de novo.',
  not_numbered: 'O que está rodando não é uma versão publicada.',
  version: 'A versão pedida não é mais nova que esta.',
  config: 'O servidor não conseguiu ler o docker-compose ou o .env desta instalação.',
  config_differs: 'O que está rodando não é o que o docker-compose e o .env dizem hoje. Rode “docker compose -f docker-compose.full.yml up -d” no servidor, confira se está tudo certo e tente de novo.',
  compose_changed: 'O docker-compose.full.yml daqui foi alterado à mão, e a versão nova também o muda. Para não apagar o seu ajuste, esta atualização é feita no servidor: o guia de operação explica como.',
  postgres: 'A versão nova usa outra versão do PostgreSQL, e essa troca é feita à mão: veja as novidades da versão.',
  space: 'Falta espaço em disco para a cópia do banco.',
  release: 'Não foi possível ler a versão publicada. Tente mais tarde.',
  download: 'Não foi possível baixar a versão nova. Tente mais tarde.',
  backup: 'O backup de antes da troca falhou, e sem ele a atualização não segue.',
  copy: 'Não foi possível copiar o banco antes da troca.',
  database_busy: 'Outro programa estava usando o banco. Feche-o e tente de novo.',
  start: 'A versão nova não ficou pronta.',
  interrupted: 'A atualização foi interrompida no meio. O servidor reiniciou?',
  docker: 'O Docker do servidor recusou um dos passos.',
};

function outcome(status, now = Date.now()) {
  if (!status || status.state === 'running') return null;
  const ago = status.finishedAt ? now - new Date(status.finishedAt).getTime() : 0;
  if (status.state === 'succeeded') {
    return ago > DAY ? null : { tone: 'success', title: `Atualizado para o Códice ${status.to}`, text: `A troca terminou ${formatAge(ago)}.` };
  }
  const reason = REASON[status.code] ?? 'O detalhe abaixo diz o que houve.';
  if (status.state === 'stuck') {
    return {
      tone: 'danger', title: 'A atualização parou no meio e não conseguiu voltar sozinha',
      text: 'Veja no servidor o registro do contêiner “codice-atualizacao-…” (docker logs) e siga a seção de atualização do guia de operação. O backup feito antes da troca está guardado.',
    };
  }
  if (ago > 7 * DAY) return null;
  return status.state === 'rolled_back'
    ? { tone: 'warning', title: `A versão ${status.to} não ficou: o Códice voltou para a ${status.from}`, text: `Nada se perdeu: o banco é o de antes da troca. ${reason}` }
    : { tone: 'warning', title: `A atualização para a ${status.to} não foi feita`, text: `${reason} Nada mudou nesta instância.` };
}

function Notes({ release }) {
  return (
    <div className="text-[13px] leading-relaxed text-ink-soft [&_h3]:mb-1 [&_h3]:mt-3 [&_h3]:font-medium [&_h3]:text-ink [&_li]:mt-1 [&_p]:mt-2 [&_strong]:text-ink [&_ul]:list-disc [&_ul]:pl-5">
      <ReactMarkdown
        disallowedElements={['img']}
        components={{ a: ({ node: _node, ...rest }) => <a {...rest} target="_blank" rel="noreferrer" className="text-brand underline" /> }}
      >
        {release.notes || 'Esta versão não traz notas.'}
      </ReactMarkdown>
    </div>
  );
}

function ByHand({ version }) {
  return (
    <div className="flex flex-col gap-3">
      <p className="text-[13px] text-ink-soft">
        No servidor, faça um backup, troque o <code>docker-compose.full.yml</code> pelo da versão nova, escreva <code>CODICE_VERSION={version}</code> no <code>.env</code> e rode:
      </p>
      <CopyCommand
        label="Atualizar (no servidor)"
        command="docker compose -f docker-compose.full.yml pull && docker compose -f docker-compose.full.yml up -d"
      />
      <p className="text-[12px] text-ink-faint">
        Para atualizar por um botão aqui, com volta automática se algo der errado, ligue o serviço de atualização: <code>COMPOSE_PROFILES=updater</code> no <code>.env</code> e o mesmo comando.
        Ele vem desligado porque controla o Docker do servidor. O guia de operação explica.
      </p>
    </div>
  );
}

function Choices({ data }) {
  const save = useSetUpdates();
  const { settings } = data;
  // The hour is of who chooses it: the server may live in another time zone.
  const change = (part) => save.mutate({ ...settings, ...part, ...(part.auto ? { timezone: Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC' } : {}) });
  return (
    <div className="mt-5 flex flex-col gap-3 border-t border-border-hairline pt-5 text-[13px] text-ink">
      <label className="flex items-start gap-2">
        <input type="checkbox" className="mt-1" checked={settings.check} disabled={save.isPending} onChange={(event) => change({ check: event.target.checked, ...(event.target.checked ? {} : { auto: false }) })} />
        <span>
          Procurar versões novas uma vez por dia
          <span className="block text-[12px] text-ink-faint">O Códice lê a lista de versões no GitHub e não diz nada sobre esta instância.</span>
        </span>
      </label>
      {(data.ready || settings.auto) && (
        <label className="flex items-start gap-2">
          <input type="checkbox" className="mt-1" checked={settings.auto} disabled={save.isPending || !settings.check} onChange={(event) => change({ auto: event.target.checked })} />
          <span>
            Atualizar sozinho de madrugada
            <span className="block text-[12px] text-ink-faint">
              Às {settings.hour}h{settings.auto ? ` (${settings.timezone})` : ''}, com backup antes e volta automática se não der certo. Uma versão que muda o primeiro número (de 1 para 2) sempre espera por você.
            </span>
          </span>
        </label>
      )}
      {save.isError && <p role="alert" className="text-danger">{describeError(save.error)}</p>}
    </div>
  );
}

/** "Atualizações" (DEC-204): what came out after this version, and for the owner the button that installs it. */
export function UpdatesSection({ isOwner = false }) {
  const { data, isLoading, isError, error, refetch, isRefetching } = useUpdates();
  const check = useCheckUpdates();
  const run = useRunUpdate();
  const [asking, setAsking] = useState(false);
  // What this page was opened with: when the server becomes another version, the page is the old one's until it is loaded again.
  const [opened, setOpened] = useState(null);
  if (data && opened === null) setOpened(data.current);

  const running = data?.pending || data?.status?.state === 'running';
  const newest = data?.releases?.[0];
  const ended = running ? null : outcome(data?.status);
  const close = () => { setAsking(false); run.reset(); };

  return (
    <Section
      title="Atualizações"
      hint={data && (data.numbered ? `Esta instância roda o Códice ${data.current}.` : 'Esta cópia foi construída do código-fonte, e não de uma versão publicada: ela se atualiza pelo servidor.')}
      actions={isOwner && data && !running && <Btn disabled={check.isPending} onClick={() => check.mutate()}>{check.isPending ? 'Procurando…' : 'Procurar agora'}</Btn>}
    >
      {isLoading && <Loading />}
      {isError && !data && <LoadError error={error} onRetry={refetch} retrying={isRefetching}>Não foi possível saber das versões.</LoadError>}
      {data && (
        <div className="flex flex-col gap-4">
          {running && (
            <Notice tone="info" title={data.status?.state === 'running' && data.status.to ? `Atualizando para o Códice ${data.status.to}` : 'Atualização pedida'}>
              {isError
                ? 'O servidor não responde agora, o que é esperado durante a troca. Esta página espera por ele.'
                : `${data.status?.state === 'running' ? (PHASE[data.status.phase] ?? 'em andamento') : 'esperando o serviço de atualização começar'}.`}
            </Notice>
          )}
          {opened && opened !== data.current && !running && (
            <Notice tone="info" title="Esta página ainda é a da versão anterior" action={<Btn tone="primary" onClick={() => window.location.reload()}>Recarregar</Btn>} />
          )}
          {ended && (
            <Notice tone={ended.tone} title={ended.title}>
              {ended.text}
              {data.status.state !== 'succeeded' && data.status.detail && (
                <p className="mt-1 text-[12px] text-ink-soft">Detalhe técnico: <code className="break-all">{data.status.detail}</code></p>
              )}
              {isOwner && data.status.backup && <p className="mt-1 text-[12px] text-ink-soft">Backup de antes da troca: <code className="break-all">{data.status.backup}</code></p>}
            </Notice>
          )}
          {!running && newest && (
            <>
              <div className="flex flex-wrap items-center justify-between gap-3">
                <h3 className="text-[15px] font-medium text-ink">Códice {newest.version} disponível</h3>
                {isOwner && data.numbered && data.ready && <Btn tone="primary" onClick={() => setAsking(true)}>Atualizar…</Btn>}
              </div>
              {data.releases.map((release) => (
                <article key={release.version} aria-label={`Novidades da ${release.version}`}>
                  <p className="text-[12px] text-ink-faint">{release.version} · {formatDate(release.publishedAt)}</p>
                  <Notes release={release} />
                </article>
              ))}
              {isOwner && !(data.numbered && data.ready) && <ByHand version={newest.version} />}
              {!isOwner && <p className="text-[12px] text-ink-faint">Quem atualiza é o dono da instância.</p>}
            </>
          )}
          {!running && !newest && (
            <p className="text-[13px] text-ink-soft">
              {data.checkedAt ? `Nenhuma versão mais nova (procurado ${formatAge(Date.now() - new Date(data.checkedAt).getTime())}).` : 'Ainda não procurei versões novas.'}
            </p>
          )}
          {data.checkFailed && <p className="text-[13px] text-warning">Da última vez não consegui ler a lista de versões. O servidor tem acesso à internet?</p>}
          {check.isError && <p role="alert" className="text-[13px] text-danger">{describeError(check.error)}</p>}
          {isOwner && <Choices data={data} />}
        </div>
      )}
      {asking && newest && (
        <AskPassword
          title={`Atualizar para o Códice ${newest.version}?`}
          message={(
            <p>
              O servidor baixa a versão nova, faz um backup e troca os serviços. O Códice fica <strong>fora do ar por alguns minutos</strong>, para todo mundo.
              Se a versão nova não funcionar, ele volta sozinho para a {data.current}, com tudo como estava.
            </p>
          )}
          confirmLabel="Atualizar"
          busy={run.isPending}
          error={run.isError ? (messageOf(run.error?.response?.data) || describeError(run.error)) : ''}
          onConfirm={(password) => run.mutate({ version: newest.version, password }, { onSuccess: close })}
          onCancel={close}
        />
      )}
    </Section>
  );
}
