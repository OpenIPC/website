// @vitest-environment jsdom
/** A board whose chip nobody has named asks its owner for it, on its page. */
import { afterEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, waitFor } from '@testing-library/preact';
import { useBoardsTranslations } from '../../lib/boards-i18n';
import { chipUnknown, type Entry, type Inside } from '../../lib/boards/model';
import { ChipAsk } from './BoardPanel';

const t = useBoardsTranslations('en');
afterEach(() => { cleanup(); vi.unstubAllGlobals(); localStorage.clear(); });

test('ipctool\'s output goes as the report itself, for this board', async () => {
  const sent: FormData[] = [];
  vi.stubGlobal('fetch', vi.fn(async (_url: string, init?: RequestInit) => {
    sent.push(init?.body as FormData);
    return new Response(JSON.stringify({ id: 'r-abcd2345', receipt_url: '', files: [] }), { status: 201 });
  }));
  const { container, getByText, getByRole } = render(<ChipAsk model="tiandy-tc-c32xn" locale="en" t={t} />);
  expect(container.querySelector('form')).toBeNull();
  expect(container.querySelector('a[href="/cameras/report"]')).not.toBeNull();
  fireEvent.click(getByRole('button', { name: 'Paste ipctool\'s output' }));
  expect(container.querySelector('input[type="file"]')).toBeNull();
  fireEvent.input(container.querySelector('textarea')!, { target: { value: 'chip:\n  vendor: Goke\n' } });
  fireEvent.submit(container.querySelector('form')!);
  await waitFor(() => expect(getByText(/Received as r-abcd2345/)).toBeTruthy());
  expect(sent[0].get('model')).toBe('tiandy-tc-c32xn');
  expect(sent[0].get('yaml')).toBe('chip:\n  vendor: Goke\n');
  expect(sent[0].get('ipctool')).toBeNull();
});

test('the photo way opens the form on photos', () => {
  const { container, getByRole } = render(<ChipAsk model="tiandy-tc-c32xn" locale="en" t={t} />);
  fireEvent.click(getByRole('button', { name: 'Send a photo of the chip' }));
  expect(container.querySelector('input[type="file"]')?.getAttribute('accept')).toContain('image/jpeg');
});

test('a Hikvision camera asks for a boot log too, and explains the codes on its chips', () => {
  const { container, getByRole, rerender } = render(<ChipAsk model="hikvision-ds-2cd1043g0-i" maker="hikvision" locale="ru" t={useBoardsTranslations('ru')} />);
  expect(container.querySelector('a[href="/ru/cameras/hikvision-chips"]')).not.toBeNull();
  fireEvent.click(getByRole('button', { name: 'Вставить лог загрузки' }));
  expect(container.querySelector('form')).not.toBeNull();
  rerender(<ChipAsk model="tiandy-tc-c32xn" maker="tiandy" locale="ru" t={useBoardsTranslations('ru')} />);
  expect(container.querySelector('a[href="/ru/cameras/hikvision-chips"]')).toBeNull();
});

test('asked only where nothing names a chip', () => {
  const m = (x: object) => ({ soc: null, soc_label: null, family: null, devices: [], coupler: null, ...x }) as unknown as Entry;
  const inside = (board: Entry | null) => [{ code: 'X', board, status: 'likely' }] as unknown as Inside[];
  expect(chipUnknown(m({}), [])).toBe(true);
  expect(chipUnknown(m({ soc: 'ssc377' }), [])).toBe(false);
  expect(chipUnknown(m({ soc_label: 'XM530' }), [])).toBe(false);
  expect(chipUnknown(m({ coupler: { key: 'a.box' } }), [])).toBe(false);
  expect(chipUnknown(m({}), inside(null))).toBe(true);
  expect(chipUnknown(m({}), inside(m({ soc: 'ssc377' })))).toBe(false);
});
