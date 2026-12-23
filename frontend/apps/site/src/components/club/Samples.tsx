/**
 * Training samples, on /club (service/internal/samples): a code to enrol a
 * camera or recorder (majestic's dataset.code, vigil's samples.code), each
 * one's count, revoking it, and deleting everything they sent. OpenIPC's
 * maintainers look through samples sent since 24 December 2026, and a
 * camera's earlier ones if its owner says so here (shown_all).
 */
import { useEffect, useState } from 'preact/hooks';
import type { BoardsT } from '../../lib/boards-i18n';
import { deleteMySamples, fetchSampleCameras, newSampleCode, revokeSampleCamera, setShownAll, type SampleCamera } from '../../lib/samples';

export default function Samples({ t }: { t: BoardsT }) {
  const [cams, setCams] = useState<SampleCamera[] | null>(null);
  const [code, setCode] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [done, setDone] = useState<string | null>(null);

  // A club without samples (an older service) answers nothing: the section
  // stays, empty.
  const load = () => fetchSampleCameras().then((r) => setCams(Array.isArray(r?.cameras) ? r.cameras : [])).catch(() => setCams([]));
  useEffect(() => { void load(); }, []);

  const fail = (e: Error) => setError(e.message);
  const getCode = () => { setError(null); newSampleCode().then((r) => setCode(r.code)).catch(fail); };
  const revoke = (id: string) => { setError(null); revokeSampleCamera(id).then(() => load()).catch(fail); };
  const showAll = (id: string, all: boolean) => { setError(null); setShownAll(id, all).then(() => load()).catch(fail); };
  const wipe = () => {
    if (!confirm(t('samples.delete_confirm'))) return;
    setError(null);
    deleteMySamples().then((r) => { setDone(t('samples.deleted', { count: r.deleted })); void load(); }).catch(fail);
  };

  return (
    <section id="samples" class="grid gap-3 border-b border-hairline px-4 py-4" aria-labelledby="club-samples">
      <h2 id="club-samples" class="m-0 text-lg font-semibold">{t('samples.title')}</h2>
      <p class="m-0 text-sm text-body-secondary">{t('samples.lede')}</p>
      <p class="m-0 text-sm text-body-secondary">{t('samples.privacy')}</p>
      <div class="flex flex-wrap items-center gap-2">
        <button type="button" class="site-btn site-btn-primary site-btn-sm w-fit" onClick={getCode}>{t('samples.code_get')}</button>
        {code && <code class="rounded bg-surface-alt px-2 py-1 font-mono text-sm" data-testid="sample-code">{code}</code>}
      </div>
      {code && <p class="m-0 text-[13px] text-body-secondary">{t('samples.code_hint')}</p>}
      {cams && cams.length === 0 && <p class="m-0 text-sm text-body-secondary">{t('samples.none')}</p>}
      {cams && cams.length > 0 && (
        <ul class="m-0 grid list-none gap-2 p-0">
          {cams.map((c) => (
            <li key={c.id} class="flex flex-wrap items-center gap-3 rounded-lg border border-hairline p-2.5 text-[13px]">
              <span class="font-semibold">{c.name || c.id}</span>
              <span class="text-body-secondary">{t('samples.count', { count: c.samples, today: c.today })}</span>
              {c.revoked_at
                ? <span class="text-body-secondary">{t('samples.revoked')}</span>
                : <button type="button" class="cursor-pointer p-0 text-brand-blue underline" onClick={() => revoke(c.id)}>{t('samples.revoke')}</button>}
              <label class="flex basis-full items-center gap-2" title={t('samples.shown_all_hint')}>
                <input type="checkbox" checked={!!c.shown_all} onChange={(e) => showAll(c.id, (e.currentTarget as HTMLInputElement).checked)} />
                {t('samples.shown_all')}
              </label>
            </li>
          ))}
        </ul>
      )}
      {cams && cams.some((c) => c.samples > 0) && (
        <button type="button" class="site-btn site-btn-outline-secondary site-btn-sm w-fit" onClick={wipe}>{t('samples.delete_all')}</button>
      )}
      {done && <p class="m-0 text-sm text-[#1f7a4d]" role="status">{done}</p>}
      {error && <p class="m-0 text-sm text-[#a3262e]" role="alert">{error}</p>}
    </section>
  );
}
