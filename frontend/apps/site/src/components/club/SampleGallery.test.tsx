// @vitest-environment jsdom
/**
 * The Samples tab: a grid of frames with what was found drawn on them,
 * filters that ask the service again, the hidden ones counted, and one
 * sample opened whole -- its crops, the plate read, how sure each glyph is.
 */
import { afterEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, waitFor } from '@testing-library/preact';
import SampleGallery from './SampleGallery.tsx';
import { useBoardsTranslations } from '../../lib/boards-i18n';
import type { Overview } from '../../lib/samples';

afterEach(() => { cleanup(); vi.unstubAllGlobals(); history.replaceState(null, '', '/club/training/'); });

const o = {
  models: [{ name: 'yolov8n', labels: [{ key: 'car', n: 3 }, { key: 'person', n: 1 }] }, { name: 'lpr_spotter', labels: [{ key: 'plate', n: 2 }] }],
  triggers: [{ key: 'uncertain', n: 3 }], cameras: [{ id: 'k-jideswg7', samples: 3 }], builds: [{ build: 'master+681bfa7' }],
} as unknown as Overview;

const card = (id: string, text?: string) => ({
  id, camera: 'k-jideswg7', received_at: '2026-12-24T10:00:00Z', why: 'uncertain', light: 'day', build: 'master+681bfa7',
  frame_w: 640, frame_h: 384, frame: true, boxes: [{ box: [10, 20, 100, 60], label: 'car', score: 0.41, kept: false }],
  models: ['yolov8n', 'lpr_spotter', 'lpr_recognizer'], regions: 2, text, text_conf: text ? 0.42 : undefined,
});

function stub() {
  const asked: string[] = [];
  vi.stubGlobal('fetch', vi.fn(async (url: string) => {
    asked.push(url);
    if (url.startsWith('/api/v1/club/samples/gallery')) {
      return new Response(JSON.stringify({ items: [card('s-aaaaaaaaaa', 'A666EX190'), card('s-bbbbbbbbbb')], shown: 2, hidden: 7548 }));
    }
    if (url === '/api/v1/club/samples/s-aaaaaaaaaa') {
      return new Response(JSON.stringify({ ...card('s-aaaaaaaaaa'), files: ['frame.jpg', 'regions/1.jpg', 'regions/2.jpg'], doc: {
        frame: { w: 640, h: 384, file: 'frame.jpg' }, trigger: { stage: 's2', why: 'logic_reject' },
        stages: [
          { id: 's0', model: { name: 'lpr_spotter', rev: 2 }, output: 'quads', input: { file: 'regions/1.jpg', box: [1, 2, 3, 4] },
            result: [{ quad: [1, 2, 3, 4, 5, 6, 7, 8], label: 'plate', score: 0.6, kept: true }], logic: { name: 'lpr-pick', rev: 12, decision: 'picked' } },
          { id: 's2', parent: { stage: 's0', item: 0 }, model: { name: 'lpr_recognizer', rev: 2 }, output: 'text', input: { file: 'regions/2.jpg' },
            result: [{ text: 'A666EX190', conf: 0.05, glyph_conf: [0.9, 0.2, 0.9, 0.9, 0.9, 0.9, 0.9, 0.9, 0.9] }],
            logic: { name: 'lpr-vote', rev: 12, decision: 'not_a_vote:whole_unsure' } },
        ] } }));
    }
    return new Response('{}', { status: 404 });
  }));
  return asked;
}

test('a grid of frames, the hidden counted, and filters that ask again', async () => {
  const asked = stub();
  const t = useBoardsTranslations('en');
  const { findByText, container, getByLabelText } = render(<SampleGallery o={o} t={t} locale="en" />);
  expect(await findByText('A666EX190')).toBeTruthy();
  expect(await findByText(/7,548 older ones hidden until their camera's owner agrees/)).toBeTruthy();
  expect(container.querySelectorAll('img').length).toBe(2);
  expect(container.querySelector('img')!.getAttribute('src')).toBe('/api/v1/club/samples/s-aaaaaaaaaa/files/frame.jpg');
  fireEvent.change(getByLabelText('Model'), { target: { value: 'lpr_spotter' } });
  await waitFor(() => expect(asked.at(-1)).toBe('/api/v1/club/samples/gallery?model=lpr_spotter'));
});

test('a sample opens whole: its crops, the plate read and each glyph, and its address', async () => {
  stub();
  const t = useBoardsTranslations('en');
  const { findByLabelText, findByText, container } = render(<SampleGallery o={o} t={t} locale="en" />);
  fireEvent.click(await findByLabelText('Open sample s-aaaaaaaaaa'));
  expect(await findByText('lpr-vote: not_a_vote:whole_unsure')).toBeTruthy();
  expect(location.hash).toBe('#s-aaaaaaaaaa');
  const dialog = container.querySelector('[role="dialog"]')!;
  expect([...dialog.querySelectorAll('img')].map((i) => i.getAttribute('src'))).toEqual([
    '/api/v1/club/samples/s-aaaaaaaaaa/files/frame.jpg', '/api/v1/club/samples/s-aaaaaaaaaa/files/regions/1.jpg',
    '/api/v1/club/samples/s-aaaaaaaaaa/files/regions/2.jpg']);
  expect(dialog.querySelector('[aria-label="How sure of each glyph"]')!.children.length).toBe(9);
  fireEvent.keyDown(window, { key: 'Escape' });
  await waitFor(() => expect(container.querySelector('[role="dialog"]')).toBeNull());
  expect(location.hash).toBe('#samples');
});
