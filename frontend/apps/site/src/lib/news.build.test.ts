/**
 * The news section in the built bundle (#212): the feed is a file, every post
 * is a page in every language, and a post read under /ru/ links into /ru/.
 */
import { describe, expect, test } from 'vitest';
import { readdirSync, readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { LOCALES, pathFor } from './i18n';
import { DEFAULT_AUTHOR, inLocale, newsPath, POSTS } from './news';
import { atomXml, feedPath } from './news-feed';
import { SITE } from './sitemap';

/**
 * A title as the built page carries it. Astro escapes the five XML characters,
 * and this escaped only `&` until a title with an apostrophe in it arrived --
 * which rendered as `&#39;` and failed a test that was otherwise right.
 */
const escapeAttr = (s: string): string =>
  s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;').replace(/'/g, '&#39;');

/** pages.news.title per language, as the feed and the autodiscovery link use it. */
const NEWS_TITLE: Record<string, string> = { en: 'News', ru: 'Новости', zh: '新闻' };

const dist = join(dirname(fileURLToPath(import.meta.url)), '..', '..', 'dist');
const page = (path: string) => readFileSync(join(dist, path.slice(1), 'index.html'), 'utf8');

describe('news in the bundle', () => {
  test.each(LOCALES)('%s has a feed of its own', (locale) => {
    const path = feedPath(locale);
    expect(readFileSync(join(dist, path.slice(1)), 'utf8')).toBe(atomXml(POSTS, locale));
  });

  test.each(LOCALES)('the %s index lists every post in its own language', (locale) => {
    const html = page(pathFor(locale, '/news'));
    for (const post of POSTS) expect(html).toContain(`href="${pathFor(locale, newsPath(post))}"`);
    expect(html).toContain(`href="${feedPath(locale)}"`);
  });

  // The tab, the description and the article have to be the same language:
  // a Russian article under an English title is what the per-locale title
  // in page-paths.ts exists to prevent.
  test.each(LOCALES)('every post is a %s page titled in the language it is shown in', (locale) => {
    for (const post of POSTS) {
      const html = page(pathFor(locale, newsPath(post)));
      const text = inLocale(post, locale);
      expect(html).toContain(`<title>${escapeAttr(text.title)} - OpenIPC</title>`);
      // An untranslated post is English under a translated prefix, and says so.
      expect(html).toContain(text.lang === locale ? '<article>' : `<article lang="${text.lang}">`);
    }
  });

  test('a post read in Russian links to the Russian site', () => {
    const html = page(pathFor('ru', newsPath(POSTS.at(-1)!)));
    expect(html).toContain('href="/ru/cameras/boards"');
    expect(html).not.toContain('href="/cameras/boards"');
  });

  // In the reader's own language. This test asserted /news.atom on every
  // page, which is how the English feed came to be advertised under /ru/.
  test.each(LOCALES)('a %s page tells a feed reader where its own feed is', (locale) => {
    const html = page(pathFor(locale, '/donate'));
    expect(html).toContain(`type="application/atom+xml" title="OpenIPC — ${NEWS_TITLE[locale]}" href="${feedPath(locale)}"`);
  });

  test.each(LOCALES)('the %s feed is a feed of its own, not a copy under another name', (locale) => {
    const xml = atomXml(POSTS, locale);
    expect(xml).toContain(`<id>${SITE}${pathFor(locale, '/news')}</id>`);
    // An English entry under a translated root has to say it is English.
    for (const post of POSTS) {
      const text = inLocale(post, locale);
      if (text.lang !== locale) expect(xml).toContain(`<entry xml:lang="${text.lang}">`);
    }
  });

  test.each(LOCALES)('every %s post\'s "on this page" links land on a section of it', (locale) => {
    for (const post of POSTS) {
      const html = page(pathFor(locale, newsPath(post)));
      const ids = new Set([...html.matchAll(/ id="([^"]+)"/g)].map((m) => m[1]));
      const toc = [...html.matchAll(/<a href="#([^"]+)"/g)].map((m) => m[1]).filter((id) => id !== 'main');
      expect(toc.filter((id) => !ids.has(id)), `${locale} ${post.slug}`).toEqual([]);
    }
  });

  // A link to a post in a chat shows its own card (scripts/news-cards.mjs),
  // in the language the post is shown in, and says it is an article.
  // A post without a card yet is not a failure -- the weekly post must not be
  // held up by it -- but it is said, and it keeps the site's default card.
  test.each(LOCALES)('every %s post is an article with its own card', (locale) => {
    const cards = new Set(readdirSync(join(dist, 'og', 'news')));
    for (const post of POSTS) {
      const html = page(pathFor(locale, newsPath(post)));
      const text = inLocale(post, locale);
      const card = [`${post.slug}.${text.lang}.png`, `${post.slug}.en.png`].find((name) => cards.has(name));
      if (!card && locale === 'en') console.warn(`news: ${post.slug} has no card; run scripts/news-cards.mjs ${post.slug}`);
      const image = card ? `/og/news/${card}` : '/og-default.png';
      expect(html, `${locale} ${post.slug}`).toContain(`<meta property="og:image" content="${SITE}${image}">`);
      expect(html).toContain('<meta property="og:type" content="article">');
      expect(html).toContain(`<meta property="article:published_time" content="${post.date}">`);
      expect(html).toContain(`<meta property="article:author" content="${escapeAttr(text.author ?? DEFAULT_AUTHOR)}">`);
    }
  });

  test('every card is a post\'s, in a language it is written in', () => {
    const want = new Set(POSTS.flatMap((post) => [post.slug, ...Object.keys(post.i18n ?? {}).map((l) => `${post.slug}.${l}`)]
      .map((name) => (name.includes('.') ? `${name}.png` : `${name}.en.png`))));
    const cards = readdirSync(join(dist, 'og', 'news'));
    expect(cards.filter((card) => !want.has(card))).toEqual([]);
  });

  test('the rest of the site is not an article', () => {
    const html = page('/donate');
    expect(html).toContain('<meta property="og:type" content="website">');
    expect(html).not.toContain('article:published_time');
  });
});
