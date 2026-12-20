// @vitest-environment jsdom
/**
 * A private backup is "OpenIPC's maintainers only": a maintainer signed in to
 * the Club downloads it from the receipt and the board's panel, through the
 * Club's address; anyone else sees only that it exists.
 */
import { afterEach, expect, test, vi } from 'vitest';
import { act, cleanup, render, waitFor } from '@testing-library/preact';
import Receipt from './Receipt.tsx';
import OwnerReports from './OwnerReports.tsx';
import { useBoardsTranslations } from '../../lib/boards-i18n';
import { CHANGED } from '../../lib/club';

afterEach(() => { cleanup(); vi.unstubAllGlobals(); localStorage.clear(); history.replaceState(null, '', '/'); });

const report = {
  schema: 1, id: 'r-4c6gx9hb', received_at: '2026-12-19T10:00:00Z', channel: 'ipctool', status: 'published',
  backup_consent: 'private', files: [
    { position: 1, kind: 'photo', name: 'board.jpg', bytes: 1000, url: '/api/v1/reports/r-4c6gx9hb/files/1?v=abcdef123456' },
    { position: 2, kind: 'backup', name: 'backup.bin', bytes: 8388608, private: true },
  ], models: [{ id: 'intervision-a1', model: 'A1', manufacturer: 'Intervision' }], same_board: 0,
};

function serve(maintainer: boolean | null) {
  if (maintainer !== null) localStorage.setItem('openipc.club', '1');
  const fetch = vi.fn(async (url: string) => {
    if (url === '/api/v1/club/me') {
      return new Response(JSON.stringify({ member: { id: 'm-1', name: 'D', maintainer, quiet: false, identities: [], stars: 0, pending: 0 }, sign_in: {} }));
    }
    if (url.startsWith('/api/v1/reports?')) return new Response(JSON.stringify({ schema: 1, model: 'intervision-a1', reports: [report] }));
    return new Response(JSON.stringify(report));
  });
  vi.stubGlobal('fetch', fetch);
  return fetch;
}

const backupLink = (root: Element) => root.querySelector('a[href="/api/v1/club/reports/r-4c6gx9hb/files/2"]');

test('a maintainer downloads the private backup from the receipt', async () => {
  history.replaceState(null, '', '/cameras/report/?id=r-4c6gx9hb');
  serve(true);
  const { container, findByText } = render(<Receipt locale="en" />);
  await findByText('backup.bin');
  await waitFor(() => expect(backupLink(container)).not.toBeNull());
});

test('a member who is not a maintainer gets no link to it', async () => {
  history.replaceState(null, '', '/cameras/report/?id=r-4c6gx9hb');
  const fetch = serve(false);
  const { container, findByText } = render(<Receipt locale="en" />);
  await findByText('backup.bin');
  await waitFor(() => expect(fetch).toHaveBeenCalledWith('/api/v1/club/me', expect.anything()));
  expect(backupLink(container)).toBeNull();
});

test('a visitor who never signed in is not asked who they are', async () => {
  history.replaceState(null, '', '/cameras/report/?id=r-4c6gx9hb');
  const fetch = serve(null);
  const { container, findByText } = render(<Receipt locale="en" />);
  await findByText('backup.bin');
  expect(backupLink(container)).toBeNull();
  expect(fetch.mock.calls.map((c) => c[0])).not.toContain('/api/v1/club/me');
});

test('a maintainer who signs in after the receipt loaded gets the link', async () => {
  history.replaceState(null, '', '/cameras/report/?id=r-4c6gx9hb');
  serve(null);
  const { container, findByText } = render(<Receipt locale="en" />);
  await findByText('backup.bin');
  expect(backupLink(container)).toBeNull();
  act(() => { window.dispatchEvent(new CustomEvent(CHANGED, { detail: { id: 'm-1', maintainer: true } })); });
  await waitFor(() => expect(backupLink(container)).not.toBeNull());
});

function Panel() {
  const t = useBoardsTranslations('en');
  return <OwnerReports model="intervision-a1" locale="en" t={t} />;
}

test('the board panel links the private backup for a maintainer', async () => {
  serve(true);
  const { container } = render(<Panel />);
  await waitFor(() => expect(backupLink(container)).not.toBeNull());
});
