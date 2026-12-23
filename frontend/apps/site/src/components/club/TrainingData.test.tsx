// @vitest-environment jsdom
/**
 * /club/training: what a maintainer sees first -- the flags, the totals, the
 * cameras and builds, each model's make-up -- from the overview's counts, and
 * a member who is no maintainer told so rather than shown an empty page.
 */
import { afterEach, expect, test, vi } from 'vitest';
import { cleanup, render } from '@testing-library/preact';
import TrainingData, { bytes, flagText } from './TrainingData.tsx';
import { useBoardsTranslations } from '../../lib/boards-i18n';
import type { Overview } from '../../lib/samples';

afterEach(() => { cleanup(); vi.unstubAllGlobals(); });

const overview: Overview = {
  generated_at: '2026-12-23T12:00:00Z',
  storage: { readable: true, free_bytes: 11 * 2 ** 30, floor_bytes: 10 * 2 ** 30, sample_bytes: 1.5 * 2 ** 30, daily_bytes_7d: 130 * 2 ** 20 },
  totals: { samples: 20301, samples_24h: 1900, cameras: 2, revoked: 1, sending_24h: 2, members: 2, codes_issued_30d: 13, codes_used_30d: 2 },
  limits: { per_camera: 2500, bytes_per_camera: 500 * 2 ** 20, bytes_per_member: 2 * 2 ** 30 },
  daily: [
    { day: '2026-12-22', samples: 1989, bytes: 124 * 2 ** 20, models: { yolov8n: 900, lpr_spotter: 1089 } },
    { day: '2026-12-23', samples: 490, bytes: 22 * 2 ** 20, models: { yolov8n: 200 } },
  ],
  cameras: [
    { id: 'k-jideswg7', enrolled_at: '2026-12-07T20:53:18Z', revoked: false, samples: 13936, bytes: 1.1 * 2 ** 30, last_at: '2026-12-23T11:58:00Z',
      samples_24h: 1500, bytes_24h: 110 * 2 ** 20, share_7d: 0.72, soc: 'ssc378de', sensor: 'sc850sl', build: 'master+681bfa7 2026-12-21 17:39' },
    { id: 'k-10zggiio', enrolled_at: '2026-12-12T03:34:15Z', revoked: false, samples: 6360, bytes: 0.2 * 2 ** 30, last_at: '2026-12-21T08:00:00Z',
      samples_24h: 0, bytes_24h: 0, share_7d: 0.28, soc: 'gk7205v500', sensor: 'imx335', build: 'master+681bfa7 2026-12-21 17:40' },
  ],
  builds: [
    { build: 'master+8a1e9bf 2026-12-08 17:43', samples: 7548, cameras: 1, first: '2026-12-08T22:33:36Z', last: '2026-12-14T13:32:43Z', defect: 'no_input_box' },
  ],
  models: [{
    name: 'lpr_spotter', output: 'quads', revs: [2], samples: 9000, stages: 9000, results: 7000, empty: 2000,
    scores: [0, 0, 0, 10, 40, 80, 120, 60, 30, 5], labels: [{ key: 'plate', n: 7000 }], labels_all: 7000,
    sizes: [{ key: '<32', n: 10 }, { key: '32-63', n: 900 }, { key: '64-127', n: 5000 }, { key: '128-255', n: 1000 }, { key: '256+', n: 90 }],
    decisions: [{ key: 'lpr-pick:picked', n: 5000 }], decisions_all: 10000, day: 7000, night: 1000,
  }],
  triggers: [{ key: 'uncertain', n: 400 }, { key: 'child_empty', n: 90 }],
  light: [{ key: 'day', n: 5000 }, { key: 'night', n: 1200 }],
  answers: { since: '2026-12-22T17:40:19Z', enrol: {}, upload: { '201': 988, '429': 3 } },
  flags: [
    { level: 'critical', kind: 'headroom', value: 2 ** 30 },
    { level: 'warning', kind: 'camera_stalled', subject: 'k-10zggiio', value: 52 },
    { level: 'warning', kind: 'camera_dominates', subject: 'k-jideswg7', value: 0.72 },
    { level: 'info', kind: 'build_defect_no_input_box', subject: 'master+8a1e9bf 2026-12-08 17:43', value: 7548 },
  ],
};

function stub(status = 200) {
  vi.stubGlobal('fetch', vi.fn(async (url: string) => {
    if (url === '/api/v1/club/me') return new Response('{}', { status: 401 });
    if (url === '/api/v1/club/samples/overview') {
      return status === 200 ? new Response(JSON.stringify(overview)) : new Response(JSON.stringify({ error: 'no' }), { status });
    }
    return new Response('{}', { status: 404 });
  }));
}

test('what needs a hand comes first, worded, with the numbers in it', async () => {
  stub();
  const { findByText, getByText } = render(<TrainingData locale="en" />);
  expect(await findByText(/The samples' disk is 1\.0 GB above the free-space floor/)).toBeTruthy();
  expect(getByText(/Camera k-10zggiio has sent nothing for 52 hours/)).toBeTruthy();
  expect(getByText(/Camera k-jideswg7 sent 72% of the last week's samples/)).toBeTruthy();
  expect(getByText(/7548 samples from build master\+8a1e9bf/)).toBeTruthy();
});

test('the cameras, builds and models are shown from the counts, and nothing else', async () => {
  stub();
  const { findByText, getAllByText, getByText, container } = render(<TrainingData locale="en" />);
  await findByText('Needs a hand');
  expect(getAllByText('k-jideswg7').length).toBeGreaterThan(0);
  expect(getByText('ssc378de · sc850sl')).toBeTruthy();
  expect(getByText('stalled')).toBeTruthy();
  expect(getByText('plate looks without input.box')).toBeTruthy();
  expect(getByText('lpr_spotter', { selector: 'h3 button' })).toBeTruthy();
  expect(getByText('22%')).toBeTruthy(); // found nothing in 2000 of 9000 stages
  // A decision's share is of every decision, not of the ones listed.
  expect(getByText('5,000 · 50%')).toBeTruthy();
  expect(getByText(/Nothing here is published/)).toBeTruthy();
  // The overview is counts: the pictures are on the Samples tab.
  expect(container.querySelector('img')).toBeNull();
  expect(getByText('Samples', { selector: '[role="tab"]' })).toBeTruthy();
});

test('a disk that could not be read is unknown, not full', async () => {
  vi.stubGlobal('fetch', vi.fn(async (url: string) => {
    if (url === '/api/v1/club/samples/overview') {
      return new Response(JSON.stringify({ ...overview, storage: { ...overview.storage, readable: false, free_bytes: 0 },
        flags: [{ level: 'critical', kind: 'disk_unreadable' }] }));
    }
    return new Response('{}', { status: 401 });
  }));
  const { findAllByText, queryByText } = render(<TrainingData locale="en" />);
  // The flag, and the headroom tile in place of a number.
  expect((await findAllByText(/could not be read/)).length).toBe(2);
  expect(queryByText(/-10\.0 GB/)).toBeNull();
});

test('a member who is no maintainer is told so', async () => {
  stub(403);
  const { findByText } = render(<TrainingData locale="en" />);
  expect(await findByText(/for OpenIPC's maintainers/)).toBeTruthy();
});

test('every flag the service can raise has words in every language', () => {
  const kinds = ['headroom', 'refused_full', 'refused_quota', 'refused_malformed', 'enrol_refused', 'camera_stalled', 'camera_never_sent',
    'camera_near_quota', 'camera_dominates', 'build_defect_no_input_box', 'model_mostly_empty', 'model_few_night', 'model_few_day',
    'disk_unreadable'];
  for (const locale of ['en', 'ru', 'zh'] as const) {
    const t = useBoardsTranslations(locale);
    for (const kind of kinds) {
      const s = flagText({ level: 'info', kind, subject: 'k-x', value: 3 }, t);
      expect(s, `${locale} ${kind}`).not.toContain(kind);
      expect(s, `${locale} ${kind}`).not.toMatch(/\{(subject|value)\}/);
    }
  }
  expect(bytes(1536)).toBe('1.5 KB');
});
