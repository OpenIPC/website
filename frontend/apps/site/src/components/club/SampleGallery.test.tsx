// @vitest-environment jsdom
/**
 * The Samples tab as a dataset viewer: filters with what each value would
 * leave, a filter that asks the service again and lands in the address, a
 * plate look carded by its read, keys that move and open, and one sample
 * whole beside the grid -- its stages, its read and each glyph.
 */
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, waitFor } from '@testing-library/preact';
import SampleGallery, { readHash, writeHash } from './SampleGallery.tsx';
import { useBoardsTranslations } from '../../lib/boards-i18n';

beforeEach(() => { history.replaceState(null, '', '/club/training/#samples'); });
afterEach(() => { cleanup(); vi.unstubAllGlobals(); });

const card = (id: string, extra: Record<string, unknown> = {}) => ({
  id, camera: 'k-jideswg7', received_at: '2026-12-23T01:51:00Z', why: 'logic_reject', light: 'night', build: 'master+681bfa7',
  frame_w: 640, frame_h: 384, frame: true, boxes: [{ box: [10, 20, 100, 60], label: 'car', score: 0.41, kept: false },
    { box: [0, 0, 640, 384], label: 'person', score: 0.06, kept: false }],
  models: ['yolov8n'], regions: 0, trigger_model: 'yolov8n', decision: 'detect:below_threshold', top_score: 0.41, ...extra,
});

function stub() {
  const asked: string[] = [];
  vi.stubGlobal('fetch', vi.fn(async (url: string) => {
    asked.push(url);
    if (url.startsWith('/api/v1/club/samples/gallery')) {
      return new Response(JSON.stringify({
        items: [card('s-aaaaaaaaaa', { models: ['lpr_spotter', 'lpr_recognizer'], crop: 'regions/2.jpg', text: '0520P0750', text_conf: 0.01,
          decision: 'lpr-vote:not_a_vote:whole_unsure', boxes: [] }), card('s-bbbbbbbbbb')],
        shown: 30, hidden: 0, collapsed: 28 }));
    }
    if (url.startsWith('/api/v1/club/samples/facets')) {
      return new Response(JSON.stringify({ model: [{ key: 'yolov8n', n: 20 }, { key: 'lpr_spotter', n: 10 }], label: [{ key: 'car', n: 12 }],
        decision: [{ key: 'lpr-vote:not_a_vote:whole_unsure', n: 7 }], why: [{ key: 'logic_reject', n: 30 }], light: [{ key: 'night', n: 30 }],
        camera: [{ key: 'k-jideswg7', n: 30 }], build: [{ key: 'master+681bfa7', n: 30 }] }));
    }
    if (url === '/api/v1/club/samples/s-aaaaaaaaaa') {
      return new Response(JSON.stringify({ ...card('s-aaaaaaaaaa'), files: ['frame.jpg', 'regions/1.jpg', 'regions/2.jpg'], doc: {
        frame: { w: 640, h: 384, file: 'frame.jpg' }, trigger: { stage: 's1', why: 'logic_reject' },
        stages: [
          { id: 's0', model: { name: 'lpr_spotter', rev: 2 }, output: 'quads', input: { file: 'regions/1.jpg' },
            result: [{ quad: [1, 2, 3, 4, 5, 6, 7, 8], label: 'plate', score: 0.47, kept: true }], logic: { name: 'lpr-pick', rev: 12, decision: 'picked' } },
          { id: 's1', parent: { stage: 's0', item: 0 }, model: { name: 'lpr_recognizer', rev: 2 }, output: 'text', input: { file: 'regions/2.jpg' },
            result: [{ text: '0520P0750', conf: 0.01, glyph_conf: [0.1, 0.2, 0.3, 0.9, 0.9, 0.9, 0.9, 0.9, 0.9] }],
            logic: { name: 'lpr-vote', rev: 12, decision: 'not_a_vote:whole_unsure' } },
        ] } }));
    }
    return new Response('{}', { status: 404 });
  }));
  return asked;
}

const t = useBoardsTranslations('en');

test('filters say what each value would leave, and picking one asks again and lands in the address', async () => {
  const asked = stub();
  const { findByText, getByLabelText, getAllByText } = render(<SampleGallery t={t} locale="en" />);
  expect(await findByText('0520P0750')).toBeTruthy();
  expect(getAllByText('2 samples · 28 near-duplicates folded').length).toBe(1);
  // Folded unless the address says otherwise.
  expect(asked.find((u) => u.startsWith('/api/v1/club/samples/gallery'))).toBe('/api/v1/club/samples/gallery?collapse=minute');
  const lpr = (await findByText('lpr_spotter', { selector: 'span[title]' })).closest('label')!;
  expect(lpr.textContent).toContain('10');
  fireEvent.click(lpr.querySelector('input')!);
  await waitFor(() => expect(asked.at(-2)).toBe('/api/v1/club/samples/gallery?model=lpr_spotter&collapse=minute'));
  expect(location.hash).toBe('#samples?model=lpr_spotter');
  expect(getByLabelText('Only with results the logic dropped')).toBeTruthy();
});

test('a plate look is carded by its read; a whole-frame box is a word, not a rectangle', async () => {
  stub();
  const { findByText, container } = render(<SampleGallery t={t} locale="en" />);
  await findByText('0520P0750');
  expect(container.textContent).toContain('person 0.06 · whole frame');
  // Of the second card's two boxes, only the one that is not the whole frame is drawn.
  const second = container.querySelectorAll('ul > li')[1];
  expect(second.querySelectorAll('svg rect').length).toBe(1);
  expect(second.querySelector('svg image')!.getAttribute('href')).toBe('/api/v1/club/samples/s-bbbbbbbbbb/files/frame.jpg');
});

test('keys move and open, the pane shows the sample whole, and Escape closes it', async () => {
  stub();
  const { findByText, container } = render(<SampleGallery t={t} locale="en" />);
  await findByText('0520P0750');
  fireEvent.keyDown(window, { key: 'ArrowRight' });
  fireEvent.keyDown(window, { key: 'Enter' });
  expect(await findByText('lpr-vote: not_a_vote:whole_unsure')).toBeTruthy();
  expect(location.hash).toBe('#samples?open=s-aaaaaaaaaa');
  const pane = container.querySelector('[role="dialog"]')!;
  expect(pane.querySelector('[aria-label="How sure of each glyph"]')!.children.length).toBe(9);
  fireEvent.keyDown(window, { key: 'Escape' });
  await waitFor(() => expect(container.querySelector('[role="dialog"]')).toBeNull());
  expect(location.hash).toBe('#samples');
});

test('the address round-trips a view, and an old #s- link still opens its sample', () => {
  const h = writeHash({ model: ['a', 'b'], label: ['car'], dropped: true, score_min: 0.2 }, 's-cccccccccc');
  const back = readHash(h);
  expect(back.filter).toEqual({ model: ['a', 'b'], label: ['car'], dropped: true, score_min: 0.2 });
  expect(readHash(writeHash({ collapse: 'hour' }, null)).filter).toEqual({ collapse: 'hour' });
  expect(readHash('#samples').filter).toEqual({ collapse: 'minute' });
  expect(back.open).toBe('s-cccccccccc');
  expect(readHash('#s-dddddddddd').open).toBe('s-dddddddddd');
  expect(readHash('#samples?open=../x').open).toBeNull();
});

test('Back undoes what was done on the page: the sample opened, then the filter changed', async () => {
  history.replaceState(null, '', '/club/training/#samples');
  stub();
  const { findByText, container } = render(<SampleGallery t={t} locale="en" />);
  await findByText('0520P0750');
  // A filter: one step.
  const lpr = (await findByText('lpr_spotter', { selector: 'span[title]' })).closest('label')!;
  fireEvent.click(lpr.querySelector('input')!);
  expect(location.hash).toBe('#samples?model=lpr_spotter');
  // A sample opened: another; stepping to the next replaces it.
  fireEvent.click(await findByText('0520P0750'));
  await waitFor(() => expect(location.hash).toBe('#samples?model=lpr_spotter&open=s-aaaaaaaaaa'));
  fireEvent.keyDown(window, { key: 'j' });
  await waitFor(() => expect(location.hash).toBe('#samples?model=lpr_spotter&open=s-bbbbbbbbbb'));
  // Back: the pane closes, the filter stays.
  history.back();
  await waitFor(() => expect(container.querySelector('[role="dialog"]')).toBeNull());
  expect(location.hash).toBe('#samples?model=lpr_spotter');
  // Back again: the filter goes.
  history.back();
  await waitFor(() => expect(location.hash).toBe('#samples'));
});

test('a shared link to a sample: stepping and closing it stays on the page', async () => {
  history.replaceState(null, '', '/club/training/#samples?open=s-aaaaaaaaaa');
  const before = history.length;
  stub();
  const { container, findAllByText } = render(<SampleGallery t={t} locale="en" />);
  await findAllByText('0520P0750');
  await waitFor(() => expect(container.querySelector('[role="dialog"]')).not.toBeNull());
  fireEvent.keyDown(window, { key: 'j' });
  await waitFor(() => expect(location.hash).toBe('#samples?open=s-bbbbbbbbbb'));
  fireEvent.keyDown(window, { key: 'Escape' });
  await waitFor(() => expect(container.querySelector('[role="dialog"]')).toBeNull());
  expect(location.hash).toBe('#samples');
  expect(history.length).toBe(before);
});

test('Enter on a focused button is the button, not the selected sample', async () => {
  stub();
  const { container, findByText } = render(<SampleGallery t={t} locale="en" />);
  await findByText('0520P0750');
  fireEvent.keyDown(window, { key: 'ArrowRight' });
  const button = container.querySelector('aside button, nav button, button') as HTMLButtonElement;
  fireEvent.keyDown(button, { key: 'Enter' });
  expect(container.querySelector('[role="dialog"]')).toBeNull();
  fireEvent.keyDown(window, { key: 'Enter' });
  await waitFor(() => expect(container.querySelector('[role="dialog"]')).not.toBeNull());
});
