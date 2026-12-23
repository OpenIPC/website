/**
 * The Samples tab of /club/training: the pictures cameras sent, newest
 * first, each with what its models found drawn on it, filtered by model,
 * label, trigger, light, camera and build -- and one opened whole: the
 * frame, every crop a model ran on, each stage's results, the plate read and
 * how sure the reader was of each glyph.
 *
 * Shown are the samples received since samples were shown to maintainers
 * (service/internal/samples ShowFrom) and those of cameras whose owners said
 * so; the rest are counted, not shown.
 *
 * /club/training/#s-<id> opens that sample: the link a maintainer shares.
 */
import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import type { BoardsT } from '../../lib/boards-i18n';
import type { Locale } from '../../lib/i18n';
import {
  fetchGallery, fetchSample, sampleFile, type GalleryBox, type GalleryFilter, type GalleryItem, type GallerySample, type Overview,
  type SampleStage,
} from '../../lib/samples';

const FILTERS: Array<keyof GalleryFilter> = ['model', 'label', 'why', 'light', 'camera', 'build'];

/** Kept by the logic after the model: solid; dropped: dashed and dimmer. */
function Marks({ boxes, w, h, labels = true }: { boxes: GalleryBox[]; w: number; h: number; labels?: boolean }) {
  if (!w || !h) return null;
  const stroke = Math.max(w, h) / 320;
  const font = Math.max(w, h) / 42;
  return (
    <svg class="pointer-events-none absolute inset-0 h-full w-full" viewBox={`0 0 ${w} ${h}`} preserveAspectRatio="none" aria-hidden="true">
      {boxes.map((b, i) => {
        const kept = b.kept !== false;
        const color = kept ? '#22c55e' : '#f59e0b';
        const dash = kept ? undefined : `${stroke * 3} ${stroke * 2}`;
        let x = 0;
        let y = 0;
        let shape;
        if (b.box) {
          [x, y] = b.box;
          shape = <rect x={b.box[0]} y={b.box[1]} width={b.box[2]} height={b.box[3]} fill="none" stroke={color} stroke-width={stroke} stroke-dasharray={dash} />;
        } else if (b.quad) {
          const q = b.quad;
          x = Math.min(q[0], q[2], q[4], q[6]);
          y = Math.min(q[1], q[3], q[5], q[7]);
          shape = <polygon points={`${q[0]},${q[1]} ${q[2]},${q[3]} ${q[4]},${q[5]} ${q[6]},${q[7]}`} fill="none" stroke={color} stroke-width={stroke} stroke-dasharray={dash} />;
        } else {
          return null;
        }
        const tag = [b.label, b.score !== undefined ? b.score.toFixed(2) : ''].filter(Boolean).join(' ');
        return (
          <g key={i}>
            {shape}
            {labels && tag && (
              <>
                <rect x={x} y={Math.max(0, y - font * 1.25)} width={tag.length * font * 0.62 + font * 0.5} height={font * 1.25} fill={color} opacity={0.9} />
                <text x={x + font * 0.25} y={Math.max(0, y - font * 1.25) + font * 0.95} font-size={font} fill="#0b1220" font-family="ui-monospace, monospace">{tag}</text>
              </>
            )}
          </g>
        );
      })}
    </svg>
  );
}

/** A picture with marks over it, in the picture's own pixels. */
function Picture({ src, w, h, boxes, alt, labels }: { src: string; w?: number; h?: number; boxes: GalleryBox[]; alt: string; labels?: boolean }) {
  const [size, setSize] = useState<{ w: number; h: number } | null>(w && h ? { w, h } : null);
  return (
    <div class="relative w-full overflow-hidden rounded-md bg-[#0b1220]" style={size ? { aspectRatio: `${size.w} / ${size.h}` } : undefined}>
      <img src={src} alt={alt} loading="lazy" decoding="async" class="block h-full w-full object-fill"
        onLoad={(e) => { if (!size) { const im = e.currentTarget; setSize({ w: im.naturalWidth, h: im.naturalHeight }); } }} />
      {size && <Marks boxes={boxes} w={size.w} h={size.h} labels={labels} />}
    </div>
  );
}

function marksOf(st: SampleStage): GalleryBox[] {
  const out: GalleryBox[] = [];
  for (const r of st.result ?? []) {
    let quad: number[] | undefined;
    if (Array.isArray(r.quad)) quad = (r.quad as Array<number | number[]>).flat() as number[];
    if (Array.isArray(r.box) && r.box.length === 4) out.push({ box: r.box, label: r.label, score: r.score, kept: r.kept });
    else if (quad && quad.length === 8) out.push({ quad, label: r.label, score: r.score ?? r.conf, kept: r.kept });
  }
  return out;
}

function ago(locale: Locale, iso: string): string {
  const s = Math.round((Date.parse(iso) - Date.now()) / 1000);
  const rtf = new Intl.RelativeTimeFormat(locale, { numeric: 'auto' });
  const a = Math.abs(s);
  if (a < 3600) return rtf.format(Math.round(s / 60), 'minute');
  if (a < 86400) return rtf.format(Math.round(s / 3600), 'hour');
  return rtf.format(Math.round(s / 86400), 'day');
}

export default function SampleGallery({ o, t, locale }: { o: Overview; t: BoardsT; locale: Locale }) {
  const [filter, setFilter] = useState<GalleryFilter>({});
  const [items, setItems] = useState<GalleryItem[]>([]);
  const [page, setPage] = useState<{ next?: string; shown: number; hidden: number } | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState(false);
  const [open, setOpen] = useState<string | null>(null);
  const seq = useRef(0);

  const load = (f: GalleryFilter, more?: string) => {
    const n = ++seq.current;
    setLoading(true);
    setError(false);
    fetchGallery({ ...f, before: more })
      .then((p) => {
        if (n !== seq.current) return;
        setItems((prev) => (more ? [...prev, ...p.items] : p.items));
        setPage({ next: p.next, shown: p.shown, hidden: p.hidden });
      })
      .catch(() => { if (n === seq.current) setError(true); })
      .finally(() => { if (n === seq.current) setLoading(false); });
  };
  useEffect(() => { load(filter); }, [filter]);

  // The sample the address names.
  useEffect(() => {
    const follow = () => {
      const h = location.hash.slice(1);
      setOpen(/^s-[0-9a-z]{10}$/.test(h) ? h : null);
    };
    follow();
    addEventListener('hashchange', follow);
    return () => removeEventListener('hashchange', follow);
  }, []);
  const show = (id: string | null) => {
    setOpen(id);
    history.replaceState(null, '', id ? `#${id}` : '#samples');
  };

  const options = useMemo(() => {
    const labels = new Set<string>();
    for (const m of o.models) if (!filter.model || m.name === filter.model) for (const l of m.labels) if (l.key !== '(none)') labels.add(l.key);
    return {
      model: o.models.map((m) => m.name),
      label: [...labels].sort(),
      why: o.triggers.map((c) => c.key),
      light: ['day', 'night'],
      camera: o.cameras.filter((c) => c.samples > 0).map((c) => c.id),
      build: o.builds.map((b) => b.build).filter(Boolean),
    } as Record<keyof GalleryFilter, string[]>;
  }, [o, filter.model]);

  const set = (k: keyof GalleryFilter, v: string) => setFilter((f) => {
    const next = { ...f, [k]: v || undefined };
    if (k === 'model') next.label = undefined;
    return next;
  });
  const index = open ? items.findIndex((i) => i.id === open) : -1;

  return (
    <div class="grid min-w-0 gap-4">
      <div class="flex flex-wrap items-end gap-2" role="search">
        {FILTERS.map((k) => (
          <label key={k} class="grid gap-1 text-[12px] text-body-secondary">
            {t(`training.g_${k}`)}
            <select class="site-form-select min-w-[9rem] text-[14px]" value={filter[k] ?? ''}
              onChange={(e) => set(k, (e.currentTarget as HTMLSelectElement).value)}>
              <option value="">{t('training.g_any')}</option>
              {options[k].map((v) => <option key={v} value={v}>{k === 'why' ? t(`training.why_${v}`, { fallback: v }) : k === 'light' ? t(`training.light_${v}`, { fallback: v }) : v}</option>)}
            </select>
          </label>
        ))}
        {FILTERS.some((k) => filter[k]) && (
          <button type="button" class="site-btn site-btn-outline-secondary site-btn-sm" onClick={() => setFilter({})}>{t('training.g_clear')}</button>
        )}
      </div>
      {page && (
        <p class="m-0 text-[13px] text-body-secondary" role="status">
          {t('training.g_count', { shown: page.shown.toLocaleString() })}
          {page.hidden > 0 && ` · ${t('training.g_hidden', { hidden: page.hidden.toLocaleString() })}`}
        </p>
      )}
      {error && <p class="m-0 text-[#9a5b00]" role="alert">{t('club.load_failed')}</p>}
      {!loading && page && items.length === 0 && <p class="m-0 text-body-secondary">{t('training.g_empty')}</p>}
      <ul class="m-0 grid list-none grid-cols-[repeat(auto-fill,minmax(15rem,1fr))] gap-3 p-0">
        {items.map((it) => (
          <li key={it.id}>
            <button type="button" class="grid w-full cursor-pointer gap-1.5 rounded-lg border border-hairline bg-transparent p-1.5 text-left hover:border-brand-blue focus-visible:border-brand-blue"
              onClick={() => show(it.id)} aria-label={t('training.g_open', { id: it.id })}>
              {it.frame
                ? <Picture src={sampleFile(it.id, 'frame.jpg')} w={it.frame_w} h={it.frame_h} boxes={it.boxes} alt="" labels={false} />
                : <div class="grid aspect-video place-items-center rounded-md bg-surface-alt text-[12px] text-body-secondary">{t('training.g_no_frame')}</div>}
              <span class="flex flex-wrap items-center gap-1.5 px-0.5 text-[12px]">
                <span class="rounded-full bg-surface-alt px-2 py-0.5 font-semibold">{t(`training.why_${it.why}`, { fallback: it.why })}</span>
                <span class="text-body-secondary">{t(`training.light_${it.light}`, { fallback: it.light })}</span>
                <span class="ms-auto text-body-secondary">{ago(locale, it.received_at)}</span>
              </span>
              <span class="truncate px-0.5 font-mono text-[12px] text-body-secondary">{it.models.join(' › ')}</span>
              {it.text && (
                <span class="px-0.5 font-mono text-[14px] font-semibold">
                  {it.text} <span class="text-[12px] font-normal text-body-secondary">{it.text_conf !== undefined ? it.text_conf.toFixed(2) : ''}</span>
                </span>
              )}
            </button>
          </li>
        ))}
      </ul>
      {loading && <div class="h-24 animate-pulse rounded-xl bg-surface-alt" aria-busy="true" />}
      {!loading && page?.next && (
        <button type="button" class="site-btn site-btn-outline-secondary w-fit justify-self-center" onClick={() => load(filter, page.next)}>
          {t('training.g_more')}
        </button>
      )}
      {open && (
        <Detail id={open} t={t} locale={locale} onClose={() => show(null)}
          onPrev={index > 0 ? () => show(items[index - 1].id) : undefined}
          onNext={index >= 0 && index < items.length - 1 ? () => show(items[index + 1].id) : undefined} />
      )}
    </div>
  );
}

function Detail({ id, t, locale, onClose, onPrev, onNext }:
  { id: string; t: BoardsT; locale: Locale; onClose: () => void; onPrev?: () => void; onNext?: () => void }) {
  const [s, setS] = useState<GallerySample | null>(null);
  const [failed, setFailed] = useState<number | null>(null);
  useEffect(() => {
    let live = true;
    setS(null);
    setFailed(null);
    fetchSample(id).then((r) => { if (live) setS(r); }).catch((e) => { if (live) setFailed(e?.status ?? 500); });
    return () => { live = false; };
  }, [id]);
  useEffect(() => {
    const key = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
      else if (e.key === 'ArrowLeft' && onPrev) onPrev();
      else if (e.key === 'ArrowRight' && onNext) onNext();
    };
    addEventListener('keydown', key);
    return () => removeEventListener('keydown', key);
  }, [onClose, onPrev, onNext]);

  const stages = s?.doc.stages ?? [];
  const onFrame = stages.filter((st) => !st.input?.file && !st.parent);
  const frameMarks = onFrame.flatMap(marksOf);
  return (
    <div class="fixed inset-0 z-[1050] grid bg-[#0b1220]/70 p-2 sm:p-6" role="dialog" aria-modal="true" aria-label={id} onClick={onClose}>
      <div class="mx-auto grid max-h-full w-full max-w-[90rem] min-w-0 grid-rows-[auto_1fr] overflow-hidden rounded-xl bg-white shadow-xl"
        onClick={(e) => e.stopPropagation()}>
        <header class="flex flex-wrap items-center gap-2 border-b border-hairline px-4 py-2.5">
          <span class="font-mono text-[14px] font-semibold">{id}</span>
          {s && <span class="text-[13px] text-body-secondary">{s.camera} · {s.build || '—'} · {new Date(s.received_at).toISOString().slice(0, 16).replace('T', ' ')} UTC ({ago(locale, s.received_at)})</span>}
          <span class="ms-auto flex gap-1">
            <button type="button" class="site-btn site-btn-outline-secondary site-btn-sm" disabled={!onPrev} onClick={onPrev} aria-label={t('training.g_prev')}>←</button>
            <button type="button" class="site-btn site-btn-outline-secondary site-btn-sm" disabled={!onNext} onClick={onNext} aria-label={t('training.g_next')}>→</button>
            <button type="button" class="site-btn site-btn-outline-secondary site-btn-sm" onClick={onClose} aria-label={t('training.g_close')}>✕</button>
          </span>
        </header>
        <div class="min-h-0 overflow-y-auto p-4">
          {failed && <p class="m-0 text-[#9a5b00]" role="alert">{failed === 403 ? t('training.g_not_shown') : t('club.load_failed')}</p>}
          {!s && !failed && <div class="h-72 animate-pulse rounded-xl bg-surface-alt" aria-busy="true" />}
          {s && (
            <div class="grid min-w-0 gap-5 lg:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]">
              <div class="grid min-w-0 content-start gap-2">
                {s.files.includes('frame.jpg')
                  ? <Picture src={sampleFile(id, 'frame.jpg')} w={s.doc.frame?.w} h={s.doc.frame?.h} boxes={frameMarks} alt={t('training.g_frame')} />
                  : <p class="m-0 text-body-secondary">{t('training.g_no_frame')}</p>}
                <p class="m-0 flex flex-wrap gap-x-3 gap-y-1 text-[12px] text-body-secondary">
                  <span><span class="me-1 inline-block size-2.5 rounded-sm bg-[#22c55e] align-middle" />{t('training.g_kept')}</span>
                  <span><span class="me-1 inline-block size-2.5 rounded-sm bg-[#f59e0b] align-middle" />{t('training.g_dropped')}</span>
                  <span>{t(`training.why_${s.why}`, { fallback: s.why })}{s.doc.trigger.stage ? ` · ${s.doc.trigger.stage}` : ''}</span>
                  <span>{t(`training.light_${s.light}`, { fallback: s.light })}</span>
                  {s.doc.frame && <span>{s.doc.frame.w}×{s.doc.frame.h}</span>}
                </p>
              </div>
              <ol class="m-0 grid min-w-0 list-none content-start gap-3 p-0">
                {stages.map((st) => <Stage key={st.id} st={st} id={id} t={t} trigger={s.doc.trigger.stage === st.id} />)}
              </ol>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}

function Stage({ st, id, t, trigger }: { st: SampleStage; id: string; t: BoardsT; trigger: boolean }) {
  const marks = marksOf(st);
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
      </div>
      {st.logic && <div class="font-mono text-[12px] text-body-secondary">{st.logic.name}: {st.logic.decision}</div>}
      {st.input?.file && <Picture src={sampleFile(id, st.input.file)} boxes={marks} alt={st.input.file} />}
      {!st.input?.file && marks.length > 0 && (
        <ul class="m-0 grid list-none gap-0.5 p-0 font-mono text-[12px]">
          {(st.result ?? []).slice(0, 12).map((r, i) => (
            <li key={i} class={r.kept === false ? 'text-body-secondary' : ''}>
              {r.label ?? '—'} {r.score !== undefined ? r.score.toFixed(2) : ''} {r.box ? `[${r.box.map((v) => Math.round(v)).join(', ')}]` : ''}
              {r.kept === false ? ` · ${t('training.g_dropped')}` : ''}
            </li>
          ))}
        </ul>
      )}
      {st.result?.length === 0 && <div class="text-[12px] text-body-secondary">{t('training.g_found_nothing')}</div>}
      {texts.map((r, i) => (
        <div key={i} class="grid gap-1">
          <div class="font-mono text-[20px] font-semibold tracking-[.08em]">
            {r.text || '—'} <span class="text-[13px] font-normal tracking-normal text-body-secondary">{r.conf !== undefined ? r.conf.toFixed(2) : ''}</span>
          </div>
          {r.glyph_conf && r.glyph_conf.length > 0 && (
            <div class="flex items-end gap-[3px]" aria-label={t('training.g_glyphs')}>
              {r.glyph_conf.map((g, j) => (
                <div key={j} class="grid w-6 justify-items-center gap-0.5" title={`${(r.text ?? '')[j] ?? ''} ${g.toFixed(2)}`}>
                  <div class="flex h-8 w-3 flex-col justify-end overflow-hidden rounded-sm bg-surface-alt">
                    <div class={`w-full ${g < 0.5 ? 'bg-[#f59e0b]' : 'bg-[#22c55e]'}`} style={{ height: `${Math.max(0, Math.min(1, g)) * 100}%` }} />
                  </div>
                  <span class="font-mono text-[11px]">{(r.text ?? '')[j] ?? ''}</span>
                </div>
              ))}
            </div>
          )}
        </div>
      ))}
      {classes.map((r, i) => (
        <div key={i} class="font-mono text-[13px]">{r.label} {r.score !== undefined ? r.score.toFixed(2) : ''}</div>
      ))}
    </li>
  );
}
