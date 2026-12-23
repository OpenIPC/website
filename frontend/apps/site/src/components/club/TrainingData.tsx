/**
 * /club/training: the maintainers' first look at the training data cameras
 * send (service/internal/samples, GET /api/v1/club/samples/overview).
 *
 * What a data team asks first, in that order: does anything need a hand
 * (flags), how much is there and is it still coming (totals, the last thirty
 * days), from whom (cameras, builds), and what it is made of -- each model's
 * labels, how sure it was, how often it found nothing, day against night,
 * and why each sample was kept.
 *
 * Counts only. Owners are told nobody at OpenIPC reviews their samples, so
 * the service never answers this page with a sample, a read plate, a picture
 * or an owner; cameras are their random k- ids.
 */
import { useEffect, useState } from 'preact/hooks';
import { useBoardsTranslations, type BoardsT } from '../../lib/boards-i18n';
import type { Locale } from '../../lib/i18n';
import { ClubError, fetchMe, type Member } from '../../lib/club';
import { fetchOverview, type Count, type Flag, type GalleryFilter, type Overview, type OverviewModel } from '../../lib/samples';
import { Forbidden } from './parts';
import SampleGallery, { writeHash } from './SampleGallery';

type Load = { state: 'loading' } | { state: 'ok'; o: Overview } | { state: 'forbidden' } | { state: 'error' };

const LEVEL_TONE: Record<Flag['level'], string> = {
  critical: 'bg-[#fde7e7] text-[#9b1c1c]',
  warning: 'bg-[#fff4e2] text-[#9a5b00]',
  info: 'bg-surface-alt text-body-secondary',
};

export function bytes(n: number): string {
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let v = n;
  let i = 0;
  while (Math.abs(v) >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v >= 100 || i === 0 ? Math.round(v) : v.toFixed(1)} ${units[i]}`;
}

const pct = (v: number) => `${Math.round(v * 100)}%`;

/** How long ago, in the reader's language. */
function ago(locale: Locale, iso: string | undefined, now: number): string {
  if (!iso) return '—';
  const s = Math.round((Date.parse(iso) - now) / 1000);
  const rtf = new Intl.RelativeTimeFormat(locale, { numeric: 'auto' });
  const a = Math.abs(s);
  if (a < 3600) return rtf.format(Math.round(s / 60), 'minute');
  if (a < 86400) return rtf.format(Math.round(s / 3600), 'hour');
  return rtf.format(Math.round(s / 86400), 'day');
}

export default function TrainingData({ locale }: { locale: Locale }) {
  const t = useBoardsTranslations(locale);
  const [load, setLoad] = useState<Load>({ state: 'loading' });
  const [me, setMe] = useState<Member | null>(null);
  // The tab the address names: #samples, or a sample (#s-...), is the gallery.
  const [tab, setTab] = useState<'overview' | 'samples'>('overview');
  useEffect(() => {
    const follow = () => setTab(/^#(samples|s-)/.test(location.hash) ? 'samples' : 'overview');
    follow();
    // Back and Forward step between the tabs, as they do between pages.
    addEventListener('popstate', follow);
    addEventListener('hashchange', follow);
    return () => { removeEventListener('popstate', follow); removeEventListener('hashchange', follow); };
  }, []);
  // A count in the overview opens the samples behind it.
  const samplesOf = (f: GalleryFilter) => {
    history.pushState({ training: 'samples' }, '', writeHash({ collapse: 'minute', ...f }, null));
    setTab('samples');
    scrollTo({ top: 0 });
  };
  const pick = (next: 'overview' | 'samples') => {
    if (next === tab) return;
    setTab(next);
    history.pushState({ training: next }, '', next === 'samples' ? '#samples' : location.pathname);
  };
  const reload = () => fetchOverview()
    .then((o) => setLoad({ state: 'ok', o }))
    .catch((e) => setLoad(e instanceof ClubError && (e.status === 401 || e.status === 403) ? { state: 'forbidden' } : { state: 'error' }));
  useEffect(() => { void fetchMe().then((r) => setMe(r.member)).catch(() => {}); void reload(); }, []);

  if (load.state === 'forbidden') return <Forbidden why={t('training.forbidden')} member={me} locale={locale} t={t} />;
  if (load.state === 'loading') return <div class="mt-8 h-40 animate-pulse rounded-xl bg-surface-alt" aria-busy="true" />;
  if (load.state === 'error') return <p class="mt-8 text-[#9a5b00]" role="alert">{t('club.load_failed')}</p>;
  const o = load.o;
  const now = Date.parse(o.generated_at);
  const tabs = (
    <div class="mt-8 flex gap-1 border-b border-hairline" role="tablist">
      {(['overview', 'samples'] as const).map((k) => (
        <button key={k} type="button" role="tab" aria-selected={tab === k}
          class={`-mb-px cursor-pointer border-b-2 bg-transparent px-3 py-2 text-[15px] font-semibold ${tab === k ? 'border-brand-blue text-ink' : 'border-transparent text-body-secondary hover:text-ink'}`}
          onClick={() => pick(k)}>
          {t(`training.tab_${k}`)}
        </button>
      ))}
    </div>
  );
  if (tab === 'samples') {
    return (
      <>
        {tabs}
        <div class="mt-6"><SampleGallery t={t} locale={locale} /></div>
      </>
    );
  }
  return (
    <>
    {tabs}
    <div class="mt-6 grid min-w-0 gap-10">
      <Flags flags={o.flags} t={t} />
      <Tiles o={o} t={t} />
      <Flow o={o} t={t} />
      <Cameras o={o} t={t} locale={locale} now={now} open={samplesOf} />
      <Builds o={o} t={t} locale={locale} now={now} open={samplesOf} />
      <section class="grid min-w-0 gap-3" aria-labelledby="training-models">
        <h2 id="training-models" class="m-0 text-h3 font-semibold">{t('training.models_title')}</h2>
        <p class="m-0 max-w-[70ch] text-body-secondary">{t('training.models_lede')}</p>
        {o.models.length === 0 && <p class="m-0 text-body-secondary">{t('training.none')}</p>}
        <div class="grid min-w-0 gap-4 lg:grid-cols-2">
          {o.models.map((m) => <Model key={m.name} m={m} t={t} open={samplesOf} />)}
        </div>
      </section>
      <section class="grid min-w-0 gap-4 md:grid-cols-2" aria-label={t('training.mix_title')}>
        <Bars title={t('training.triggers_title')} items={o.triggers} label={(k) => t(`training.why_${k}`, { fallback: k })}
          onPick={(k) => samplesOf({ why: [k] })} />
        <Bars title={t('training.light_title')} items={o.light} label={(k) => t(`training.light_${k}`, { fallback: k })}
          onPick={(k) => samplesOf({ light: [k] })} />
      </section>
      <p class="m-0 text-[12px] text-body-secondary">{t('training.privacy')}</p>
    </div>
    </>
  );
}

function Flags({ flags, t }: { flags: Flag[]; t: BoardsT }) {
  return (
    <section class="grid gap-2" aria-labelledby="training-flags">
      <h2 id="training-flags" class="m-0 text-h3 font-semibold">{t('training.flags_title')}</h2>
      {flags.length === 0 && <p class="m-0 text-body-secondary">{t('training.flags_none')}</p>}
      <ul class="m-0 grid list-none gap-2 p-0">
        {flags.map((f, i) => (
          <li key={i} class={`rounded-md px-3 py-2 text-[14px] ${LEVEL_TONE[f.level]}`}>
            <span class="me-2 text-[11px] font-semibold tracking-[.06em] uppercase">{t(`training.level_${f.level}`)}</span>
            {flagText(f, t)}
          </li>
        ))}
      </ul>
    </section>
  );
}

export function flagText(f: Flag, t: BoardsT): string {
  const v = f.value ?? 0;
  const value = f.kind === 'headroom' ? bytes(v)
    : f.kind === 'camera_stalled' ? String(Math.round(v))
    : ['camera_near_quota', 'camera_dominates', 'model_mostly_empty', 'model_few_night', 'model_few_day'].includes(f.kind) ? pct(v)
    : String(v);
  return t(`training.flag_${f.kind}`, { subject: f.subject ?? '', value, fallback: `${f.kind} ${f.subject ?? ''} ${value}` });
}

function Tile({ label, value, sub }: { label: string; value: string; sub?: string }) {
  return (
    <div class="grid min-w-0 gap-1 rounded-lg border border-hairline p-3">
      <span class="text-[12px] font-semibold tracking-[.06em] text-body-secondary uppercase">{label}</span>
      <span class="text-h3 font-semibold tabular-nums">{value}</span>
      {sub && <span class="text-[13px] text-body-secondary">{sub}</span>}
    </div>
  );
}

function Tiles({ o, t }: { o: Overview; t: BoardsT }) {
  const s = o.storage;
  const headroom = s.free_bytes - s.floor_bytes;
  const days = s.readable && s.daily_bytes_7d > 0 ? Math.floor(Math.max(headroom, 0) / s.daily_bytes_7d) : null;
  const refused = Object.entries(o.answers.upload).filter(([k]) => k !== '201').reduce((a, [, n]) => a + n, 0);
  return (
    <section class="grid gap-3 sm:grid-cols-2 lg:grid-cols-3" aria-label={t('training.tiles_title')}>
      <Tile label={t('training.tile_samples')} value={o.totals.samples.toLocaleString()}
        sub={t('training.tile_samples_sub', { day: o.totals.samples_24h.toLocaleString(), size: bytes(s.sample_bytes) })} />
      <Tile label={t('training.tile_cameras')} value={`${o.totals.sending_24h} / ${o.totals.cameras}`}
        sub={t('training.tile_cameras_sub', { members: o.totals.members, revoked: o.totals.revoked })} />
      <Tile label={t('training.tile_headroom')} value={s.readable ? bytes(headroom) : '—'}
        sub={s.readable ? t('training.tile_headroom_sub', { free: bytes(s.free_bytes), floor: bytes(s.floor_bytes) })
          : t('training.tile_headroom_unknown', { floor: bytes(s.floor_bytes) })} />
      <Tile label={t('training.tile_growth')} value={`${bytes(s.daily_bytes_7d)}`}
        sub={days === null ? t('training.tile_growth_none') : t('training.tile_growth_sub', { days })} />
      <Tile label={t('training.tile_codes')} value={`${o.totals.codes_used_30d} / ${o.totals.codes_issued_30d}`}
        sub={t('training.tile_codes_sub')} />
      <Tile label={t('training.tile_answers')} value={`${(o.answers.upload['201'] ?? 0).toLocaleString()}`}
        sub={t('training.tile_answers_sub', { refused, since: new Date(o.answers.since).toISOString().slice(0, 16).replace('T', ' ') })} />
    </section>
  );
}

function Flow({ o, t }: { o: Overview; t: BoardsT }) {
  const peak = Math.max(1, ...o.daily.map((d) => d.samples));
  const models: string[] = [];
  for (const d of o.daily) for (const m of Object.keys(d.models)) if (!models.includes(m)) models.push(m);
  return (
    <section class="grid min-w-0 gap-3" aria-labelledby="training-flow">
      <h2 id="training-flow" class="m-0 text-h3 font-semibold">{t('training.flow_title')}</h2>
      {o.daily.length === 0 ? <p class="m-0 text-body-secondary">{t('training.none')}</p> : (
        <>
          <div class="flex h-40 min-w-0 items-end gap-[3px] overflow-x-auto" role="img" aria-label={t('training.flow_title')}>
            {o.daily.map((d) => (
              <div key={d.day} class="flex h-full min-w-[10px] flex-1 flex-col justify-end"
                title={`${d.day}: ${d.samples} · ${bytes(d.bytes)}\n${Object.entries(d.models).map(([m, n]) => `${m} ${n}`).join('\n')}`}>
                <div class="w-full rounded-t-sm bg-brand-blue/80" style={{ height: `${(d.samples / peak) * 100}%` }} />
              </div>
            ))}
          </div>
          <div class="flex justify-between text-[12px] text-body-secondary tabular-nums">
            <span>{o.daily[0].day}</span><span>{t('training.flow_peak', { n: peak })}</span><span>{o.daily[o.daily.length - 1].day}</span>
          </div>
          {/* Samples a day, not stacked by model: one sample can feed several models. */}
          <ul class="m-0 flex list-none flex-wrap gap-3 p-0 text-[13px]" aria-label={t('training.flow_models')}>
            {models.map((m) => (
              <li key={m} class="flex items-center gap-1.5">
                <span class="font-mono">{m}</span>
                <span class="text-body-secondary tabular-nums">{o.daily.reduce((a, d) => a + (d.models[m] ?? 0), 0).toLocaleString()}</span>
              </li>
            ))}
          </ul>
        </>
      )}
    </section>
  );
}

function Cameras({ o, t, locale, now, open }: { o: Overview; t: BoardsT; locale: Locale; now: number; open: (f: GalleryFilter) => void }) {
  const stalled = new Set(o.flags.filter((f) => f.kind === 'camera_stalled').map((f) => f.subject));
  return (
    <section class="grid min-w-0 gap-3" aria-labelledby="training-cameras">
      <h2 id="training-cameras" class="m-0 text-h3 font-semibold">{t('training.cameras_title')}</h2>
      {o.cameras.length === 0 ? <p class="m-0 text-body-secondary">{t('training.none')}</p> : (
        <div class="min-w-0 overflow-x-auto">
          <table class="w-full min-w-[44rem] border-collapse text-[14px]">
            <thead>
              <tr class="border-b border-hairline text-left text-[12px] text-body-secondary">
                <th class="py-2 pe-3 font-semibold">{t('training.col_camera')}</th>
                <th class="py-2 pe-3 font-semibold">{t('training.col_hardware')}</th>
                <th class="py-2 pe-3 font-semibold">{t('training.col_build')}</th>
                <th class="py-2 pe-3 text-right font-semibold">{t('training.col_samples')}</th>
                <th class="py-2 pe-3 text-right font-semibold">{t('training.col_day')}</th>
                <th class="py-2 pe-3 text-right font-semibold">{t('training.col_share')}</th>
                <th class="py-2 font-semibold">{t('training.col_last')}</th>
              </tr>
            </thead>
            <tbody>
              {o.cameras.map((c) => {
                const quota = Math.max(c.samples_24h / o.limits.per_camera, c.bytes_24h / o.limits.bytes_per_camera);
                const state = c.revoked ? 'revoked' : stalled.has(c.id) ? 'stalled' : c.last_at ? 'sending' : 'never';
                return (
                  <tr key={c.id} class="border-b border-hairline align-top">
                    <td class="py-2 pe-3 whitespace-nowrap">
                      <button type="button" class="cursor-pointer bg-transparent p-0 font-mono text-brand-blue underline-offset-2 hover:underline"
                        onClick={() => open({ camera: [c.id] })}>{c.id}</button>
                      <span class={`ms-2 rounded-full px-2 py-0.5 text-[11px] font-semibold ${state === 'sending' ? 'bg-[#e3f4ea] text-[#1f6b43]' : state === 'stalled' ? LEVEL_TONE.warning : LEVEL_TONE.info}`}>
                        {t(`training.state_${state}`)}
                      </span>
                    </td>
                    <td class="py-2 pe-3 font-mono text-[13px]">{[c.soc, c.sensor].filter(Boolean).join(' · ') || '—'}</td>
                    <td class="py-2 pe-3 font-mono text-[13px] whitespace-nowrap">{c.build || '—'}</td>
                    <td class="py-2 pe-3 text-right tabular-nums">{c.samples.toLocaleString()}<br /><span class="text-[12px] text-body-secondary">{bytes(c.bytes)}</span></td>
                    <td class="py-2 pe-3 text-right tabular-nums">{c.samples_24h.toLocaleString()}<br /><span class="text-[12px] text-body-secondary">{t('training.of_quota', { pct: pct(quota) })}</span></td>
                    <td class="py-2 pe-3 text-right tabular-nums">{pct(c.share_7d)}</td>
                    <td class="py-2 whitespace-nowrap">{ago(locale, c.last_at, now)}</td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}

function Builds({ o, t, locale, now, open }: { o: Overview; t: BoardsT; locale: Locale; now: number; open: (f: GalleryFilter) => void }) {
  return (
    <section class="grid min-w-0 gap-3" aria-labelledby="training-builds">
      <h2 id="training-builds" class="m-0 text-h3 font-semibold">{t('training.builds_title')}</h2>
      {o.builds.length === 0 ? <p class="m-0 text-body-secondary">{t('training.none')}</p> : (
        <div class="min-w-0 overflow-x-auto">
          <table class="w-full min-w-[44rem] border-collapse text-[14px]">
            <thead>
              <tr class="border-b border-hairline text-left text-[12px] text-body-secondary">
                <th class="py-2 pe-3 font-semibold">{t('training.col_build')}</th>
                <th class="py-2 pe-3 text-right font-semibold">{t('training.col_samples')}</th>
                <th class="py-2 pe-3 text-right font-semibold">{t('training.col_cameras')}</th>
                <th class="py-2 pe-3 font-semibold">{t('training.col_last')}</th>
                <th class="py-2 font-semibold">{t('training.col_defect')}</th>
              </tr>
            </thead>
            <tbody>
              {o.builds.map((b) => (
                <tr key={b.build} class="border-b border-hairline align-top">
                  <td class="py-2 pe-3 font-mono text-[13px] whitespace-nowrap">
                    {b.build
                      ? <button type="button" class="cursor-pointer bg-transparent p-0 font-mono text-brand-blue underline-offset-2 hover:underline" onClick={() => open({ build: [b.build] })}>{b.build}</button>
                      : '—'}
                  </td>
                  <td class="py-2 pe-3 text-right tabular-nums">{b.samples.toLocaleString()}</td>
                  <td class="py-2 pe-3 text-right tabular-nums">{b.cameras}</td>
                  <td class="py-2 pe-3 whitespace-nowrap">{ago(locale, b.last, now)}</td>
                  <td class="py-2 text-[13px]">{b.defect ? <span class={`rounded-full px-2 py-0.5 font-semibold ${LEVEL_TONE.warning}`}>{t(`training.defect_${b.defect}`, { fallback: b.defect })}</span> : '—'}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}

function Histogram({ values, label }: { values: number[]; label: string }) {
  const peak = Math.max(1, ...values);
  return (
    <div class="grid gap-1">
      <span class="text-[12px] text-body-secondary">{label}</span>
      <div class="flex h-14 items-end gap-[2px]" role="img" aria-label={label}>
        {values.map((v, i) => (
          <div key={i} class="flex h-full flex-1 flex-col justify-end" title={`${(i / 10).toFixed(1)}–${((i + 1) / 10).toFixed(1)}: ${v}`}>
            <div class="w-full rounded-t-sm bg-brand-blue/70" style={{ height: `${(v / peak) * 100}%` }} />
          </div>
        ))}
      </div>
      <div class="flex justify-between text-[11px] text-body-secondary tabular-nums"><span>0</span><span>0.5</span><span>1</span></div>
    </div>
  );
}

function Model({ m, t, open }: { m: OverviewModel; t: BoardsT; open: (f: GalleryFilter) => void }) {
  const light = m.day + m.night;
  return (
    <article class="grid min-w-0 gap-3 rounded-lg border border-hairline p-4">
      <header class="flex flex-wrap items-baseline gap-2">
        <h3 class="m-0 font-mono text-[16px] font-semibold">
          <button type="button" class="cursor-pointer bg-transparent p-0 font-mono text-brand-blue underline-offset-2 hover:underline" onClick={() => open({ model: [m.name] })}>{m.name}</button>
        </h3>
        <span class="text-[13px] text-body-secondary">{m.output} · {t('training.revs', { revs: m.revs.join(', ') })}</span>
      </header>
      <dl class="m-0 grid grid-cols-3 gap-2 text-[13px]">
        <div><dt class="text-body-secondary">{t('training.m_samples')}</dt><dd class="m-0 font-semibold tabular-nums">{m.samples.toLocaleString()}</dd></div>
        <div><dt class="text-body-secondary">{t('training.m_empty')}</dt><dd class="m-0 font-semibold tabular-nums">{m.stages ? pct(m.empty / m.stages) : '—'}</dd></div>
        <div><dt class="text-body-secondary">{t('training.m_night')}</dt><dd class="m-0 font-semibold tabular-nums">{light ? pct(m.night / light) : '—'}</dd></div>
      </dl>
      <Histogram values={m.scores} label={t('training.m_scores')} />
      {m.labels.length > 0 && <Bars title={t('training.m_labels')} items={m.labels} total={m.labels_all} small
        onPick={(k) => open({ model: [m.name], label: [k] })} />}
      {m.sizes && m.sizes.some((s) => s.n > 0) && <Bars title={t('training.m_sizes')} items={m.sizes} small keep />}
      {m.decisions.length > 0 && <Bars title={t('training.m_decisions')} items={m.decisions} total={m.decisions_all} small
        onPick={(k) => open({ model: [m.name], decision: [k] })} />}
    </article>
  );
}

/**
 * Counts as bars, biggest first unless `keep` holds their order (size
 * buckets). Shares are of `total` when the list is only the biggest of more.
 */
function Bars({ title, items, total: all, label = (k) => k, small = false, keep = false, onPick }: {
  title: string; items: Count[]; total?: number; label?: (k: string) => string; small?: boolean; keep?: boolean; onPick?: (k: string) => void;
}) {
  const list = keep ? items : [...items].sort((a, b) => b.n - a.n);
  const total = all || list.reduce((a, c) => a + c.n, 0) || 1;
  const peak = Math.max(1, ...list.map((c) => c.n));
  return (
    <div class="grid min-w-0 gap-1.5">
      {small ? <span class="text-[12px] text-body-secondary">{title}</span> : <h2 class="m-0 text-h3 font-semibold">{title}</h2>}
      {list.length === 0 && <span class="text-[13px] text-body-secondary">—</span>}
      {list.map((c) => (
        <div key={c.key} class="grid min-w-0 grid-cols-[minmax(0,12rem)_1fr_auto] items-center gap-2 text-[13px]">
          {onPick
            ? <button type="button" class="cursor-pointer truncate bg-transparent p-0 text-left font-mono text-brand-blue underline-offset-2 hover:underline" title={label(c.key)}
              onClick={() => onPick(c.key)}>{label(c.key)}</button>
            : <span class="truncate font-mono" title={label(c.key)}>{label(c.key)}</span>}
          <span class="h-2 rounded-sm bg-surface-alt"><span class="block h-2 rounded-sm bg-brand-blue/70" style={{ width: `${(c.n / peak) * 100}%` }} /></span>
          <span class="text-body-secondary tabular-nums">{c.n.toLocaleString()} · {pct(c.n / total)}</span>
        </div>
      ))}
    </div>
  );
}
