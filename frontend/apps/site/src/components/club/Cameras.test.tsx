// @vitest-environment jsdom
/**
 * A member's cameras on /club: each says what it earns or why it does not, a
 * code links another, and the leaderboard lists every member who did not opt
 * out, marking the member's own row.
 */
import { afterEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, waitFor } from '@testing-library/preact';
import Club from './Club.tsx';
import Leaderboard from './Leaderboard.tsx';
import { ago } from './Cameras.tsx';
import type { Camera, LinkCode } from '../../lib/club';

afterEach(() => { cleanup(); vi.unstubAllGlobals(); localStorage.clear(); });

const member = { id: 'm-1', name: 'Andrei', maintainer: false, quiet: false, identities: [], stars: 15, report_stars: 8, wall_stars: 7, pending: 0 };

const cam = (over: Partial<Camera>): Camera => ({
  token: '0123456789abcdef', name: 'Garden, Tbilisi', soc: 'gk7205v300', sensor: 'sc223a', firmware: '2.6.10.04-lite',
  linked_at: '2026-09-01T00:00:00Z', first_seen: '2026-06-01T00:00:00Z', last_frame: new Date(Date.now() - 6 * 60_000).toISOString(),
  last_day: new Date().toISOString().slice(0, 10), days: 50, wall_days: 120, stars: 7, status: 'joined', counts: true, need_days: 0, need_age: 0,
  next_star: 10, rare: true, bonus: 'paid', show_owner: false, about: {}, ...over,
});

function stub(cameras: Camera[], code: LinkCode | null = null) {
  const calls: string[] = [];
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    calls.push(`${init?.method ?? 'GET'} ${url}${init?.body ? ' ' + String(init.body) : ''}`);
    if (url === '/api/v1/club/me') return new Response(JSON.stringify({ member, sign_in: { telegram: null, github: false, email: true } }));
    if (url === '/api/v1/club/reports') return new Response(JSON.stringify({ member, reports: [] }));
    if (url === '/api/v1/club/cameras') return new Response(JSON.stringify({ cameras, code, listed: false, max_cameras: 10 }));
    if (url === '/api/v1/club/cameras/code') {
      code = { code: 'club-7K3Q-9XPA', expires_at: '2026-10-05T07:00:00Z' };
      return new Response(JSON.stringify({ code }));
    }
    return new Response(JSON.stringify({}));
  }));
  return calls;
}

test('each camera says what it earns, or why not', async () => {
  stub([
    cam({}),
    cam({ token: '1111111111111111', name: '', status: 'counting', days: 12, need_days: 8, stars: 0, rare: false, bonus: 'open' }),
    cam({ token: '2222222222222222', name: 'Garage', status: 'dark', stars: 0, rare: false }),
    cam({ token: '3333333333333333', name: 'Attic', status: 'silent', counts: false, rare: false }),
  ]);
  const { findByText, getByText, getAllByText } = render(<Club locale="en" />);
  expect(await findByText('My cameras on the Open Wall')).toBeTruthy();
  expect(getByText('Earning stars')).toBeTruthy();
  expect(getByText('Rare hardware')).toBeTruthy();
  expect(getByText('next ★ in 10 days')).toBeTruthy();
  expect(getByText('Counting: day 12 of 20')).toBeTruthy();
  expect(getByText('It earns +5 ★ after 8 more days with real pictures.')).toBeTruthy();
  expect(getByText('Camera without a caption')).toBeTruthy();
  expect(getByText('Not counting: dark pictures')).toBeTruthy();
  expect(getByText('3 of 10 count towards stars')).toBeTruthy();
  // Each links to its own wall page; the pictures are not on /club.
  expect(getAllByText('Its wall page')[0].getAttribute('href')).toBe('/open-wall/camera/0123456789abcdef');
  // Where the total comes from.
  expect(getByText('From the Open Wall')).toBeTruthy();
});

test('a camera with no bonus to earn says why, and what it earns instead', async () => {
  stub([cam({ status: 'counting', days: 12, need_days: 8, stars: 0, rare: false, bonus: 'same' })]);
  const { findByText, queryByText } = render(<Club locale="en" />);
  expect(await findByText('No +5 ★ for this one: another of your cameras has the same chip and sensor.')).toBeTruthy();
  expect(await findByText(/it earns \+1 ★ for every further 30 days/)).toBeTruthy();
  expect(queryByText(/It earns \+5/)).toBeNull();
});

test('a code links a camera, and naming oneself on its page is a separate choice', async () => {
  const calls = stub([cam({})]);
  const { findByRole, findByText, getByLabelText } = render(<Club locale="en" />);
  fireEvent.click(await findByRole('button', { name: 'Get a code' }));
  expect(await findByText('club-7K3Q-9XPA')).toBeTruthy();
  expect(calls).toContain('POST /api/v1/club/cameras/code');

  fireEvent.click(getByLabelText('Show my name on its wall page'));
  await waitFor(() => expect(calls).toContain('POST /api/v1/club/cameras/0123456789abcdef/owner {"show":true}'));
});

test('unlinking asks first', async () => {
  const calls = stub([cam({})]);
  const { findByRole, getByRole, getByText } = render(<Club locale="en" />);
  fireEvent.click(await findByRole('button', { name: 'Unlink' }));
  expect(calls.some((c) => c.includes('/unlink'))).toBe(false);
  expect(getByText('Unlink it? Its stars stay yours')).toBeTruthy();
  fireEvent.click(getByRole('button', { name: 'Unlink' }));
  await waitFor(() => expect(calls).toContain('POST /api/v1/club/cameras/0123456789abcdef/unlink'));
});

test('the leaderboard marks the member, and switches period', async () => {
  const calls: string[] = [];
  vi.stubGlobal('fetch', vi.fn(async (url: string) => {
    calls.push(url);
    return new Response(JSON.stringify({ period: 'all', members: [
      { rank: 1, name: 'Mikhail', reports: 61, wall: 7, stars: 68 },
      { rank: 2, name: 'Andrei', reports: 22, wall: 15, stars: 37, you: true },
    ] }));
  }));
  const { findByText, getByText, getByRole } = render(<Leaderboard locale="en" />);
  expect(await findByText('Mikhail')).toBeTruthy();
  expect(getByText('★ 68')).toBeTruthy();
  expect(getByText('· you')).toBeTruthy();
  fireEvent.click(getByRole('tab', { name: 'Last 30 days' }));
  await waitFor(() => expect(calls).toContain('/api/v1/club/leaderboard?period=30d'));
});

test('an empty leaderboard says when stars start, or that the month had none', async () => {
  vi.stubGlobal('fetch', vi.fn(async (url: string) =>
    new Response(JSON.stringify({ period: url.endsWith('30d') ? '30d' : 'all', members: [] }))));
  const { findByText, getByRole } = render(<Leaderboard locale="en" />);
  expect((await findByText(/^Nobody on the leaderboard has stars yet/)).textContent).toContain('no sooner than 30 days after it was linked');
  fireEvent.click(getByRole('tab', { name: 'Last 30 days' }));
  expect(await findByText('Nobody on the leaderboard earned stars in the last 30 days.')).toBeTruthy();
});

test('over the leaderboard, how many take part, counted for the period', async () => {
  const totals = { all: { members: 54, reporters: 16, cameras: 8 }, '30d': { members: 21, reporters: 1, cameras: 3 } };
  vi.stubGlobal('fetch', vi.fn(async (url: string) => {
    const period = url.endsWith('30d') ? '30d' : 'all';
    return new Response(JSON.stringify({ period, members: [], totals: totals[period] }));
  }));
  const { findByText, getByRole } = render(<Leaderboard locale="en" />);
  expect(await findByText('54 members · 16 sent reports · 8 cameras on the Open Wall')).toBeTruthy();
  fireEvent.click(getByRole('tab', { name: 'Last 30 days' }));
  expect(await findByText('21 joined · 1 sent a report · 3 cameras earned stars')).toBeTruthy();
  cleanup();
  const ru = render(<Leaderboard locale="ru" />);
  expect(await ru.findByText('54 участника · 16 прислали отчёты · 8 камер на Open Wall')).toBeTruthy();
  fireEvent.click(ru.getByRole('tab', { name: 'За 30 дней' }));
  expect(await ru.findByText('21 вступил · 1 прислал отчёт · 3 камеры получили звёзды')).toBeTruthy();
  cleanup();
  const zh = render(<Leaderboard locale="zh" />);
  expect(await zh.findByText('54 名成员 · 16 人提交了报告 · Open Wall 上的 8 台摄像头')).toBeTruthy();
});

test('no totals line when the leaderboard did not load', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => new Response('{}', { status: 500 })));
  const { findByRole, queryByText } = render(<Leaderboard locale="en" />);
  await findByRole('alert');
  expect(queryByText(/members ·/)).toBeNull();
});

test('ago speaks the page language', () => {
  const now = Date.parse('2026-10-04T12:00:00Z');
  expect(ago('2026-10-04T11:54:00Z', 'en', now)).toBe('6 minutes ago');
  expect(ago('2026-10-02T12:00:00Z', 'en', now)).toBe('2 days ago');
});

test('a code a camera linked elsewhere sent says why nothing happened', async () => {
  stub([], { code: 'club-7K3Q-9XPA', expires_at: '2026-10-05T07:00:00Z', blocked: true });
  const { findByRole } = render(<Club locale="en" />);
  expect((await findByRole('alert')).textContent).toContain('linked to another account');
});

test('a member describes a camera and picks its board', async () => {
  const calls = stub([cam({ about_hidden: 'an address' })]);
  const club = globalThis.fetch;
  const model = { id: 'acme-b1', model: 'B1', soc: 'gk7205v300', soc_label: 'GK7205V300', tags: [], aliases: [], units: [], summary: null, coverage: {}, sources: [] };
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => (url.startsWith('/api/v1/boards')
    ? new Response(JSON.stringify({ manufacturers: [{ id: 'acme', name: 'Acme', aliases: [], models: [model] }], sources: [] }))
    : club(url, init))));
  const { findByRole, findByText, getByLabelText, getByText, getByRole } = render(<Club locale="en" />);
  expect(await findByText(/A maintainer took this description off the camera's page: an address/)).toBeTruthy();
  fireEvent.click(await findByRole('button', { name: 'Describe this camera' }));
  expect(getByText(/Everyone can read this/)).toBeTruthy();
  const text = getByLabelText('About this camera');
  fireEvent.input(text, { target: { value: 'see https://evil.example/' } });
  fireEvent.click(getByRole('button', { name: 'Save' }));
  expect(calls.some((c) => c.includes('/about'))).toBe(false);
  expect(getByRole('alert')).toBeTruthy();
  fireEvent.input(text, { target: { value: 'PTZ, 2.8 mm' } });
  fireEvent.input(getByLabelText('Its board in our catalogue'), { target: { value: 'acme b1' } });
  fireEvent.click(await findByRole('button', { name: /Acme B1/ }));
  fireEvent.click(getByRole('button', { name: 'Save' }));
  await waitFor(() => expect(calls).toContain('POST /api/v1/club/cameras/0123456789abcdef/about {"text":"PTZ, 2.8 mm","board":"acme-b1"}'));
});
