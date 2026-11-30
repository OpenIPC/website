// @vitest-environment jsdom
/**
 * Training samples on /club: a code to enrol a camera, each camera's count,
 * stopping one, and deleting everything they sent. No sample is shown.
 */
import { afterEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, waitFor } from '@testing-library/preact';
import Samples from './Samples.tsx';
import { useBoardsTranslations } from '../../lib/boards-i18n';

afterEach(() => { cleanup(); vi.unstubAllGlobals(); });

function Harness() {
  return <Samples t={useBoardsTranslations('en')} />;
}

test('a code is got, a camera stopped, and everything deleted', async () => {
  const posted: string[] = [];
  let cams = [{ id: 'k-abcd2345', name: 'gate', enrolled_at: '2026-11-30T10:00:00Z', samples: 3, today: 1 }];
  vi.stubGlobal('confirm', () => true);
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    if (init?.method === 'POST') posted.push(url);
    if (url === '/api/v1/club/samples/mine') return new Response(JSON.stringify({ cameras: cams }));
    if (url === '/api/v1/club/samples/code') return new Response(JSON.stringify({ code: 'data-ab12-cd34', expires_at: '2026-12-01T10:00:00Z' }));
    if (url === '/api/v1/club/samples/cameras/k-abcd2345/revoke') {
      cams = [{ ...cams[0], revoked_at: '2026-11-30T11:00:00Z' } as typeof cams[0]];
      return new Response(JSON.stringify({ revoked: true }));
    }
    if (url === '/api/v1/club/samples/delete') {
      cams = [{ ...cams[0], samples: 0, today: 0 }];
      return new Response(JSON.stringify({ deleted: 3 }));
    }
    return new Response('{}', { status: 404 });
  }));
  const { findByText, getByRole, findByTestId, queryByRole } = render(<Harness />);
  expect(await findByText('3 sent, 1 today')).toBeTruthy();
  fireEvent.click(getByRole('button', { name: 'Get an enrolment code' }));
  expect((await findByTestId('sample-code')).textContent).toBe('data-ab12-cd34');
  fireEvent.click(getByRole('button', { name: 'Stop this one' }));
  expect(await findByText('stopped')).toBeTruthy();
  fireEvent.click(getByRole('button', { name: 'Delete everything they sent' }));
  expect(await findByText('3 deleted.')).toBeTruthy();
  await waitFor(() => expect(queryByRole('button', { name: 'Delete everything they sent' })).toBeNull());
  expect(posted).toEqual(['/api/v1/club/samples/code', '/api/v1/club/samples/cameras/k-abcd2345/revoke',
    '/api/v1/club/samples/delete']);
});
