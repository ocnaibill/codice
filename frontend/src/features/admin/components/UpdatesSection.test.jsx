import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';

vi.mock('../../../lib/api', () => ({
  api: { get: vi.fn(), post: vi.fn(), put: vi.fn() },
}));
vi.mock('../systemLimits', async (original) => ({ ...(await original()), POLL_MS: 20 }));

import { act } from 'react';
import { api } from '../../../lib/api';
import { mount, flush } from '../testUtils';
import { UpdatesSection } from './UpdatesSection';

let view;
const NOW = new Date().toISOString();
const NEXT = { version: '1.1.0', publishedAt: '2027-01-10T12:00:00Z', notes: '### Novo\n\n- **Atualização pelo painel**\n\n![x](https://example.com/x.png)', url: 'https://example.com' };
const base = {
  current: '1.0.0', numbered: true, settings: { check: true, auto: false, hour: 4, timezone: 'UTC' }, releases: [NEXT],
  checkedAt: NOW, checkFailed: false, ready: true, pending: false, status: null,
};
const status = (extra) => ({ id: 'a', from: '1.0.0', to: '1.1.0', startedAt: NOW, finishedAt: NOW, ...extra });

let answer;
async function open(extra = {}, isOwner = true) {
  answer = { ...base, ...extra };
  api.get.mockImplementation(async () => { if (answer instanceof Error) throw answer; return { data: answer }; });
  view = await mount(<UpdatesSection isOwner={isOwner} />);
}
const wait = () => act(async () => { await new Promise((resolve) => setTimeout(resolve, 60)); });
const box = (pattern) => [...view.container.querySelectorAll('label')].find((l) => pattern.test(l.textContent)).querySelector('input');

beforeEach(() => vi.clearAllMocks());
afterEach(() => view.unmount());

describe('UpdatesSection (DEC-204)', () => {
  it('shows the new version with its notes, without loading a picture from outside', async () => {
    await open();
    expect(view.text()).toContain('Códice 1.1.0 disponível');
    expect(view.container.querySelector('strong').textContent).toBe('Atualização pelo painel');
    expect(view.container.querySelector('img')).toBeNull();
  });

  it('asks for the password and says what will happen before it asks the server', async () => {
    await open();
    api.post.mockResolvedValue({ data: { version: '1.1.0' } });
    await view.click(view.button('Atualizar…'));
    expect(view.dialog().textContent).toContain('fora do ar por alguns minutos');
    expect(view.dialog().textContent).toContain('volta sozinho para a 1.0.0');
    expect(api.post).not.toHaveBeenCalled();
    await view.type(view.dialog().querySelector('input'), 'segredo');
    await view.click(view.button('Atualizar'));
    expect(api.post).toHaveBeenCalledWith('/admin/updates/run', { version: '1.1.0', password: 'segredo' });
    expect(view.dialog()).toBeNull();
  });

  it('keeps the dialog open with the reason when the server refuses', async () => {
    await open();
    api.post.mockRejectedValue({ response: { status: 403, data: 'The password is not correct\n' } });
    await view.click(view.button('Atualizar…'));
    await view.type(view.dialog().querySelector('input'), 'errada');
    await view.click(view.button('Atualizar'));
    expect(view.dialog().querySelector('[role="alert"]').textContent).toMatch(/senha/i);
  });

  it('gives the way by hand when the updater is not on', async () => {
    await open({ ready: false });
    expect(view.button('Atualizar…')).toBeUndefined();
    expect(view.text()).toContain('CODICE_VERSION=1.1.0');
    expect(view.text()).toContain('COMPOSE_PROFILES=updater');
    expect(view.text()).not.toContain('Atualizar sozinho');
  });

  it('gives an admin the news and none of the buttons', async () => {
    await open({}, false);
    expect(view.text()).toContain('Códice 1.1.0 disponível');
    expect(view.text()).toContain('Quem atualiza é o dono');
    expect(view.container.querySelectorAll('button, input').length).toBe(0);
  });

  it('follows an update through the time the server is away, and offers to load the new page', async () => {
    await open({ status: status({ state: 'running', phase: 'backup', finishedAt: undefined }) });
    expect(view.text()).toContain('fazendo e conferindo um backup');
    expect(view.button('Atualizar…')).toBeUndefined();
    answer = new Error('Network Error');
    await wait();
    expect(view.text()).toContain('O servidor não responde agora, o que é esperado');
    answer = { ...base, current: '1.1.0', releases: [], status: status({ state: 'succeeded' }) };
    await wait();
    expect(view.text()).toContain('Atualizado para o Códice 1.1.0');
    expect(view.button('Recarregar')).toBeDefined();
  });

  it('says why an update did not stay, and that nothing was lost', async () => {
    await open({ status: status({ state: 'rolled_back', code: 'start', detail: 'boom', backup: '/backups/a.tar' }) });
    expect(view.text()).toContain('A versão 1.1.0 não ficou: o Códice voltou para a 1.0.0');
    expect(view.text()).toContain('Nada se perdeu');
    expect(view.text()).toContain('boom');
    expect(view.text()).toContain('/backups/a.tar');
  });

  it('explains a refusal that the person can fix', async () => {
    await open({ status: status({ state: 'failed', code: 'compose_changed' }) });
    expect(view.text()).toContain('foi alterado à mão');
    expect(view.text()).toContain('Nada mudou nesta instância');
  });

  it('turns on the automatic update with the time zone of who chose it, and turning the search off turns it off', async () => {
    await open();
    api.put.mockImplementation(async (_url, settings) => ({ data: { ...base, settings } }));
    await view.click(box(/Atualizar sozinho/));
    expect(api.put).toHaveBeenCalledWith('/admin/updates/settings', { check: true, auto: true, hour: 4, timezone: Intl.DateTimeFormat().resolvedOptions().timeZone });
    await flush();
    await view.click(box(/Procurar versões/));
    expect(api.put.mock.calls[1][1]).toMatchObject({ check: false, auto: false });
  });

  it('looks for versions on request, and says when it could not', async () => {
    await open({ releases: [], checkedAt: null });
    expect(view.text()).toContain('Ainda não procurei');
    api.post.mockResolvedValue({ data: { ...base, releases: [], checkFailed: true } });
    await view.click(view.button('Procurar agora'));
    expect(api.post.mock.calls[0][0]).toBe('/admin/updates/check');
    expect(view.text()).toContain('não consegui ler a lista de versões');
  });
});
