/**
 * What a build does with the flash: which NOR chips it fits and what each
 * leaves for the settings, and the chosen chip drawn to scale.
 */
import type { Sizes } from '../../lib/explorer/types';
import { BLOCK_KB, CHIPS, fitOn, flashSegments, hexOffset, isFixedSlots, isPacked, storages, type Fit, type FlashUse, type SegmentKind } from '../../lib/explorer/summary';
import { fmtBytes, fmtKiB, fmtNum, fmtPct } from '../../lib/explorer/format';
import type { ExplorerT } from '../../lib/explorer-i18n';

const SEGMENT_CLASS: Record<SegmentKind, string> = {
  boot: 'bg-[#6b7385] text-white',
  kernel: 'bg-brand-blue text-white',
  rootfs: 'bg-[#24806f] text-white',
  overlay: 'bg-[#dfe3ec] text-body',
};

interface Props {
  sizes: Sizes;
  /** What the reader picked (`gk7205v300 · lite · xg521`); the report itself knows only board and variant. */
  title?: string;
  /** Null when the build is not for NOR flash. */
  use: FlashUse | null;
  /** The chip drawn, in MB; null when the build fits none. */
  chip: number | null;
  onChip: (mb: number) => void;
  t: ExplorerT;
}

export default function Summary({ sizes, title, use, chip, onChip, t }: Props) {
  const on = storages(sizes);
  return (
    <section>
      <div class="mb-4 flex flex-wrap items-baseline gap-x-4 gap-y-1">
        <h2 class="m-0 text-[22px] font-semibold">{title ?? `${sizes.board}${sizes.variant ? ` · ${sizes.variant}` : ''}`}</h2>
        {sizes.kernel_version && <span class="text-sm text-body-secondary">{t('kernel_version', { version: sizes.kernel_version })}</span>}
      </div>
      {use ? (
        <div class="grid items-start gap-7 lg:grid-cols-[minmax(0,1.45fr)_minmax(0,1fr)]">
          <div class="min-w-0">
            {chip !== null && <FlashMap use={use} chip={chip} offsets={isPacked(sizes)} t={t} />}
            <Facts sizes={sizes} t={t} />
          </div>
          <div class="rounded-lg border border-hairline bg-white p-4">
            <h3 class="m-0 text-base font-semibold">{t('fits_title')}</h3>
            <div class="mt-3 grid gap-2">
              {CHIPS.map((mb) => <ChipRow key={mb} fit={fitOn(use, mb)} use={use} madeFor={sizes.flash_mb} active={mb === chip} onChip={onChip} t={t} />)}
            </div>
            <p class="mt-3 mb-0 text-[13px] text-body-secondary">
              {t('fits_note', { block: fmtKiB(BLOCK_KB), blocks: use.overlayMinKb / BLOCK_KB, min: fmtKiB(use.overlayMinKb) })}
            </p>
          </div>
        </div>
      ) : (
        <>
          <p class="m-0 border-l-[3px] border-brand-blue bg-surface-alt px-3 py-2 text-sm">
            {on.length > 0 && !on.includes('nor') ? t('fits_other', { storage: on.map((s) => s.toUpperCase()).join(', ') }) : t(isFixedSlots(sizes) ? 'fits_fixed' : 'fits_unknown')}
          </p>
          <Facts sizes={sizes} t={t} />
        </>
      )}
    </section>
  );
}

function FlashMap({ use, chip, offsets, t }: { use: FlashUse; chip: number; offsets: boolean; t: ExplorerT }) {
  const segs = flashSegments(use, chip);
  const total = chip * 1024;
  const { overlayKb } = fitOn(use, chip);
  return (
    <>
      <div class="mb-2 text-sm text-body-secondary">{t('flash_layout', { mb: chip })}</div>
      <div class="flex h-14 overflow-hidden rounded-md border border-hairline" role="img"
        aria-label={segs.map((s) => `${t(`legend_${s.kind}`)} ${fmtKiB(s.sizeKb)}`).join(', ')}>
        {segs.map((s) => (
          <div key={s.kind} title={`${t(`legend_${s.kind}`)}: ${fmtKiB(s.sizeKb)}`}
            class={`relative min-w-0 shrink-0 ${SEGMENT_CLASS[s.kind]}`} style={{ width: `${(s.sizeKb / total) * 100}%` }}>
            {s.kind === 'overlay' && (
              // The blocks the overlay cannot do without; what is past them is room to grow.
              <i class="absolute inset-y-0 right-0 bg-[repeating-linear-gradient(135deg,#aab2c3_0_3px,transparent_3px_7px)]"
                style={{ width: `${Math.min(use.overlayMinKb / overlayKb, 1) * 100}%` }} />
            )}
          </div>
        ))}
      </div>
      <dl class="mt-3 mb-0 grid grid-cols-2 gap-x-5 gap-y-3 sm:grid-cols-4">
        {segs.map((s) => (
          <div key={s.kind} class="min-w-0">
            <dt class="text-[13px] font-normal text-body-secondary">
              <i class={`mr-1.5 inline-block size-2.5 rounded-sm align-[-1px] ${SEGMENT_CLASS[s.kind].split(' ')[0]}`} />{t(`legend_${s.kind}`)}
            </dt>
            <dd class="m-0 font-medium tabular-nums">{fmtKiB(s.sizeKb)}</dd>
            {offsets && <dd class="m-0 font-mono text-xs text-[#6b7385]">{hexOffset(s.offsetKb)}</dd>}
          </div>
        ))}
      </dl>
      <p class="mt-3 mb-0 text-[13px] text-body-secondary">
        <i class="mr-1.5 inline-block h-2.5 w-4 rounded-sm bg-[repeating-linear-gradient(135deg,#aab2c3_0_3px,#dfe3ec_3px_7px)] align-[-1px]" />
        {t('legend_reserve', { min: fmtKiB(use.overlayMinKb) })}
      </p>
    </>
  );
}

/** One chip: does the build fit, what is left for settings, how much it can still grow. */
function ChipRow({ fit, use, madeFor, active, onChip, t }: {
  fit: Fit; use: FlashUse; madeFor: number | null; active: boolean; onChip: (mb: number) => void; t: ExplorerT;
}) {
  const kernel = use.kernelSpareKb;
  const box = 'grid w-full grid-cols-[4rem_minmax(0,1fr)] items-center gap-x-3 rounded-md border px-3 py-2 text-left';
  const size = <strong class="text-[17px] font-semibold whitespace-nowrap">{t('chip_mb', { mb: fit.mb })}</strong>;
  if (!fit.fits) {
    return (
      <div class={`${box} border-hairline bg-surface-alt text-body-secondary`}>
        {size}
        <span class="text-sm">{fit.spareKb < 0 ? t('fits_over', { kb: fmtKiB(-fit.spareKb) }) : t('fits_kernel', { kb: fmtKiB(-(kernel ?? 0)) })}</span>
      </div>
    );
  }
  return (
    <button type="button" aria-pressed={active} onClick={() => onChip(fit.mb)}
      class={`${box} cursor-pointer bg-white ${active ? 'border-brand-blue shadow-[inset_0_0_0_1px_var(--color-brand-blue)]' : 'border-hairline hover:border-brand-blue'}`}>
      {size}
      <span class="min-w-0 text-sm">
        <span class="block font-medium text-green">{t('fits_yes', { kb: fmtKiB(fit.overlayKb), blocks: fmtNum(fit.overlayKb / BLOCK_KB) })}</span>
        <span class="block text-body-secondary">
          {fit.spareKb === 0 ? t('fits_full')
            : kernel !== null && kernel < fit.spareKb ? t('fits_spare_kernel', { kb: fmtKiB(fit.spareKb), kernel: fmtKiB(kernel) })
              : t('fits_spare', { kb: fmtKiB(fit.spareKb) })}
        </span>
        {/* The installer goes by the chip a build is made for (#285). */}
        {madeFor !== null && fit.mb < madeFor && <span class="block text-[#8a5300]">{t('fits_made_for', { mb: madeFor })}</span>}
      </span>
    </button>
  );
}

function Facts({ sizes, t }: { sizes: Sizes; t: ExplorerT }) {
  return (
    <>
      <div class="mt-5 flex flex-wrap gap-x-[18px] gap-y-1.5 text-sm text-body-secondary">
        <span>{t('fact_installed')} <b class="font-medium text-body">{fmtBytes(sizes.rootfs.uncompressed_bytes)}</b></span>
        {!!sizes.rootfs.compressed_bytes && (
          <span>
            {t('fact_compressed')} <b class="font-medium text-body">{fmtBytes(sizes.rootfs.compressed_bytes)}</b>
            {sizes.rootfs.compression ? ` (${sizes.rootfs.compression}${sizes.rootfs.compression_ratio ? `, ${fmtPct(sizes.rootfs.compression_ratio * 100, 0)}` : ''})` : ''}
          </span>
        )}
        <span>{t('fact_counts', { packages: sizes.packages.length, modules: sizes.linux_components.modules.length })}</span>
      </div>
      {sizes.downloads && sizes.downloads.length > 0 && (
        <div class="mt-3 flex flex-wrap items-center gap-2 text-sm">
          <span class="text-body-secondary">{t('download_label')}</span>
          {sizes.downloads.map((d) => (
            <a key={d.name} href={d.url} download
              title={t('download_title', { storage: (d.storage ?? '').toUpperCase(), sha: d.sha256 })}
              class="rounded-md border border-hairline bg-white px-2.5 py-1 font-mono text-[13px] break-all text-brand-blue no-underline hover:border-brand-blue">
              {d.name} · {fmtBytes(d.size)}
            </a>
          ))}
        </div>
      )}
    </>
  );
}
