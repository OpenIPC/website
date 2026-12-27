/**
 * Every address the bundle claims (#160).
 *
 * Addresses only, and deliberately no component imports: this list is what the
 * seam is made of, and the things that need it are not all page renderers.
 * `src/lib/site.build.test.ts` reads it to check the built tree, and a vitest
 * run has no Astro plugin -- importing a `.astro` file here would break every
 * consumer that only wanted to know what URLs exist.
 *
 * `path` is the address without a locale prefix, exactly as the site has always
 * writes it -- including `/green_life`, which is the one marketing URL with an
 * underscore in it. It is not a typo and renaming it would break every inbound
 * link.
 *
 * Two kinds of address are absent on purpose:
 *
 *   * `/`, `/ru/` and `/zh/`, which are the home page and have file routes of
 *     their own -- ../pages/index.astro and ../pages/[locale]/index.astro --
 *     because a rest parameter cannot match an empty path. `/` was the last
 *     address the server rendered for a reader; it left in #165, when the language
 *     choice moved into the browser.
 *   * the ~33 redirects, the two `410 Gone` routes and the catch-all, which
 *     are cheap, tested, and reached by falling through the seam.
 */
import { VENDORS, fullName } from './hardware';
import { PARTS, fullName as sensorName, sensorPath } from './sensors';
import newsJson from '../data/news.json';
import { DEFAULT_AUTHOR } from './news';
import { BOARD_DESCRIPTION_TOKEN, BOARD_ID_TOKEN, BOARD_TITLE_TOKEN, boardPath } from './boards/shell';
import { CAMERA_HARDWARE_TOKEN, CAMERA_ID_TOKEN, cameraPath } from './wall-shell';
import type { Locale } from './i18n';
/**
 * The catalogue's own addresses (#162), derived from the same data the pages
 * render: recommended, one tab per vendor, and the full list. Written out here
 * rather than by hand so a vendor added to data/catalogue cannot be a page
 * nobody routed to.
 */
function hardwarePaths(): PagePath[] {
  return [
    { path: '/supported-hardware/featured', titleKey: 'cameras.socs.index.title' },
    { path: '/supported-hardware/full-list', titleKey: 'cameras.socs.index.title' },
    // Each vendor and each chip is titled and described by name. One title
    // for all 14 vendors and one for all 126 chips was what Yandex saw on
    // 2026-10-04: it folded unrelated chips into each other as duplicates
    // (gk7205v210 into gk7102ca, hi3516av100 into nt98566) and listed every
    // wizard in its results as "Installation Guide".
    ...VENDORS.map((vendor) => ({
      path: `/cameras/vendors/${vendor.urlname}`,
      titleKey: 'cameras.socs.index.vendor_page_title',
      descriptionKey: 'cameras.socs.index.vendor_meta_description',
      vars: { vendor: vendor.name },
    })),

    // One wizard per SoC (#164). 126 of them, and the address is the one
    // it always had: a link anyone has shared still opens the page it opened.
    ...VENDORS.flatMap((vendor) => vendor.socs.map((soc) => ({
      path: `/cameras/vendors/${vendor.urlname}/socs/${soc.urlname}`,
      titleKey: 'cameras.socs.soc.page_title',
      descriptionKey: 'cameras.socs.soc.meta_description',
      vars: { chip: fullName(vendor, soc) },
    }))),
  ];
}

/**
 * The posts' social cards, drawn by scripts/news-cards.mjs: one per post and
 * language it is written in. Only the names are read here; a post without a
 * card keeps /og-default.png.
 */
const NEWS_CARDS = new Set(
  Object.keys(import.meta.glob('../../public/og/news/*.png')).map((file) => file.slice(file.lastIndexOf('/') + 1)),
);

function newsCards(post: (typeof newsJson)[number]): Partial<Record<Locale, string>> | undefined {
  const locales = ['en', ...Object.keys((post as { i18n?: object }).i18n ?? {})] as Locale[];
  const cards = Object.fromEntries(
    locales.filter((locale) => NEWS_CARDS.has(`${post.slug}.${locale}.png`))
      .map((locale) => [locale, `/og/news/${post.slug}.${locale}.png`]),
  );
  // A language without a card of its own shows the English one, as a reader
  // of an untranslated post gets the English text (inPageLocale); with
  // neither, the page keeps the default.
  return Object.keys(cards).length ? cards : undefined;
}

/**
 * The news section (#212): the index and one page per post in data/news.
 * A post's title is its own rather than a catalogue key, and it has one per
 * language it is written in -- the tab, the description and the social card
 * have to follow the article, or a Russian page reads in Russian under an
 * English title. A language the post has no translation for falls back to
 * English, as the article does.
 */
/**
 * Whom each language's page credits, as NewsPost.astro does: a translation's
 * own author or, when it names none, DEFAULT_AUTHOR -- never the English
 * author. An untranslated language reads the English entry.
 */
function authors(post: (typeof newsJson)[number]): Partial<Record<Locale, string>> {
  const i18n = (post as { i18n?: Record<string, { author?: string }> }).i18n ?? {};
  return {
    en: (post as { author?: string }).author ?? DEFAULT_AUTHOR,
    ...Object.fromEntries(Object.entries(i18n).map(([locale, text]) => [locale, text.author ?? DEFAULT_AUTHOR])),
  };
}

function newsPaths(): PagePath[] {
  const byLocale = (post: (typeof newsJson)[number], field: 'title' | 'summary') => ({
    en: post[field],
    ...Object.fromEntries(
      Object.entries((post as { i18n?: Record<string, Record<string, string>> }).i18n ?? {})
        .map(([locale, text]) => [locale, text[field]]),
    ),
  });
  return [
    { path: '/news', titleKey: 'pages.news.title', descriptionKey: 'pages.news.lede' },
    ...newsJson.map((post) => ({
      path: `/news/${post.slug}`,
      titleKey: 'pages.news.title',
      title: byLocale(post, 'title'),
      description: byLocale(post, 'summary'),
      image: newsCards(post),
      article: { published: post.date, author: authors(post) },
    })),
  ];
}

/** A title or description that is written per language: the reader's, or English. */
export const inPageLocale = (
  value: string | Partial<Record<Locale, string>> | undefined,
  locale: Locale,
): string | undefined => (typeof value === 'string' || value === undefined ? value : value[locale] ?? value.en);

export interface PagePath {
  /** Locale-free address, leading slash, no trailing slash. */
  path: string;
  /** The catalogue key for <title>. */
  titleKey: string;
  /** The catalogue key for the meta description, when the page sets its own. */
  descriptionKey?: string;
  /**
   * A title that is not a catalogue key, used in place of titleKey's: a news
   * post's. A map gives it per language; read it with `inPageLocale`.
   */
  title?: string | Partial<Record<Locale, string>>;
  /** The same for the meta description. */
  description?: string | Partial<Record<Locale, string>>;
  /**
   * The social card, a path under public/ when the page has its own rather
   * than /og-default.png. A map gives it per language.
   */
  image?: string | Partial<Record<Locale, string>>;
  /**
   * The page is an article: a news post. Its social tags say so, with the
   * day it was published and, per language, its author.
   */
  article?: { published: string; author: Partial<Record<Locale, string>> };
  /** Values for the `{name}`s in the title and the description. */
  vars?: Record<string, string>;
  /** Keep it out of search results. The smoke page only. */
  noindex?: boolean;
  /** Served at addresses it cannot know, so it claims none. See Base.astro. */
  addressless?: boolean;
  /**
   * The address this file is served at when that is not where it was built:
   * a token the server replaces stands for what varies. The board page's
   * shell (./boards/shell.ts) and the wall camera's (./wall-shell.ts) only.
   */
  servedAt?: string;
}

/** The Open Wall's social card, drawn by scripts/og-image.mjs. No camera's frame is on it. */
const WALL_CARD = { en: '/og/open-wall.en.png', ru: '/og/open-wall.ru.png', zh: '/og/open-wall.zh.png' };

export const PAGE_PATHS: PagePath[] = [
  ...hardwarePaths(),
  ...newsPaths(),

  // The diagnostic. Not a marketing page and never indexed, but it is an
  // address the bundle claims and it belongs in the same list as the rest --
  // deploy/static.sh, check-bundle.sh and check-config.sh all assert on it.
  { path: '/_smoke', titleKey: 'site.default_meta_description', noindex: true },

  // The Open Wall's shell (#165). One file per locale, and nginx serves it for
  // every wall address -- the gallery, a page of it, a camera permalink, a
  // snapshot, its archive and its slideshow. It is here under a name of its
  // own because the addresses it answers carry ids that change
  // by the hour: `/snapshots/<id>` cannot be a file, and a bundle that claimed
  // `/snapshots` would shadow the route cameras POST to.
  //
  // noindex, and that is about the addresses it is served AT rather than about
  // this one. A snapshot lives two days; indexing 3,210 pages that die within
  // 48 hours is crawl budget spent on nothing, which #165 asks to stop. The
  // gallery is a different matter -- it is in the navbar and the footer and
  // should be found -- so it is a page of its own below, rendering the same
  // island at an address that carries a canonical and no robots directive.
  { path: '/_shell/wall', titleKey: 'title.openwall', image: WALL_CARD, noindex: true, addressless: true },
  // One camera's page, the shell the web role serves at every
  // /open-wall/camera/<token> with the camera's chip and sensor filled in
  // (./wall-shell.ts), so a shared link's preview says which camera it is.
  // It knows its address, so its og:url and language switcher are its own.
  {
    path: '/_shell/camera',
    titleKey: 'pages.wall_camera.title',
    descriptionKey: 'pages.wall_camera.meta_description',
    vars: { hardware: CAMERA_HARDWARE_TOKEN },
    image: WALL_CARD,
    noindex: true,
    servedAt: cameraPath(CAMERA_ID_TOKEN),
  },

  // The gallery. A real address rather than a shell, because it is the one
  // wall page worth indexing and a page needs a canonical of its own to be.
  { path: '/open-wall', titleKey: 'title.openwall', image: WALL_CARD },

  // Camera boards from real cameras, read at runtime from /api/v1/boards.
  { path: '/cameras/boards', titleKey: 'pages.boards.title', descriptionKey: 'pages.boards.lede' },
  // One board, the shell the web role serves at every /cameras/boards/<id>
  // with the board filled in (./boards/shell.ts). It claims the address it is
  // served at, so a board's canonical, hreflang set and og:url are its own.
  {
    path: '/_shell/board',
    titleKey: 'pages.boards.title',
    title: BOARD_TITLE_TOKEN,
    description: BOARD_DESCRIPTION_TOKEN,
    servedAt: boardPath(BOARD_ID_TOKEN),
  },
  // What the HK- codes Hikvision prints on its chips stand for (../data/hikvision-chips.ts).
  { path: '/cameras/hikvision-chips', titleKey: 'pages.hikvision_chips.title', descriptionKey: 'pages.hikvision_chips.lede' },
  // Image sensors side by side, and one page per sensor, from data/sensors.
  { path: '/cameras/sensors', titleKey: 'pages.sensors.title', descriptionKey: 'pages.sensors.lede' },
  ...PARTS.map((part) => ({
    path: sensorPath(part),
    titleKey: 'pages.sensors.sensor_title',
    descriptionKey: 'pages.sensors.sensor_description',
    vars: { sensor: sensorName(part) },
  })),
  // How a new board reaches the catalogue: ipctool or an agent, and a report's receipt (?id=).
  { path: '/cameras/report', titleKey: 'pages.report.title', descriptionKey: 'pages.report.lede' },
  // The OpenIPC Club: signing in, a member's own reports and stars (service/internal/club).
  { path: '/club', titleKey: 'pages.club.title', descriptionKey: 'pages.club.lede' },
  // The maintainers' review queue. The page is a shell: the queue is only
  // ever in the answer /api/v1/club/review gives a maintainer.
  { path: '/club/review', titleKey: 'pages.club_review.title', descriptionKey: 'pages.club_review.lede' },
  // The leaderboard: members who chose to be listed, by stars (service/internal/wallstars).
  { path: '/club/leaderboard', titleKey: 'pages.club_leaderboard.title', descriptionKey: 'pages.club_leaderboard.lede' },
  // The maintainers' triage of kernel crashes; a shell, as the review queue is.
  { path: '/club/crashes', titleKey: 'pages.club_crashes.title', descriptionKey: 'pages.club_crashes.lede' },
  // The maintainers' overview of the training data cameras send; a shell too,
  // and only ever counts (service/internal/samples Overview).
  { path: '/club/training', titleKey: 'pages.club_training.title', descriptionKey: 'pages.club_training.lede' },
  // Kernel crashes cameras recovered from, one row per bug (service/internal/crashes).
  { path: '/crashes', titleKey: 'pages.crashes.title', descriptionKey: 'pages.crashes.lede' },

  // Majestic's EULA names /brand and /partners, on every camera that ships it.
  { path: '/brand', titleKey: 'pages.brand.title', descriptionKey: 'pages.brand.hero_lede' },
  { path: '/business', titleKey: 'pages.business.title' },
  { path: '/community', titleKey: 'pages.community.title' },
  { path: '/digital-twins', titleKey: 'pages.digital_twins.title' },
  { path: '/donate', titleKey: 'pages.donate.title' },
  { path: '/ecosystem', titleKey: 'pages.ecosystem.title' },
  { path: '/edge-ai', titleKey: 'pages.edge_ai.title', descriptionKey: 'pages.edge_ai.meta_description' },
  // What every build puts on the chip, from the reports the CI pushes (builds/PUSH.md).
  { path: '/firmware-explorer', titleKey: 'pages.firmware_explorer.title', descriptionKey: 'pages.firmware_explorer.lede' },
  // Every Builder device against firmware, from the report Builder's CI pushes (drift/PUSH.md).
  { path: '/firmware-explorer/upstream', titleKey: 'pages.firmware_upstream.title', descriptionKey: 'pages.firmware_upstream.lede' },
  { path: '/get-started', titleKey: 'pages.get_started.title' },
  { path: '/green_life', titleKey: 'pages.green_life.title' },
  { path: '/isp-sensors', titleKey: 'pages.isp_sensors.title' },
  { path: '/low-latency', titleKey: 'pages.low_latency.title' },
  { path: '/majestic-endpoints', titleKey: 'pages.majestic_endpoints.title' },
  { path: '/our-team', titleKey: 'pages.our_team.title' },
  { path: '/partners', titleKey: 'pages.partners.title', descriptionKey: 'pages.partners.hero_lede' },
  { path: '/privacy', titleKey: 'pages.privacy.title' },
  { path: '/reverse-engineering', titleKey: 'pages.reverse_engineering.title' },
  { path: '/teleoperation', titleKey: 'pages.teleoperation.title' },
  { path: '/turnkey-hardware', titleKey: 'pages.turnkey_hardware.title' },
  { path: '/utilities', titleKey: 'pages.utilities.title' },
  { path: '/video-encoding', titleKey: 'pages.video_encoding.title' },
  { path: '/web-interface', titleKey: 'pages.web_interface.title' },

  // The web tools. Their addresses carry a directory that is not a page:
  // `/tools/` itself has no index.html and must not get one. check-bundle.sh
  // allows a directory that is not empty, and nginx's try_files misses it and
  // falls through to @fallback, which answers it with the 404 page.
  { path: '/tools/high-resolution-timer', titleKey: 'pages.high_resolution_timer.title' },
  {
    path: '/tools/qr-code-generator',
    titleKey: 'pages.qr_code_generator.title',
    descriptionKey: 'pages.qr_code_generator.meta_description',
    // Per language, because the card carries the tool's name (#442).
    image: { en: '/og/qr-code-generator.en.png', ru: '/og/qr-code-generator.ru.png', zh: '/og/qr-code-generator.zh.png' },
  },
];
