/** The recommended list's rule (scripts/export-data.mjs): a featured chip has an NPU and says what a buyer compares it by. */
import { expect, test } from 'vitest';
import { mkdtempSync, mkdirSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { catalogue } from '../../scripts/export-data.mjs';

function exported(fields: string) {
  const root = mkdtempSync(join(tmpdir(), 'catalogue-'));
  mkdirSync(join(root, 'data', 'catalogue'), { recursive: true });
  writeFileSync(join(root, 'data', 'catalogue', 'v.yml'),
    `name: V\nurlname: v\nsocs:\n- {model: X, urlname: x, status: done, ${fields}}\n`);
  return () => catalogue(root);
}

test.each([
  ['npu_tops', 'featured: true, ram_mb: 128, object_detection: yes'],
  ['ram_mb', 'featured: true, npu_tops: 1, object_detection: "yes"'],
  ['object_detection', 'featured: true, ram_mb: 128, npu_tops: 1, object_detection: not_yet'],
])('a featured chip without a proper %s is refused', (key, fields) => {
  expect(exported(fields)).toThrow(new RegExp(key));
});

test('one with them all, or one not featured, is taken', () => {
  expect(exported('featured: true, ram_mb: 128, npu_tops: 1, object_detection: untested')).not.toThrow();
  expect(exported('featured: false')).not.toThrow();
});
