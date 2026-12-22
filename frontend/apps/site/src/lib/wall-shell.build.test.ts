/**
 * The wall camera's shell as built (./wall-shell.ts). service/internal/wall/page.go
 * replaces its tokens; this holds the bundle's side of that contract,
 * page_test.go the service's.
 */
import { describe, expect, test } from 'vitest';
import { existsSync, readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { LOCALES, pathFor, translate } from './i18n';
import { CAMERA_HARDWARE_TOKEN, CAMERA_ID_TOKEN, cameraPath } from './wall-shell';

const dist = join(dirname(fileURLToPath(import.meta.url)), '..', '..', 'dist');
const read = (path: string) => readFileSync(join(dist, path, 'index.html'), 'utf8');

describe("a wall camera's page", () => {
  test('leaves the camera to the web role, in every language', () => {
    for (const locale of LOCALES) {
      const html = read(pathFor(locale, '/_shell/camera'));
      const title = `${CAMERA_HARDWARE_TOKEN} · ${translate(locale, 'title.openwall')} - OpenIPC`;
      expect(html, locale).toContain(`<title>${title}</title>`);
      expect(html, locale).toContain(`<meta property="og:title" content="${title}">`);
      expect(html, locale).toContain(`<meta property="og:description" content="${translate(locale, 'pages.wall_camera.meta_description')}">`);
      expect(html, locale).toContain(`<meta property="og:url" content="https://openipc.org${pathFor(locale, cameraPath(CAMERA_ID_TOKEN))}">`);
      expect(html, locale).toContain('content="noindex, nofollow"');
      expect(html, locale).toMatch(/component-url="[^"]*Wall[^"]*"/);
      // The language switcher keeps the reader on the camera.
      for (const other of LOCALES) expect(html, `${locale} -> ${other}`).toContain(`href="${pathFor(other, cameraPath(CAMERA_ID_TOKEN))}"`);
      expect(html, locale).not.toContain('/_shell/');
    }
  });

  test("shows the wall's card, as the gallery and the wall's shell do", () => {
    for (const locale of LOCALES) {
      const card = `/og/open-wall.${locale}.png`;
      expect(existsSync(join(dist, card)), card).toBe(true);
      for (const path of ['/_shell/camera', '/_shell/wall', '/open-wall']) {
        expect(read(pathFor(locale, path)), `${locale} ${path}`).toContain(`<meta property="og:image" content="https://openipc.org${card}">`);
      }
    }
  });

  test('puts no token in the shell nginx serves as it is', () => {
    for (const locale of LOCALES) {
      const html = read(pathFor(locale, '/_shell/wall'));
      expect(html).not.toContain(CAMERA_HARDWARE_TOKEN);
      expect(html).not.toContain(CAMERA_ID_TOKEN);
    }
  });
});
