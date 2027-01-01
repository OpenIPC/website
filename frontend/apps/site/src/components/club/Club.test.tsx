// @vitest-environment jsdom
/**
 * A sign-in link opened in a browser other than the one that asked for it
 * signs nothing in by itself: /club names the account and waits for a click.
 */
import { afterEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, waitFor } from '@testing-library/preact';
import Club from './Club.tsx';

afterEach(() => { cleanup(); vi.unstubAllGlobals(); localStorage.clear(); });

test('a link from another browser asks whose account it is before signing in', async () => {
  window.history.replaceState({}, '', '/club/?confirm=abc123');
  const calls: string[] = [];
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    calls.push(`${init?.method ?? 'GET'} ${url}`);
    if (url.startsWith('/api/v1/club/finish/who')) return new Response(JSON.stringify({ provider: 'email', who: 'someone@example.org' }));
    if (url === '/api/v1/club/finish') return new Response(JSON.stringify({ member: { id: 'm-1', name: 'x', maintainer: false, quiet: false, identities: [], stars: 0, pending: 0 } }));
    return new Response(JSON.stringify({ member: null, sign_in: { telegram: null, github: false, email: true } }));
  }));
  const { findByText, getByRole } = render(<Club locale="en" />);
  expect(await findByText('Sign in as someone@example.org?')).toBeTruthy();
  expect(calls).not.toContain('POST /api/v1/club/finish');
  expect(window.location.search).toBe('');
  fireEvent.click(getByRole('button', { name: 'Sign in' }));
  await waitFor(() => expect(calls).toContain('POST /api/v1/club/finish'));
});

test('signed out, the page says to sign in the old way first; adding a way in does not', async () => {
  window.history.replaceState({}, '', '/club/');
  const hint = /^Signed in another way before\?/;
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ member: null, sign_in: { telegram: null, github: true, email: true } }))));
  const out = render(<Club locale="en" />);
  expect((await out.findByText(hint)).textContent).toContain('Add another way in');
  cleanup();

  const member = { id: 'm-1', name: 'Ivan', maintainer: false, quiet: false, identities: [{ provider: 'email', handle: 'ivan@example.org' }], stars: 0, report_stars: 0, wall_stars: 0, pending: 0 };
  vi.stubGlobal('fetch', vi.fn(async (url: string) => {
    if (url === '/api/v1/club/reports') return new Response(JSON.stringify({ member, reports: [] }));
    if (url === '/api/v1/club/cameras') return new Response(JSON.stringify({ cameras: [], code: null, listed: true, max_cameras: 10 }));
    return new Response(JSON.stringify({ member, sign_in: { telegram: null, github: true, email: true } }));
  }));
  const signedIn = render(<Club locale="en" />);
  fireEvent.click(await signedIn.findByRole('button', { name: 'Add another way in' }));
  expect(await signedIn.findByText('Continue with GitHub')).toBeTruthy();
  expect(signedIn.queryByText(hint)).toBeNull();
});

test('a report never published can be withdrawn, once its sender confirms', async () => {
  window.history.replaceState({}, '', '/club/');
  const member = { id: 'm-1', name: 'Ivan', maintainer: false, quiet: false, identities: [], stars: 0, report_stars: 0, wall_stars: 0, pending: 0 };
  const row = (id: string, status: string, withdrawable?: boolean) => ({ id, received_at: '2027-01-01T10:00:00Z', status, withdrawable, files: [], stars: 0, pending: 0 });
  let withdrawn = false;
  const posts: string[] = [];
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    if (init?.method === 'POST') { posts.push(url); withdrawn = true; return new Response(JSON.stringify({ status: 'withdrawn' })); }
    if (url === '/api/v1/club/reports') return new Response(JSON.stringify({ member, reports: [withdrawn ? row('r-aaaa2222', 'withdrawn') : row('r-aaaa2222', 'pending', true), row('r-bbbb3333', 'published')] }));
    if (url === '/api/v1/club/cameras') return new Response(JSON.stringify({ cameras: [], code: null, listed: true, max_cameras: 10 }));
    return new Response(JSON.stringify({ member, sign_in: { telegram: null, github: false, email: true } }));
  }));
  const sure = vi.fn(() => false);
  vi.stubGlobal('confirm', sure);
  const { findByRole, getAllByRole, queryByRole, findByText } = render(<Club locale="en" />);
  const button = await findByRole('button', { name: 'Withdraw' });
  expect(getAllByRole('button', { name: 'Withdraw' })).toHaveLength(1);
  fireEvent.click(button);
  expect(posts).toEqual([]);
  sure.mockReturnValue(true);
  fireEvent.click(button);
  expect(await findByText('Withdrawn')).toBeTruthy();
  expect(posts).toEqual(['/api/v1/club/reports/r-aaaa2222/withdraw']);
  expect(queryByRole('button', { name: 'Withdraw' })).toBeNull();
  // Nothing is left to add ipctool's report to.
  expect(document.getElementById('r-aaaa2222')!.textContent).not.toContain('Add ipctool');
});
