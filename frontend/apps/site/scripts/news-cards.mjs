/**
 * Draw each news post's social card: the image a link to the post shows in
 * Telegram, on social sites and in chats (og:image).
 *
 *   node scripts/news-cards.mjs [slug ...]     (default: every post)
 *
 * One 1200x630 PNG per post and language it is written in, at
 * public/og/news/<slug>.<locale>.png. The card carries the post's date, its
 * title and its sections (the `##` headings, without the closing catch-all
 * such as "Also"), so a reader sees what the week brought before opening it.
 * A post without sections gets its summary instead. A language the post is
 * not translated into uses the English card, as the page uses the English
 * text; ../src/lib/page-paths.ts finds the cards by their file names, and a
 * post without one keeps /og-default.png.
 *
 * The cards are committed: run this with a new post (after `npm run export`,
 * which it reads src/data/news.json from), or after changing a post's title
 * or headings. Like scripts/og-image.mjs, the card is laid out in HTML in the
 * site's IBM Plex from public/fonts (Chinese falls back to the system's Noto
 * Sans CJK) and photographed with a headless Chromium -- `CHROMIUM` names it,
 * or `chromium` on the PATH.
 */
import { execFileSync } from 'node:child_process';
import { mkdtempSync, readFileSync, writeFileSync, mkdirSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { unified } from 'unified';
import remarkParse from 'remark-parse';
import remarkGfm from 'remark-gfm';

const here = dirname(fileURLToPath(import.meta.url));
const site = resolve(here, '..');
const outDir = join(site, 'public/og/news');

/** The closing "everything else" section, which says nothing on a card. */
const CATCH_ALL = new Set(['Also', 'Ещё', 'По мелочи', '其他', '另外']);

/** At most this many lines of sections; more are cut to MAX - 1 and "…and N more". */
const MAX = 8;

/** How each language writes the date; the card's words are pages.news.* in data/locales. */
const DATE_LOCALE = { en: 'en-GB', ru: 'ru-RU', zh: 'zh-CN' };

/** The card's words in a language, from the export of data/locales (`npm run export`). */
function words(locale) {
  const catalogue = (l) => JSON.parse(readFileSync(join(site, `src/i18n/${l}.json`), 'utf8')).pages.news;
  const en = catalogue('en');
  const own = locale === 'en' ? en : catalogue(locale);
  const pick = (key) => own[key] ?? en[key];
  return { news: pick('title'), more: (n) => pick('card_more').replace('{n}', String(n)), date: DATE_LOCALE[locale] };
}

const escape = (s) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');

/** A Markdown node's text as the article shows it, without its markup. */
const textOf = (node) => ('value' in node && node.type !== 'html' ? node.value : (node.children ?? []).map(textOf).join(''));

/**
 * The level-two headings of a post's Markdown, as the article renders them
 * (../src/lib/news.ts parses the same way): any form of heading, outside code
 * blocks, as plain text.
 */
export function sections(body) {
  const out = [];
  const walk = (node) => {
    if (node.type === 'heading' && node.depth === 2) out.push(textOf(node).trim());
    else (node.children ?? []).forEach(walk);
  };
  walk(unified().use(remarkParse).use(remarkGfm).parse(body));
  if (out.length && CATCH_ALL.has(out.at(-1))) out.pop();
  return out;
}

const fontFaces = [400, 600, 700].map((weight) => ['latin', 'cyrillic'].map((subset) => `
  @font-face { font-family: 'IBM Plex Sans'; font-weight: ${weight};
    src: url('${pathToFileURL(join(site, `public/fonts/ibm-plex-sans-${subset}-${weight}-normal.woff2`)).href}') format('woff2'); }`).join('')).join('');
const logo = readFileSync(join(site, 'src/assets/openipc-logo-white.svg'), 'utf8');

function page(locale, date, { title, summary, body }) {
  const t = words(locale);
  const when = new Date(`${date}T00:00:00Z`).toLocaleDateString(t.date, { day: 'numeric', month: 'long', year: 'numeric', timeZone: 'UTC' });
  const all = sections(body);
  const shown = all.length <= MAX ? all : all.slice(0, MAX - 1);
  const items = shown.map((s) => `<li>${escape(s)}</li>`).join('')
    + (shown.length < all.length ? `<li class="more">${escape(t.more(all.length - shown.length))}</li>` : '');
  return `<!doctype html><html lang="${locale}"><head><meta charset="utf-8"><style>
    ${fontFaces}
    html, body { margin: 0; }
    body {
      width: 1200px; height: 630px; box-sizing: border-box; overflow: hidden;
      display: flex; flex-direction: column; padding: 36px 56px 30px;
      background-color: #0f1422;
      background-image: radial-gradient(rgba(255,255,255,0.09) 1.2px, transparent 1.2px);
      background-size: 24px 24px; background-position: 12px 12px;
      color: #fff; font-family: 'IBM Plex Sans', 'Noto Sans CJK SC', sans-serif;
    }
    .top { display: flex; align-items: center; gap: 20px; font-size: 24px; color: #8a93a6; }
    .top svg { width: 174px; height: 48px; display: block; }
    .top .sep { color: #4b5468; }
    h1 { margin: 22px 0 0; font-size: 34px; line-height: 1.15; font-weight: 700; letter-spacing: -0.01em;
      display: -webkit-box; -webkit-box-orient: vertical; -webkit-line-clamp: 2; overflow: hidden; }
    ul { margin: 20px 0 0; padding: 0; list-style: none; font-size: 28px; line-height: 1.5; color: #c9d1e0; }
    li { padding-left: 28px; position: relative; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
    li::before { content: ''; position: absolute; left: 0; top: .62em; width: 10px; height: 10px; border-radius: 50%; background: #3b82f6; }
    li.more { color: #8a93a6; }
    li.more::before { background: #4b5468; }
    p { margin: 20px 0 0; font-size: 28px; line-height: 1.45; color: #c9d1e0;
      display: -webkit-box; -webkit-box-orient: vertical; -webkit-line-clamp: 8; overflow: hidden; }
    .url { margin-top: auto; align-self: flex-end; font-size: 22px; color: #8a93a6; }
  </style></head><body>
    <div class="top">${logo}<span class="sep">·</span><span>${t.news}</span><span class="sep">·</span><span>${when}</span></div>
    <h1>${escape(title)}</h1>
    ${all.length ? `<ul>${items}</ul>` : `<p>${escape(summary)}</p>`}
    <div class="url">openipc.org/news</div>
  </body></html>`;
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const posts = JSON.parse(readFileSync(join(site, 'src/data/news.json'), 'utf8'));
  const wanted = process.argv.slice(2);
  const unknown = wanted.filter((slug) => !posts.some((p) => p.slug === slug));
  if (unknown.length) throw new Error(`no such post: ${unknown.join(', ')}`);
  const chromium = process.env.CHROMIUM ?? 'chromium';
  const work = mkdtempSync(join(tmpdir(), 'news-cards-'));
  mkdirSync(outDir, { recursive: true });
  try {
    for (const post of posts) {
      if (wanted.length && !wanted.includes(post.slug)) continue;
      for (const [locale, text] of [['en', post], ...Object.entries(post.i18n ?? {})]) {
        const html = join(work, `${post.slug}.${locale}.html`);
        writeFileSync(html, page(locale, post.date, text));
        const out = join(outDir, `${post.slug}.${locale}.png`);
        execFileSync(chromium, [
          '--headless', '--no-sandbox', '--disable-gpu', '--hide-scrollbars', '--force-device-scale-factor=1',
          '--window-size=1200,630', '--default-background-color=0f1422ff',
          `--screenshot=${out}`, pathToFileURL(html).href,
        ], { stdio: 'ignore' });
        console.log(`wrote ${out}`);
      }
    }
  } finally {
    rmSync(work, { recursive: true, force: true });
  }
}
