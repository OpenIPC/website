/**
 * The Samples tab of /club/training: a dataset viewer for what cameras sent.
 *
 *   - a sidebar of filters, each value with how many samples it would leave
 *     (GET /api/v1/club/samples/facets), several values at once, a score
 *     range, results the logic dropped, and near-duplicates folded;
 *   - a grid that loads as it scrolls: a plate look shows the crop the
 *     reader read and its read, anything else the frame with what was found
 *     on it; night pictures are brightened to be seen;
 *   - a pane beside the grid with one sample whole: the frame, zoomed to a
 *     result when it is picked, each stage shown or hidden, each crop a
 *     model ran on, and how sure the reader was of each glyph.
 *
 * Keys: arrows move in the grid, Enter opens, j/k or arrows step through
 * the open ones, Escape closes. The address keeps the filter and the open
 * sample (#samples?model=lpr_spotter&open=s-...), so a view is a link.
 *
 * Shown are the samples received since samples were shown to maintainers
 * (service/internal/samples ShowFrom) and those of cameras whose owners said
 * so; the rest are counted, not shown.
 */
import { useCallback, useEffect, useMemo, useRef, useState } from 'preact/hooks';
import type { BoardsT } from '../../lib/boards-i18n';
import type { Locale } from '../../lib/i18n';
import {
  COLLAPSE, FACETS, fetchFacets, fetchGallery, fetchSample, filterParams, parseFilter, sampleFile, type Count, type Facet, type GalleryBox,
  type Collapse, type GalleryFacets, type GalleryFilter, type GalleryItem, type GallerySample, type SampleStage,
} from '../../lib/samples';

const KEPT = '#16a34a';
const DROPPED = '#f59e0b';
const ENHANCE_KEY = 'openipc.training.enhance';
/** Night pictures from an IR camera are mostly black: brightened, they can be looked at. */
const NIGHT_FILTER = 'brightness(1.6) contrast(1.1)';

// --- The address ----------------------------------------------------------

/** The filter and the open sample the address names: #samples?...&open=s-..., or #s-... alone. */
export function readHash(hash: string): { filter: GalleryFilter; open: string | null } {
  const h = hash.replace(/^#/, '');
  if (/^s-[0-9a-z]{10}$/.test(h)) return { filter: parseFilter(new URLSearchParams()), open: h };
  const q = new URLSearchParams(h.startsWith('samples?') ? h.slice('samples?'.length) : '');
  const open = q.get('open');
  return { filter: parseFilter(q), open: open && /^s-[0-9a-z]{10}$/.test(open) ? open : null };
}

export function writeHash(filter: GalleryFilter, open: string | null): string {
  const q = filterParams({ ...filter, before: undefined });
  // Folded by the minute is what an address without collapse means.
  if (!filter.collapse) q.set('collapse', '0');
  else if (filter.collapse === 'minute') q.delete('collapse');
  if (open) q.set('open', open);
  const s = q.toString();
  return `#samples${s ? `?${s}` : ''}`;
}

// --- Pictures --------------------------------------------------------------

const area = (b: GalleryBox) => (b.box ? b.box[2] * b.box[3] : 0);

/** A box over nearly the whole picture says "the whole frame", and drawn it only hides it. */
const wholeFrame = (b: GalleryBox, w: number, h: number) => w > 0 && h > 0 && area(b) >= 0.85 * w * h;

function boundsOf(b: GalleryBox): [number, number, number, number] | null {
  if (b.box) return [b.box[0], b.box[1], b.box[2], b.box[3]];
  if (b.quad) {
    const xs = [b.quad[0], b.quad[2], b.quad[4], b.quad[6]];
    const ys = [b.quad[1], b.quad[3], b.quad[5], b.quad[7]];
    const x = Math.min(...xs);
    const y = Math.min(...ys);
    return [x, y, Math.max(...xs) - x, Math.max(...ys) - y];
  }
  return null;
}

/**
 * A picture and what was found on it, in the picture's own pixels, as one
 * SVG: zooming is moving its viewBox, so the marks stay on what they mark.
 */
function Viewer({ src, w, h, marks, zoom, night, enhance, labels = true, thick, onPick, alt }: {
  src: string; w: number; h: number; marks: GalleryBox[]; zoom?: [number, number, number, number] | null; night?: boolean;
  enhance?: boolean; labels?: boolean; thick?: number; onPick?: (i: number) => void; alt: string;
}) {
  const [failed, setFailed] = useState(false);
  if (!w || !h) return null;
  let vb: [number, number, number, number] = [0, 0, w, h];
  if (zoom) {
    // The picked result with room around it, in the picture's proportions.
    const [x, y, bw, bh] = zoom;
    const pad = 0.6;
    let zw = Math.max(bw * (1 + pad * 2), w / 8);
    let zh = Math.max(bh * (1 + pad * 2), h / 8);
    if (zw / zh > w / h) zh = zw * (h / w);
    else zw = zh * (w / h);
    const cx = x + bw / 2;
    const cy = y + bh / 2;
    vb = [Math.min(Math.max(cx - zw / 2, 0), Math.max(w - zw, 0)), Math.min(Math.max(cy - zh / 2, 0), Math.max(h - zh, 0)), Math.min(zw, w), Math.min(zh, h)];
  }
  const unit = vb[2] / 100;
  const stroke = unit * 0.45;
  const font = unit * 2.6;
  if (failed) {
    return <div class="grid place-items-center rounded-md bg-surface-alt text-[12px] text-body-secondary" style={{ aspectRatio: `${w} / ${h}` }}>{alt}</div>;
  }
  return (
    <svg class="block w-full rounded-md bg-[#0b1220]" viewBox={vb.join(' ')} style={{ aspectRatio: `${w} / ${h}` }} role="img" aria-label={alt}>
      <image href={src} x="0" y="0" width={w} height={h} preserveAspectRatio="none"
        style={night && enhance ? { filter: NIGHT_FILTER } : undefined} onError={() => setFailed(true)} />
      {marks.map((b, i) => {
        const kept = b.kept !== false;
        const color = kept ? KEPT : DROPPED;
        const sw = stroke * (thick === i ? 2.2 : 1);
        const dash = kept ? undefined : `${sw * 3} ${sw * 2}`;
        const bb = boundsOf(b);
        if (!bb) return null;
        const tag = [b.label, b.score !== undefined ? b.score.toFixed(2) : ''].filter(Boolean).join(' ');
        const shape = b.box
          ? <rect x={b.box[0]} y={b.box[1]} width={b.box[2]} height={b.box[3]} fill="transparent" stroke={color} stroke-width={sw} stroke-dasharray={dash} />
          : <polygon points={`${b.quad![0]},${b.quad![1]} ${b.quad![2]},${b.quad![3]} ${b.quad![4]},${b.quad![5]} ${b.quad![6]},${b.quad![7]}`}
            fill="transparent" stroke={color} stroke-width={sw} stroke-dasharray={dash} />;
        const ty = bb[1] - font * 1.3 < vb[1] ? bb[1] + bb[3] : bb[1] - font * 1.3;
        return (
          <g key={i} class={onPick ? 'cursor-pointer' : undefined} onClick={onPick ? (e) => { e.stopPropagation(); onPick(i); } : undefined}>
            {shape}
            {labels && tag && (
              <>
                <rect x={bb[0]} y={ty} width={tag.length * font * 0.62 + font * 0.6} height={font * 1.3} fill={color} />
                <text x={bb[0] + font * 0.3} y={ty + font} font-size={font} fill="#0b1220" font-family="ui-monospace, monospace">{tag}</text>
              </>
            )}
          </g>
        );
      })}
    </svg>
  );
}

/**
 * A picture whose size is only known once it loads: a crop. One whose picked
 * mark is a speck in it opens zoomed to that mark; any mark zooms to itself.
 */
function Crop(props: {
  src: string; marks: GalleryBox[]; thick?: number; alt: string; night?: boolean; enhance?: boolean; small?: boolean; zoomable?: boolean;
  t?: BoardsT;
}) {
  const [size, setSize] = useState<[number, number] | null>(null);
  const [zoom, setZoom] = useState<number | null>(null);
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    setSize(null);
    setZoom(null);
    setFailed(false);
    const im = new Image();
    im.onerror = () => setFailed(true);
    im.onload = () => {
      const w = im.naturalWidth;
      const h = im.naturalHeight;
      setSize([w, h]);
      const m = props.thick !== undefined ? props.marks[props.thick] : undefined;
      const b = m && boundsOf(m);
      if (props.zoomable && b && b[2] * b[3] < 0.04 * w * h) setZoom(props.thick!);
    };
    im.src = props.src;
  }, [props.src]);
  if (failed) {
    return <div class="grid h-24 place-items-center rounded-md bg-surface-alt px-2 text-center text-[12px] text-body-secondary">{props.alt}</div>;
  }
  if (!size) return <div class="h-24 animate-pulse rounded-md bg-surface-alt" />;
  const z = zoom !== null ? props.marks[zoom] : undefined;
  // A plate crop is a few dozen pixels: shown large and unsmoothed, it can be read.
  return (
    <div class={`grid gap-1 ${props.small ? '' : 'max-w-[36rem]'}`} style={size[0] < 200 ? { imageRendering: 'pixelated' } : undefined}>
      <Viewer {...props} w={size[0]} h={size[1]} zoom={z ? boundsOf(z) : null}
        onPick={props.zoomable ? (i) => setZoom(zoom === i ? null : i) : undefined} />
      {props.zoomable && props.t && (
        <span class="text-[12px] text-body-secondary">
          {z
            ? <button type="button" class="cursor-pointer bg-transparent p-0 text-brand-blue underline" onClick={() => setZoom(null)}>{props.t('training.g_fit')}</button>
            : props.marks.length > 0 && props.t('training.g_zoom_hint')}
        </span>
      )}
    </div>
  );
}

function marksOf(st: SampleStage): GalleryBox[] {
  const out: GalleryBox[] = [];
  for (const r of st.result ?? []) {
    const quad = Array.isArray(r.quad) ? ((r.quad as Array<number | number[]>).flat() as number[]) : undefined;
    if (Array.isArray(r.box) && r.box.length === 4) out.push({ box: r.box, label: r.label, score: r.score, kept: r.kept });
    else if (quad && quad.length === 8) out.push({ quad, label: r.label, score: r.score ?? r.conf, kept: r.kept });
  }
  return out;
}

const confTone = (c?: number) => (c === undefined ? 'text-body-secondary' : c < 0.5 ? 'text-[#b45309]' : c < 0.8 ? 'text-[#a16207]' : 'text-[#15803d]');
const short = (decision?: string) => (decision ? decision.slice(decision.indexOf(':') + 1) : '');

function when(locale: Locale, iso: string): { abs: string; rel: string } {
  const d = new Date(iso);
  const s = Math.round((d.getTime() - Date.now()) / 1000);
  const rtf = new Intl.RelativeTimeFormat(locale, { numeric: 'auto' });
  const a = Math.abs(s);
  const rel = a < 3600 ? rtf.format(Math.round(s / 60), 'minute') : a < 86400 ? rtf.format(Math.round(s / 3600), 'hour') : rtf.format(Math.round(s / 86400), 'day');
  return { abs: new Intl.DateTimeFormat(locale, { dateStyle: 'medium', timeStyle: 'short' }).format(d), rel };
}

// --- The viewer --------------------------------------------------------------

export default function SampleGallery({ t, locale }: { t: BoardsT; locale: Locale }) {
  const start = readHash(typeof location === 'undefined' ? '' : location.hash);
  const [filter, setFilterState] = useState<GalleryFilter>(start.filter);
  const [open, setOpenState] = useState<string | null>(start.open);
  const [items, setItems] = useState<GalleryItem[]>([]);
  const [page, setPage] = useState<{ next?: string; shown: number; hidden: number; collapsed: number } | null>(null);
  const [facets, setFacets] = useState<GalleryFacets | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState(false);
  const [selected, setSelected] = useState(-1);
  const [sidebar, setSidebar] = useState(false);
  const [enhance, setEnhanceState] = useState(() => {
    try { return localStorage.getItem(ENHANCE_KEY) !== '0'; } catch { return true; }
  });
  const seq = useRef(0);
  const grid = useRef<HTMLUListElement>(null);
  const sentinel = useRef<HTMLDivElement>(null);
  const pendingNext = useRef(false);

  const setEnhance = (on: boolean) => {
    setEnhanceState(on);
    try { localStorage.setItem(ENHANCE_KEY, on ? '1' : '0'); } catch { /* private mode */ }
  };
  // Each thing a maintainer does is a step Back undoes: a filter changed, a
  // sample opened. Stepping from one open sample to the next replaces the
  // step, so Back closes the pane instead of walking back through every
  // sample seen; closing one this page opened goes Back to before it. A
  // sample came to by a link has nothing of this page's before it, so
  // closing that one stays: `opened` says which entry is which, and a step
  // keeps what the entry it replaces said.
  const opened = () => !!(history.state as { opened?: boolean } | null)?.opened;
  const push = (f: GalleryFilter, o: string | null) => history.pushState({ training: 'samples', opened: !!o }, '', writeHash(f, o));
  const replace = (f: GalleryFilter, o: string | null, mark: boolean) =>
    history.replaceState({ training: 'samples', opened: mark }, '', writeHash(f, o));
  const setFilter = (f: GalleryFilter) => {
    setFilterState(f);
    setOpenState(null);
    push(f, null);
  };
  const setOpen = (id: string | null) => {
    pendingNext.current = false;
    if (id && open) replace(filter, id, opened());
    else if (id) push(filter, id);
    else if (opened()) {
      // Opened here: Back is the close, and the address follows it (popstate).
      history.back();
      return;
    } else replace(filter, null, false);
    setOpenState(id);
  };

  // Back, Forward, or a link followed under an open page: the address wins.
  useEffect(() => {
    const follow = () => {
      if (!/^#(samples|s-)/.test(location.hash)) return;
      const h = readHash(location.hash);
      pendingNext.current = false;
      setFilterState(h.filter);
      setOpenState(h.open);
    };
    addEventListener('popstate', follow);
    addEventListener('hashchange', follow);
    return () => { removeEventListener('popstate', follow); removeEventListener('hashchange', follow); };
  }, []);

  const load = useCallback((f: GalleryFilter, more?: string) => {
    const n = ++seq.current;
    setLoading(true);
    setError(false);
    fetchGallery({ ...f, before: more })
      .then((p) => {
        if (n !== seq.current) return;
        setItems((prev) => (more ? [...prev, ...p.items] : p.items));
        setPage({ next: p.next, shown: p.shown, hidden: p.hidden, collapsed: p.collapsed });
        if (!more) setSelected(-1);
      })
      .catch(() => {
        if (n !== seq.current) return;
        setError(true);
        pendingNext.current = false;
      })
      .finally(() => { if (n === seq.current) setLoading(false); });
  }, []);
  const key = filterParams(filter).toString();
  useEffect(() => {
    pendingNext.current = false;
    load(filter);
    let live = true;
    fetchFacets(filter).then((fc) => { if (live) setFacets(fc); }).catch(() => {});
    return () => { live = false; };
  }, [key]);

  // More as the end of the grid comes near.
  const more = () => {
    if (loading || !page?.next) return false;
    load(filter, page.next);
    return true;
  };
  useEffect(() => {
    const el = sentinel.current;
    if (!el || typeof IntersectionObserver === 'undefined') return;
    const io = new IntersectionObserver((e) => { if (e[0].isIntersecting) more(); }, { rootMargin: '800px' });
    io.observe(el);
    return () => io.disconnect();
  });

  const index = open ? items.findIndex((i) => i.id === open) : -1;
  const step = (d: number) => {
    const i = index + d;
    if (i >= 0 && i < items.length) {
      setOpen(items[i].id);
      setSelected(i);
    } else if (d > 0 && more()) {
      pendingNext.current = true;
    }
  };
  // The next page arrived for a step past the end of the loaded ones.
  useEffect(() => {
    if (pendingNext.current && index >= 0 && index < items.length - 1) {
      pendingNext.current = false;
      setOpen(items[index + 1].id);
      setSelected(index + 1);
    }
  }, [items.length]);

  // Keys, when nothing is being typed into.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const tag = (e.target as HTMLElement | null)?.tagName;
      if (tag === 'INPUT' || tag === 'SELECT' || tag === 'TEXTAREA' || e.metaKey || e.ctrlKey || e.altKey) return;
      // Enter and Space on a focused button or link are that button's.
      if ((e.key === 'Enter' || e.key === ' ') && (tag === 'BUTTON' || tag === 'A')) return;
      if (open) {
        if (e.key === 'Escape') setOpen(null);
        else if (e.key === 'ArrowRight' || e.key === 'j') step(1);
        else if (e.key === 'ArrowLeft' || e.key === 'k') step(-1);
        else return;
        e.preventDefault();
        return;
      }
      if (!items.length) return;
      const cols = grid.current ? getComputedStyle(grid.current).gridTemplateColumns.split(' ').length : 1;
      const at = selected < 0 ? 0 : selected;
      let next = at;
      if (e.key === 'ArrowRight') next = at + 1;
      else if (e.key === 'ArrowLeft') next = at - 1;
      else if (e.key === 'ArrowDown') next = at + cols;
      else if (e.key === 'ArrowUp') next = at - cols;
      else if (e.key === 'Enter' && selected >= 0) { setOpen(items[selected].id); e.preventDefault(); return; } else return;
      e.preventDefault();
      // With nothing picked yet, the first move picks the first sample.
      next = selected < 0 ? 0 : Math.max(0, Math.min(items.length - 1, next));
      setSelected(next);
      grid.current?.children[next]?.scrollIntoView?.({ block: 'nearest' });
      if (next >= items.length - cols) more();
    };
    addEventListener('keydown', onKey);
    return () => removeEventListener('keydown', onKey);
  });

  const toggle = (k: Facet, v: string) => {
    const cur = filter[k] ?? [];
    const next = cur.includes(v) ? cur.filter((x) => x !== v) : [...cur, v];
    setFilter({ ...filter, [k]: next.length ? next : undefined });
  };
  const active = FACETS.flatMap((k) => (filter[k] ?? []).map((v) => ({ k, v })));
  const anyFilter = active.length > 0 || filter.dropped || filter.score_min !== undefined || filter.score_max !== undefined;
  const valueName = (k: Facet, v: string) =>
    k === 'why' ? t(`training.why_${v}`, { fallback: v }) : k === 'light' ? t(`training.light_${v}`, { fallback: v }) : v;

  const sidebarBody = (
    <div class="grid content-start gap-5">
      <div class="grid gap-2 text-[13px]">
        <label class="grid gap-1">
          {t('training.g_collapse')}
          <select class="site-form-select text-[13px]" value={filter.collapse ?? ''}
            onChange={(e) => setFilter({ ...filter, collapse: ((e.currentTarget as HTMLSelectElement).value || undefined) as Collapse | undefined })}>
            <option value="">{t('training.g_collapse_off')}</option>
            {COLLAPSE.map((u) => <option key={u} value={u}>{t(`training.g_collapse_${u}`)}</option>)}
          </select>
        </label>
        <label class="flex items-center gap-2"><input type="checkbox" checked={!!filter.dropped} onChange={(e) => setFilter({ ...filter, dropped: e.currentTarget.checked || undefined })} />{t('training.g_dropped_only')}</label>
        <label class="flex items-center gap-2"><input type="checkbox" checked={enhance} onChange={(e) => setEnhance(e.currentTarget.checked)} />{t('training.g_enhance')}</label>
      </div>
      <Score filter={filter} t={t} onChange={setFilter} />
      {FACETS.map((k) => (
        <FacetList key={k} title={t(`training.g_${k}`)} values={facets?.[k] ?? []} picked={filter[k] ?? []}
          name={(v) => valueName(k, v)} onToggle={(v) => toggle(k, v)} t={t} mono={k !== 'why' && k !== 'light'} />
      ))}
    </div>
  );

  return (
    <div class="grid min-w-0 gap-4 lg:grid-cols-[15rem_minmax(0,1fr)]">
      <aside class="hidden min-w-0 lg:block" aria-label={t('training.g_filters')}>
        <div class="sticky top-20 max-h-[calc(100vh-6rem)] overflow-y-auto pe-2">{sidebarBody}</div>
      </aside>
      <div class={`grid min-w-0 content-start gap-3 ${open ? 'xl:pe-[40rem]' : ''}`}>
        <div class="flex flex-wrap items-center gap-2">
          <span class="lg:hidden">
            <button type="button" class="site-btn site-btn-outline-secondary site-btn-sm" onClick={() => setSidebar(true)}>{t('training.g_filters')}</button>
          </span>
          {page && (
            <span class="text-[13px] text-body-secondary" role="status">
              {t('training.g_count', { shown: (page.shown - page.collapsed).toLocaleString(locale) })}
              {page.collapsed > 0 && ` · ${t('training.g_folded', { n: page.collapsed.toLocaleString(locale) })}`}
              {page.hidden > 0 && ` · ${t('training.g_hidden', { hidden: page.hidden.toLocaleString(locale) })}`}
            </span>
          )}
          {active.map(({ k, v }) => (
            <button key={`${k}:${v}`} type="button" onClick={() => toggle(k, v)}
              class="flex cursor-pointer items-center gap-1 rounded-full border border-hairline bg-transparent px-2.5 py-0.5 text-[12px] hover:border-brand-blue">
              <span class="text-body-secondary">{t(`training.g_${k}`)}:</span> <span class="font-mono">{valueName(k, v)}</span> <span aria-hidden="true">×</span>
            </button>
          ))}
          {anyFilter && (
            <button type="button" class="cursor-pointer bg-transparent p-0 text-[12px] text-brand-blue underline"
              onClick={() => setFilter({ collapse: filter.collapse })}>{t('training.g_clear')}</button>
          )}
          <span class="ms-auto hidden text-[12px] text-body-secondary md:inline">{t('training.g_keys')}</span>
        </div>
        {error && <p class="m-0 text-[#9a5b00]" role="alert">{t('club.load_failed')}</p>}
        {!loading && page && items.length === 0 && <p class="m-0 text-body-secondary">{t('training.g_empty')}</p>}
        <ul ref={grid} class="m-0 grid list-none grid-cols-[repeat(auto-fill,minmax(16rem,1fr))] gap-3 p-0">
          {items.map((it, i) => (
            <li key={it.id}>
              <Card it={it} t={t} locale={locale} enhance={enhance} selected={selected === i || open === it.id}
                onOpen={() => { setSelected(i); setOpen(it.id); }} />
            </li>
          ))}
        </ul>
        <div ref={sentinel} />
        {loading && <div class="h-24 animate-pulse rounded-xl bg-surface-alt" aria-busy="true" />}
        {!loading && page?.next && (
          <button type="button" class="site-btn site-btn-outline-secondary w-fit justify-self-center" onClick={more}>{t('training.g_more')}</button>
        )}
      </div>
      {sidebar && (
        <div class="fixed inset-0 z-[1050] bg-[#0b1220]/50 lg:hidden" onClick={() => setSidebar(false)}>
          <div class="h-full w-[20rem] max-w-[85vw] overflow-y-auto bg-white p-4 shadow-xl" onClick={(e) => e.stopPropagation()}>
            <div class="mb-3 flex items-center">
              <span class="font-semibold">{t('training.g_filters')}</span>
              <button type="button" class="ms-auto cursor-pointer bg-transparent text-[18px]" onClick={() => setSidebar(false)} aria-label={t('training.g_close')}>✕</button>
            </div>
            {sidebarBody}
          </div>
        </div>
      )}
      {open && (
        <Detail id={open} t={t} locale={locale} enhance={enhance} onClose={() => setOpen(null)}
          onPrev={index > 0 ? () => step(-1) : undefined} onNext={index >= 0 && (index < items.length - 1 || page?.next) ? () => step(1) : undefined} />
      )}
    </div>
  );
}

function FacetList({ title, values, picked, name, onToggle, t, mono }: {
  title: string; values: Count[]; picked: string[]; name: (v: string) => string; onToggle: (v: string) => void; t: BoardsT; mono: boolean;
}) {
  const [all, setAll] = useState(false);
  // A picked value stays listed though nothing is left under the others.
  const list = [...values, ...picked.filter((p) => !values.some((v) => v.key === p)).map((key) => ({ key, n: 0 }))];
  if (list.length === 0) return null;
  const shown = all ? list : list.slice(0, 8);
  return (
    <section class="grid gap-1">
      <h3 class="m-0 text-[12px] font-semibold tracking-[.06em] text-body-secondary uppercase">{title}</h3>
      {shown.map((c) => (
        <label key={c.key} class="flex min-w-0 cursor-pointer items-center gap-2 rounded px-1 py-0.5 text-[13px] hover:bg-surface-alt">
          <input type="checkbox" checked={picked.includes(c.key)} onChange={() => onToggle(c.key)} />
          <span class={`min-w-0 flex-1 truncate ${mono ? 'font-mono text-[12px]' : ''}`} title={name(c.key)}>{name(c.key)}</span>
          <span class="text-[12px] text-body-secondary tabular-nums">{c.n.toLocaleString()}</span>
        </label>
      ))}
      {list.length > 8 && (
        <button type="button" class="w-fit cursor-pointer bg-transparent p-0 text-[12px] text-brand-blue underline" onClick={() => setAll(!all)}>
          {all ? t('training.g_show_less') : t('training.g_show_all', { n: list.length })}
        </button>
      )}
    </section>
  );
}

function Score({ filter, t, onChange }: { filter: GalleryFilter; t: BoardsT; onChange: (f: GalleryFilter) => void }) {
  const lo = filter.score_min ?? 0;
  const hi = filter.score_max ?? 1;
  const set = (a: number, b: number) => onChange({ ...filter, score_min: a > 0 ? a : undefined, score_max: b < 1 ? b : undefined });
  return (
    <section class="grid gap-1">
      <h3 class="m-0 text-[12px] font-semibold tracking-[.06em] text-body-secondary uppercase">{t('training.g_score')}</h3>
      <div class="flex items-center gap-2 text-[13px] tabular-nums">
        <input type="range" min="0" max="1" step="0.05" value={lo} aria-label={t('training.g_score_min')} class="w-full"
          onChange={(e) => set(Math.min(Number(e.currentTarget.value), hi), hi)} />
        <span class="w-9 text-right">{lo.toFixed(2)}</span>
      </div>
      <div class="flex items-center gap-2 text-[13px] tabular-nums">
        <input type="range" min="0" max="1" step="0.05" value={hi} aria-label={t('training.g_score_max')} class="w-full"
          onChange={(e) => set(lo, Math.max(Number(e.currentTarget.value), lo))} />
        <span class="w-9 text-right">{hi.toFixed(2)}</span>
      </div>
    </section>
  );
}

function Card({ it, t, locale, enhance, selected, onOpen }: {
  it: GalleryItem; t: BoardsT; locale: Locale; enhance: boolean; selected: boolean; onOpen: () => void;
}) {
  const night = it.light === 'night';
  const whole = it.boxes.filter((b) => wholeFrame(b, it.frame_w, it.frame_h));
  const drawn = it.boxes.filter((b) => !wholeFrame(b, it.frame_w, it.frame_h));
  const chips = [...it.boxes].sort((a, b) => (b.score ?? 0) - (a.score ?? 0)).slice(0, 4);
  const time = when(locale, it.received_at);
  const plate = !!(it.text && it.crop);
  return (
    <button type="button" onClick={onOpen} aria-label={t('training.g_open', { id: it.id })}
      class={`grid w-full cursor-pointer gap-2 rounded-lg border bg-transparent p-2 text-left ${selected ? 'border-brand-blue ring-2 ring-brand-blue/40' : 'border-hairline hover:border-brand-blue'}`}>
      {plate ? (
        <div class="grid grid-cols-[minmax(0,3fr)_minmax(0,2fr)] items-center gap-2">
          <Crop src={sampleFile(it.id, it.crop!)} marks={[]} alt={t('training.g_crop')} night={night} enhance={enhance} small />
          {it.frame && <Viewer src={sampleFile(it.id, 'frame.jpg')} w={it.frame_w} h={it.frame_h} marks={drawn} labels={false} night={night} enhance={enhance} alt={t('training.g_frame')} />}
        </div>
      ) : it.frame ? (
        <Viewer src={sampleFile(it.id, 'frame.jpg')} w={it.frame_w} h={it.frame_h} marks={drawn} labels={false} night={night} enhance={enhance} alt={t('training.g_frame')} />
      ) : (
        <div class="grid aspect-video place-items-center rounded-md bg-surface-alt text-[12px] text-body-secondary">{t('training.g_no_frame')}</div>
      )}
      {plate && (
        <div class="flex items-baseline gap-2 font-mono">
          <span class="text-[18px] font-semibold tracking-[.06em]">{it.text}</span>
          <span class={`text-[13px] ${confTone(it.text_conf)}`}>{it.text_conf?.toFixed(2)}</span>
        </div>
      )}
      {!plate && chips.length > 0 && (
        <div class="flex flex-wrap gap-1 font-mono text-[11px]">
          {chips.map((b, i) => (
            <span key={i} class={`rounded px-1.5 py-0.5 ${b.kept === false ? 'bg-[#fef3c7] text-[#92400e]' : 'bg-[#dcfce7] text-[#166534]'}`}>
              {b.label ?? '?'} {b.score?.toFixed(2)}{whole.includes(b) ? ` · ${t('training.g_whole_frame')}` : ''}
            </span>
          ))}
        </div>
      )}
      <div class="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[12px]">
        <span class="rounded-full bg-surface-alt px-2 py-0.5 font-semibold">{t(`training.why_${it.why}`, { fallback: it.why })}</span>
        {it.decision && <span class="truncate font-mono text-body-secondary" title={it.decision}>{short(it.decision)}</span>}
        {it.top_score !== undefined && !plate && <span class="font-mono text-body-secondary">{it.top_score.toFixed(2)}</span>}
      </div>
      <div class="flex items-center gap-2 text-[11px] text-body-secondary">
        <span class="font-mono">{it.camera}</span>
        <span>{t(`training.light_${it.light}`, { fallback: it.light })}</span>
        <span class="ms-auto" title={time.abs}>{time.rel}</span>
      </div>
    </button>
  );
}

function Detail({ id, t, locale, enhance, onClose, onPrev, onNext }: {
  id: string; t: BoardsT; locale: Locale; enhance: boolean; onClose: () => void; onPrev?: () => void; onNext?: () => void;
}) {
  const [s, setS] = useState<GallerySample | null>(null);
  const [failed, setFailed] = useState<number | null>(null);
  const [zoom, setZoom] = useState<{ stage: string; i: number } | null>(null);
  const [hidden, setHidden] = useState<Set<string>>(new Set());
  const [showDropped, setShowDropped] = useState(true);
  useEffect(() => {
    let live = true;
    setS(null);
    setFailed(null);
    setZoom(null);
    fetchSample(id).then((r) => { if (live) setS(r); }).catch((e) => { if (live) setFailed(e?.status ?? 500); });
    return () => { live = false; };
  }, [id]);

  const stages = s?.doc.stages ?? [];
  const onFrame = stages.filter((st) => !st.input?.file && !st.parent);
  const frameMarks = useMemo(() => {
    const out: Array<GalleryBox & { stage: string; i: number }> = [];
    for (const st of onFrame) {
      if (hidden.has(st.id)) continue;
      marksOf(st).forEach((m, i) => { if (showDropped || m.kept !== false) out.push({ ...m, stage: st.id, i }); });
    }
    return out;
  }, [s, hidden, showDropped]);
  const zoomed = zoom ? frameMarks.find((m) => m.stage === zoom.stage && m.i === zoom.i) : undefined;
  const night = s?.light === 'night';
  const time = s ? when(locale, s.received_at) : null;

  return (
    <>
      <div class="fixed inset-0 z-[1049] bg-[#0b1220]/40 xl:hidden" onClick={onClose} />
      <aside class="fixed inset-y-0 right-0 z-[1050] grid w-full max-w-[40rem] grid-rows-[auto_1fr] border-l border-hairline bg-white shadow-2xl"
        role="dialog" aria-label={id}>
        <header class="flex flex-wrap items-center gap-2 border-b border-hairline px-4 py-2.5">
          <span class="font-mono text-[14px] font-semibold">{id}</span>
          <span class="ms-auto flex gap-1">
            <button type="button" class="site-btn site-btn-outline-secondary site-btn-sm" disabled={!onPrev} onClick={onPrev} aria-label={t('training.g_prev')} title="k">←</button>
            <button type="button" class="site-btn site-btn-outline-secondary site-btn-sm" disabled={!onNext} onClick={onNext} aria-label={t('training.g_next')} title="j">→</button>
            <button type="button" class="site-btn site-btn-outline-secondary site-btn-sm" onClick={onClose} aria-label={t('training.g_close')} title="Esc">✕</button>
          </span>
          {s && time && (
            <div class="flex w-full flex-wrap gap-x-3 gap-y-0.5 text-[12px] text-body-secondary">
              <span class="font-mono">{s.camera}</span>
              <span title={time.rel}>{time.abs}</span>
              <span>{t(`training.why_${s.why}`, { fallback: s.why })}{s.doc.trigger.stage ? ` · ${s.doc.trigger.stage}` : ''}</span>
              <span>{t(`training.light_${s.light}`, { fallback: s.light })}</span>
              {s.build && <span class="font-mono">{s.build}</span>}
            </div>
          )}
        </header>
        <div class="min-h-0 overflow-y-auto p-4">
          {failed && <p class="m-0 text-[#9a5b00]" role="alert">{failed === 403 ? t('training.g_not_shown') : t('club.load_failed')}</p>}
          {!s && !failed && <div class="h-72 animate-pulse rounded-xl bg-surface-alt" aria-busy="true" />}
          {s && (
            <div class="grid min-w-0 gap-4">
              {s.files.includes('frame.jpg') && s.doc.frame ? (
                <div class="grid gap-2">
                  <Viewer src={sampleFile(id, 'frame.jpg')} w={s.doc.frame.w} h={s.doc.frame.h} marks={frameMarks} night={night} enhance={enhance}
                    zoom={zoomed ? boundsOf(zoomed) : null} alt={t('training.g_frame')}
                    onPick={(i) => setZoom({ stage: frameMarks[i].stage, i: frameMarks[i].i })} />
                  <div class="flex flex-wrap items-center gap-2 text-[12px]">
                    {onFrame.map((st) => (
                      <label key={st.id} class="flex items-center gap-1">
                        <input type="checkbox" checked={!hidden.has(st.id)} onChange={() => {
                          const h = new Set(hidden);
                          if (h.has(st.id)) h.delete(st.id);
                          else h.add(st.id);
                          setHidden(h);
                        }} />
                        <span class="font-mono">{st.model.name}</span>
                      </label>
                    ))}
                    <label class="flex items-center gap-1"><input type="checkbox" checked={showDropped} onChange={(e) => setShowDropped(e.currentTarget.checked)} />{t('training.g_dropped')}</label>
                    {zoomed && <button type="button" class="site-btn site-btn-outline-secondary site-btn-sm" onClick={() => setZoom(null)}>{t('training.g_fit')}</button>}
                    {!zoomed && frameMarks.length > 0 && <span class="text-body-secondary">{t('training.g_zoom_hint')}</span>}
                  </div>
                </div>
              ) : <p class="m-0 text-body-secondary">{t('training.g_no_frame')}</p>}
              <ol class="m-0 grid min-w-0 list-none gap-3 p-0">
                {stages.map((st) => (
                  <Stage key={st.id} st={st} id={id} t={t} trigger={s.doc.trigger.stage === st.id} night={night} enhance={enhance}
                    zoomed={zoom?.stage === st.id ? zoom.i : undefined}
                    onPick={!st.input?.file && !st.parent ? (i) => setZoom({ stage: st.id, i }) : undefined} />
                ))}
              </ol>
            </div>
          )}
        </div>
      </aside>
    </>
  );
}

function Stage({ st, id, t, trigger, night, enhance, zoomed, onPick }: {
  st: SampleStage; id: string; t: BoardsT; trigger: boolean; night: boolean; enhance: boolean; zoomed?: number; onPick?: (i: number) => void;
}) {
  const marks = marksOf(st);
  const picked = marks.findIndex((m) => m.kept === true);
  const texts = (st.result ?? []).filter((r) => typeof r.text === 'string');
  const classes = st.output === 'classes' ? st.result ?? [] : [];
  return (
    <li class={`grid min-w-0 gap-2 rounded-lg border p-3 ${trigger ? 'border-brand-blue' : 'border-hairline'}`}>
      <div class="flex flex-wrap items-baseline gap-x-2 gap-y-0.5 text-[13px]">
        <span class="font-mono font-semibold">{st.id}</span>
        <span class="font-mono">{st.model.name}</span>
        <span class="text-body-secondary">{st.output} · rev {st.model.rev}</span>
        {st.parent && <span class="text-body-secondary">{t('training.g_on', { stage: st.parent.stage, item: st.parent.item })}</span>}
        {trigger && <span class="rounded-full bg-brand-blue/10 px-2 text-[11px] font-semibold text-brand-blue">{t('training.g_trigger')}</span>}
        {st.logic && <span class="ms-auto font-mono text-[12px] text-body-secondary">{st.logic.name}: {st.logic.decision}</span>}
      </div>
      {texts.map((r, i) => (
        <div key={i} class="grid gap-1.5">
          <div class="font-mono text-[24px] font-semibold tracking-[.08em]">
            {r.text || '—'} <span class={`text-[14px] font-normal tracking-normal ${confTone(r.conf)}`}>{r.conf !== undefined ? r.conf.toFixed(2) : ''}</span>
          </div>
          {r.glyph_conf && r.glyph_conf.length > 0 && (
            <div class="flex items-end gap-[3px]" aria-label={t('training.g_glyphs')}>
              {r.glyph_conf.map((g, j) => (
                <div key={j} class="grid w-6 justify-items-center gap-0.5" title={`${(r.text ?? '')[j] ?? ''} ${g.toFixed(2)}`}>
                  <div class="flex h-8 w-3 flex-col justify-end overflow-hidden rounded-sm bg-surface-alt">
                    <div style={{ height: `${Math.max(0, Math.min(1, g)) * 100}%`, background: g < 0.5 ? DROPPED : KEPT }} />
                  </div>
                  <span class="font-mono text-[11px]">{(r.text ?? '')[j] ?? ''}</span>
                </div>
              ))}
            </div>
          )}
        </div>
      ))}
      {st.input?.file && (st.output === 'text'
        ? <div class="max-w-[22rem]"><Crop src={sampleFile(id, st.input.file)} marks={marks} alt={st.input.file} night={night} enhance={enhance} small /></div>
        : <Crop src={sampleFile(id, st.input.file)} marks={marks} thick={picked >= 0 ? picked : undefined} alt={st.input.file}
          night={night} enhance={enhance} zoomable t={t} />)}

      {!st.input?.file && marks.length > 0 && (
        <ul class="m-0 grid list-none gap-0.5 p-0 font-mono text-[12px]">
          {(st.result ?? []).slice(0, 20).map((r, i) => (
            <li key={i}>
              <button type="button" disabled={!onPick} onClick={() => onPick?.(i)}
                class={`w-full cursor-pointer rounded bg-transparent px-1 text-left hover:bg-surface-alt ${zoomed === i ? 'bg-surface-alt font-semibold' : ''} ${r.kept === false ? 'text-body-secondary' : ''}`}>
                <span class="me-1 inline-block size-2 rounded-sm align-middle" style={{ background: r.kept === false ? DROPPED : KEPT }} />
                {r.label ?? '—'} {r.score !== undefined ? r.score.toFixed(2) : ''} {r.box ? `[${r.box.map((v) => Math.round(v)).join(', ')}]` : ''}
                {r.kept === false ? ` · ${t('training.g_dropped')}` : ''}
              </button>
            </li>
          ))}
        </ul>
      )}
      {st.result?.length === 0 && <div class="text-[12px] text-body-secondary">{t('training.g_found_nothing')}</div>}
      {classes.map((r, i) => <div key={i} class="font-mono text-[13px]">{r.label} {r.score !== undefined ? r.score.toFixed(2) : ''}</div>)}
      {st.output === 'mask' && (st.result ?? []).slice(0, 20).map((r, i) => (
        <div key={i} class="min-w-0 font-mono text-[12px]">
          {r.label ?? t('training.g_mask')} {r.score !== undefined ? r.score.toFixed(2) : ''}
          <span class="ms-2 break-all text-body-secondary" title={r.mask}>
            {(r.mask ?? '').length > 120 ? `${(r.mask ?? '').slice(0, 120)}… (${(r.mask ?? '').length})` : r.mask}
          </span>
        </div>
      ))}
    </li>
  );
}
