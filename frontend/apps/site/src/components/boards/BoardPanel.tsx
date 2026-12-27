/**
 * One board in full: what each source says about it (in the reader's
 * language, marked when it is a translation), its links -- stock firmware,
 * the boards that replace it or it replaces, the archived vendor page -- and
 * every unit's photos and files.
 *
 * On a board's own page (`inline`) it is the page's article, headed by the
 * page's one h1, with nothing to close. Over the catalogue it is
 * a native modal <dialog>: Escape and the backdrop close it, focus stays
 * inside, and ../ZoomDialog.astro still opens its pictures on top. The
 * gallery owns the address; this only asks it to open or close a board.
 */
import { Fragment, type ComponentChildren, type Ref } from 'preact';
import { useEffect, useRef, useState } from 'preact/hooks';
import type { BoardFile, BoardLink, LinkKind, ModelDetail, Source } from '../../lib/boards/types';
import { fetchModel } from '../../lib/boards/api';
import Firmware, { BoardCoupler } from './Firmware';
import ModelFirmware from './ModelFirmware';
import WallCameras from './WallCameras';
import OwnerReports from '../reports/OwnerReports';
import LinkCertainty from '../reports/LinkCertainty';
import SendForm, { type SendKind } from '../club/SendForm';
import {
  HEADING_CLASS, chipUnknown, couplerDevices, foundIn, frontPhoto, insideOf, firstMissing, formatBytes, heading, linkCodes, lines, paragraphs, printedCode, ownersFirst, sentBy, subtitle, unitFiles, unitPhotos,
  type CodeIndex, type Entry, type Heading, type Inside,
} from '../../lib/boards/model';
import type { BoardsT } from '../../lib/boards-i18n';
import { pathFor, type Locale } from '../../lib/i18n';
import { sensorHref, sensorSlug } from '../../lib/sensor-names';
import { SocChip, SourceChips, Tags, Thumb, galleryOf, type SocLinks } from './parts';
import ConsoleView, { fileKey } from './ConsoleView';

type Load = { state: 'loading' } | { state: 'ok'; value: ModelDetail } | { state: 'error'; error: string };

/** What the ask offers to send first, for what the board lacks first. */
const SEND_FOR: Record<string, SendKind> = { pinout: 'photo', photos: 'photo', uboot_env: 'uboot_env', flash_dump: 'backup', boot_log: 'boot_log' };
const HEADING = 'mb-2 text-base font-semibold';
/** The order the links are listed in: what to download, where the board went, where it came from. */
const LINK_ORDER: LinkKind[] = ['stock_firmware', 'pcb', 'on_pcb', 'successor', 'predecessor', 'related', 'vendor_page', 'source_page'];
const EXTERNAL: LinkKind[] = ['vendor_page', 'source_page'];

export default function BoardPanel({ id, entry, all, loaded, locale, t, sources, index, socs, names, href, onOpen, onClose, focus, onLine, query, inline = false, onReady }: {
  id: string;
  /** In the page, as a board's own page shows it, rather than a dialog over the catalogue. */
  inline?: boolean;
  /** Told once the board's details have arrived, so its page can let the panel stand in for the written-out board. */
  onReady?: () => void;
  /** The board as the tree has it; undefined for an id the catalogue does not know, or before it has loaded. */
  entry: Entry | undefined;
  loaded: boolean;
  /** The whole catalogue: a finished device names the boards inside it. */
  all: Entry[];
  locale: Locale;
  t: BoardsT;
  sources: Map<string, Source>;
  index: CodeIndex;
  socs: SocLinks;
  names: Record<string, string>;
  href: (model: string | null) => string;
  onOpen: (id: string) => void;
  onClose: () => void;
  /** The text file to open and the line in it to show (a search hit, a shared link). */
  focus?: { file: string; ln: number | null } | null;
  /** A line number clicked in a console. */
  onLine?: (file: string, ln: number) => void;
  /** The search the reader came from, marked in the consoles. */
  query?: string;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [detail, setDetail] = useState<Load>({ state: 'loading' });
  const [sending, setSending] = useState(false);

  useEffect(() => {
    const d = dialog.current;
    if (d && !d.open) d.showModal();
    // A panel opened from another panel starts at the top.
    if (d) d.scrollTop = 0;
    setSending(false);
  }, [id]);

  useEffect(() => {
    let live = true;
    setDetail({ state: 'loading' });
    fetchModel(id, locale)
      .then((v) => live && setDetail({ state: 'ok', value: v }))
      .catch((e: Error) => live && setDetail({ state: 'error', error: e.message }));
    return () => { live = false; };
  }, [id, locale]);

  useEffect(() => {
    if (detail.state === 'ok') onReady?.();
  }, [detail.state]);

  // A deep link can open before (or without) the tree: the detail's own
  // names head the board then.
  const detailName = detail.state === 'ok' ? detail.value.about.find((a) => a.name)?.name ?? null : null;
  const head: Heading = entry
    ? heading(entry)
    : heading({
      model: detail.state === 'ok' ? detail.value.model : null,
      summary: detailName ? { name: detailName, lead: null, locale, translated_from: null } : null,
    });
  const title = head.text ?? (loaded ? t('unidentified') : '');
  const self = { id, model: printedCode(entry?.model ?? (detail.state === 'ok' ? detail.value.model : null)) };
  const name = entry ? subtitle(entry) : null;
  const sourceName = (s: string) => sources.get(s)?.name ?? s;
  const follow = (target: string) => (e: MouseEvent) => {
    if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) return;
    e.preventDefault();
    onOpen(target);
  };
  const prose = (text: string) => linkCodes(text, index, self).map((p, i) => (p.id
    ? <a key={i} href={href(p.id)} onClick={follow(p.id)}>{p.text}</a>
    : p.text));
  const missing = entry ? firstMissing(entry) : null;
  const devices = entry?.devices ?? (detail.state === 'ok' ? detail.value.devices ?? [] : []);
  const ready = couplerDevices({ devices });
  const coupler = entry?.coupler ?? (detail.state === 'ok' ? detail.value.coupler ?? null : null);
  const inside = entry ? insideOf(entry, all) : [];
  const holders = entry ? foundIn(entry, all) : [];
  const notFound = detail.state === 'error' && detail.error === 'HTTP 404';
  const photoAlt = (f: BoardFile) => t('photo_alt', { what: t(`tag_${f.kind}`, { fallback: t('tag_photo_other') }), board: title });
  // Every unit's pictures as one set: the viewer goes from one source's photos to the next without closing.
  const gallery = galleryOf(ownersFirst(entry?.units ?? []).flatMap((u) => unitPhotos(u.files)), photoAlt);

  return (
    <Frame inline={inline} dialog={dialog} onClose={onClose}>
      <header class={`${inline ? '' : 'sticky top-0 z-[1] '}flex items-start justify-between gap-3 border-b border-hairline bg-white px-4 py-3 sm:px-5`}>
        <div class="grid min-w-0 gap-1.5">
          <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
            {inline
              ? <h1 id="board-panel-title" class={`mb-0 text-h2 ${HEADING_CLASS[head.kind]}`}>{title}</h1>
              : <h2 id="board-panel-title" class={`mb-0 text-h3 ${HEADING_CLASS[head.kind]}`}>{title}</h2>}
            {entry && <SocChip m={entry} socs={socs} names={names} t={t} />}
          </div>
          {name && <p class="m-0 text-sm text-body-secondary">{name}</p>}
          {entry && <Tags tags={entry.tags} line={entry.category} kind={entry.kind} t={t} />}
          {ready.length > 0 && (
            <p class="m-0 text-[13px] text-body-secondary">
              <b class="text-[#146c3c]">{t('ready_because_label')}</b> {t('ready_because', { ids: ready.join(', ') })}
            </p>
          )}
          {ready.length === 0 && coupler && (
            <p class="m-0 text-[13px] text-body-secondary">
              <b class="text-[#146c3c]">{t('ready_because_label')}</b> {t('ready_because_board')}
            </p>
          )}
        </div>
        {!inline && <button type="button" aria-label={t('close')} onClick={() => dialog.current?.close()}
          class="-mt-1 -mr-2 grid size-11 shrink-0 cursor-pointer place-items-center rounded-md text-body-secondary hover:bg-surface-alt hover:text-body focus-visible:outline-2 focus-visible:outline-brand-blue">
          <svg aria-hidden="true" viewBox="0 0 16 16" class="size-4" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
            <path d="M3 3l10 10M13 3L3 13" />
          </svg>
        </button>}
      </header>

      <div class="grid gap-6 px-4 pt-4 pb-6 sm:px-5">
        {detail.state === 'loading' && <p class="m-0 text-body-secondary">{t('panel_loading')}</p>}
        {/* A shared link can open before the catalogue has arrived: the photos and files come from it. */}
        {detail.state !== 'loading' && !entry && !loaded && <p class="m-0 text-body-secondary">{t('panel_loading_files')}</p>}
        {detail.state === 'error' && (
          <div class="site-alert site-alert-warning" role="alert">
            <p class="mb-0">{notFound ? t('panel_missing') : t('panel_error', { error: detail.error })}</p>
          </div>
        )}

        {entry && chipUnknown(entry, inside) && <ChipAsk model={entry.id} maker={entry.maker.id} locale={locale} t={t} />}

        {detail.state === 'ok' && detail.value.about.map((a, i) => (
          <section key={`${a.source}-${i}`} class="overflow-hidden rounded-lg border border-hairline" aria-label={sourceName(a.source)}>
            <header class="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-0.5 bg-surface-alt px-3.5 py-2 text-sm">
              <b>{sourceName(a.source)}</b>
              <span class="text-xs text-body-secondary">
                {a.translated_from ? t(`translated_from_${a.translated_from}`, { fallback: t('translated_from_other') }) : t('original')}
              </span>
            </header>
            <div class="grid gap-3 px-3.5 py-3 text-[15px]">
              {a.name && <p class="m-0 font-semibold">{a.name}</p>}
              {paragraphs(a.description).map((p, j) => <p key={j} class="m-0 max-w-[75ch]">{prose(p)}</p>)}
              {a.features && (
                <div>
                  <h3 class="mb-1 text-sm font-semibold">{t('features')}</h3>
                  <ul class="m-0 grid list-disc gap-0.5 pl-5 text-sm">
                    {lines(a.features).map((f, j) => <li key={j}>{prose(f)}</li>)}
                  </ul>
                </div>
              )}
              {a.specs.length > 0 && (
                <div>
                  {/* Two columns from sm up; on a phone each name sits over its value, so nothing is cut off. */}
                  <table class="w-full border-collapse text-[13px]">
                    <caption class="sr-only">{t('specs')}</caption>
                    <tbody>
                      {a.specs.map(([k, v], j) => (
                        <tr key={j} class="block border-t border-hairline py-1.5 align-top sm:table-row sm:py-0">
                          <th scope="row" class="block px-2 text-left font-normal text-body-secondary sm:table-cell sm:w-[32%] sm:py-1.5">{k}</th>
                          <td class="block px-2 break-words sm:table-cell sm:py-1.5">{prose(v)}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </div>
          </section>
        ))}

        {inside.length > 0 && entry && (
          <InsideBlock rows={inside} device={entry} title={title} href={href} follow={follow} locale={locale} t={t} />
        )}

        {holders.length > 0 && (
          <section aria-labelledby="board-panel-found" class="grid gap-2 rounded-md bg-surface-alt px-3 py-2.5 text-sm">
            <div class="flex flex-wrap items-center gap-2">
              <h3 id="board-panel-found" class="m-0 text-sm font-semibold">{t('found_in_title')}</h3>
            </div>
            <ul class="m-0 grid gap-1 pl-5">
              {holders.map(({ device, status }) => (
                <li key={device.id}>
                  <a href={href(device.id)} onClick={follow(device.id)} class="font-mono">{printedCode(device.model) ?? device.id}</a>
                  {subtitle(device) && <span class="text-body-secondary">: {subtitle(device)}</span>}{' '}
                  <Status status={status} t={t} />
                </li>
              ))}
            </ul>
          </section>
        )}

        {(devices.length > 0 || coupler) && (
          <section aria-labelledby="board-panel-firmware" class="grid gap-3">
            <h3 id="board-panel-firmware" class={`${HEADING} mb-0`}>{t('fw_title')}</h3>
            {coupler && <BoardCoupler build={coupler} locale={locale} t={t} />}
            {devices.map((d) => (
              <Firmware key={d.id} device={d} heading={t('fw_device', { id: d.id })} note={t('fw_device_hint', { id: d.id })} locale={locale} t={t} />
            ))}
          </section>
        )}

        {entry && detail.state === 'ok' && (detail.value.firmware?.length ?? 0) > 0 && (
          <ModelFirmware builds={detail.value.firmware ?? []} maker={entry.maker.name} makerId={entry.maker.id} locale={locale} t={t} />
        )}

        {detail.state === 'ok' && detail.value.links.length > 0 && (
          <section aria-labelledby="board-panel-links">
            <h3 id="board-panel-links" class={HEADING}>{t('links')}</h3>
            <dl class="m-0 grid grid-cols-1 gap-x-4 gap-y-1.5 text-sm sm:grid-cols-[max-content_1fr]">
              {LINK_ORDER.map((kind) => {
                const mine = detail.value.links.filter((l) => l.kind === kind);
                if (mine.length === 0) return null;
                return (
                  <Fragment key={kind}>
                    <dt class="font-mono text-xs font-medium tracking-wide text-body-secondary uppercase sm:pt-0.5">{t(`link_${kind}`)}</dt>
                    <dd class="m-0 mb-1.5 flex flex-wrap gap-x-3 gap-y-1 sm:mb-0">
                      {mine.map((l, j) => <LinkItem key={j} link={l} href={href} follow={follow} t={t} sourceName={sourceName} />)}
                    </dd>
                  </Fragment>
                );
              })}
            </dl>
          </section>
        )}

        {entry && entry.units.length > 0 && (
          <section aria-labelledby="board-panel-files" class="grid gap-4">
            <h3 id="board-panel-files" class={`${HEADING} mb-0`}>{t('files_title')}</h3>
            {ownersFirst(entry.units).map((u) => {
              const photos = unitPhotos(u.files);
              const files = unitFiles(u.files);
              const sent = sentBy(u);
              return (
                <div key={u.id} class="grid gap-2 text-sm">
                  <div class="flex flex-wrap items-baseline gap-x-3 gap-y-0.5">
                    {sent
                      ? (
                        <span>
                          <b>{t('sent_by', { who: sent.who })}</b>
                          {sent.url && <> · <a href={sent.url} target="_blank" rel="noopener" title={t('new_tab')}>{sent.label} <span aria-hidden="true">↗</span></a></>}
                        </span>
                      )
                      : <b>{t('from_source', { source: sourceName(u.source) })}</b>}
                    <LinkCertainty certainty={u.link_certainty} evidence={u.link_evidence} t={t} />
                    {u.sensor && (
                      <span class="text-body-secondary">{t('sensor')}:{' '}
                        {/* A sensor the sensor catalogue knows opens its specifications. */}
                        {sensorSlug(u.sensor)
                          ? <a class="font-mono" href={pathFor(locale, sensorHref(sensorSlug(u.sensor)!))}>{u.sensor}</a>
                          : <span class="font-mono text-body">{u.sensor}</span>}
                      </span>
                    )}
                    {(u.flash_chip || u.flash_size_mb) && (
                      <span class="text-body-secondary">{t('flash')}: <span class="font-mono text-body">
                        {[u.flash_chip, u.flash_size_mb ? `${u.flash_size_mb} MB` : null].filter(Boolean).join(', ')}
                      </span></span>
                    )}
                  </div>
                  {u.notes && <p class="m-0 text-body-secondary">{u.notes}</p>}
                  {photos.length > 0 && (
                    <div class="flex flex-wrap gap-1.5">
                      {photos.map((f) => {
                        const kind = t(`tag_${f.kind}`, { fallback: '' });
                        const tag = (f.shared ?? 0) > 1 ? [kind, t('tag_shared')].filter(Boolean).join(' · ') : kind;
                        return (
                          <Thumb key={f.url} file={f} class="h-[90px] w-[120px] rounded-md" tag={tag || undefined} gallery={gallery}
                            highlight={f.kind === 'pinout'} shared={(f.shared ?? 0) > 1} alt={photoAlt(f)} />
                        );
                      })}
                    </div>
                  )}
                  {photos.filter((f) => (f.shared ?? 0) > 1).map((f) => (
                    <SharedNote key={`shared-${f.url}`} count={f.shared ?? 0} source={sourceName(u.source)}
                      others={detail.state === 'ok' ? detail.value.shared_photos?.[u.source]?.[f.sha256 ?? ''] ?? [] : []} href={href} follow={follow} t={t} />
                  ))}
                  {files.length > 0 && (
                    <div class="grid gap-1.5">
                      {files.map((f) => (f.kind === 'uboot_env' || f.kind === 'boot_log' || f.kind === 'note'
                        ? (
                          <ConsoleView key={f.url} url={f.url} name={f.name} label={t(`kind_${f.kind}`)} lines={f.lines} t={t} query={query}
                            focusLine={focus?.file === fileKey(f.url) ? focus.ln ?? 1 : null}
                            onLine={(n) => onLine?.(fileKey(f.url), n)} />
                        )
                        : <FileRow key={f.url} file={f} locale={locale} t={t} />))}
                    </div>
                  )}
                </div>
              );
            })}
          </section>
        )}

        {(entry || loaded) && <WallCameras model={id} locale={locale} t={t} />}

        {(entry || loaded) && <OwnerReports model={id} locale={locale} t={t} />}

        {entry && (
          <div class="grid gap-3 border-t border-hairline pt-4">
            <div class="flex flex-wrap items-center justify-between gap-3">
              <SourceChips ids={entry.sources} sources={sources} />
              {!sending && (
                <p class="m-0 rounded-md bg-[#fff4e2] px-2.5 py-1.5 text-[13px] text-[#9a5b00]">
                  {t('ask')} <button type="button" class="cursor-pointer p-0 font-semibold text-inherit underline" onClick={() => setSending(true)}>
                    {t(missing ? `send_${missing}` : 'send_boot_log')}
                  </button>.
                </p>
              )}
            </div>
            {sending && <SendForm model={entry.id} kind={SEND_FOR[missing ?? 'boot_log']} locale={locale} t={t} />}
          </div>
        )}
      </div>
    </Frame>
  );
}

/**
 * What a board with no known chip asks its owner for: ipctool's output, or a
 * photo of the chip. Hikvision prints its own codes on the chips, so there a
 * boot log is asked for before a photo, and the codes have a page.
 */
export function ChipAsk({ model, maker, locale, t }: { model: string; maker?: string; locale: Locale; t: BoardsT }) {
  const [kind, setKind] = useState<SendKind | null>(null);
  const hikvision = maker === 'hikvision';
  const kinds = hikvision ? (['ipctool', 'boot_log', 'photo'] as const) : (['ipctool', 'photo'] as const);
  return (
    <section aria-labelledby="board-panel-chip" class="grid gap-2 rounded-md bg-[#fff4e2] px-3 py-2.5 text-sm">
      <h3 id="board-panel-chip" class="m-0 text-sm font-semibold">{t('chip_ask_title')}</h3>
      <p class="m-0 max-w-[75ch]">{t(hikvision ? 'chip_ask_hikvision' : 'chip_ask_text')}</p>
      <div class="flex flex-wrap items-center gap-x-3 gap-y-2">
        {kinds.map((k) => (
          <button key={k} type="button" aria-expanded={kind === k} class="site-btn site-btn-outline-primary site-btn-sm" onClick={() => setKind(kind === k ? null : k)}>
            {t(`chip_ask_${k}`)}
          </button>
        ))}
        <a href={pathFor(locale, '/cameras/report')}>{t('chip_ask_how')}</a>
        {hikvision && <a href={pathFor(locale, '/cameras/hikvision-chips')}>{t('chip_ask_codes')}</a>}
      </div>
      {kind && <SendForm key={kind} model={model} kind={kind} locale={locale} t={t} />}
    </section>
  );
}

/** What holds the panel: the page's article, or the modal dialog over the catalogue. */
function Frame({ inline, dialog, onClose, children }: {
  inline: boolean; dialog: Ref<HTMLDialogElement>; onClose: () => void; children: ComponentChildren;
}) {
  if (inline) {
    return <article aria-labelledby="board-panel-title" class="overflow-hidden rounded-lg border border-hairline bg-white text-body">{children}</article>;
  }
  return (
    <dialog ref={dialog} aria-labelledby="board-panel-title"
      class="m-auto max-h-[92vh] w-[min(980px,calc(100vw-1rem))] max-w-none overflow-y-auto overscroll-contain rounded-lg border border-hairline bg-white p-0 text-body backdrop:bg-ink/70"
      onClose={onClose}
      onClick={(e) => { if (e.target === e.currentTarget) (e.currentTarget as HTMLDialogElement).close(); }}>
      {children}
    </dialog>
  );
}

/** What a browser shows in a tab of its own rather than saving: a PDF. */
const VIEWABLE = new Set(['application/pdf']);
/** The format a file that can only be saved is in, said before it is: "DOCX", "DXF". */
const formatOf = (f: BoardFile) => f.name.includes('.') ? f.name.split('.').pop()!.toUpperCase() : null;

/**
 * A file of a unit. A PDF opens in a new tab, where every desktop browser and
 * a phone's show it; saving it is the icon beside it. Anything a browser
 * cannot show (a flash dump, a Word document, a drawing) is saved, its format
 * said first so the download is no surprise.
 */
function FileRow({ file: f, locale, t }: { file: BoardFile; locale: Locale; t: BoardsT }) {
  const label = `${t(`kind_${f.kind}`, { fallback: f.kind })} · ${f.name}`;
  const size = <span class="shrink-0 text-xs text-body-secondary tabular-nums">{formatBytes(f.bytes, locale)}</span>;
  if (VIEWABLE.has(f.mime)) {
    return (
      <div class="flex items-center justify-between gap-2">
        <a href={f.url} target="_blank" rel="noopener" title={t('new_tab')} class="min-w-0 break-all">
          {label} <span aria-hidden="true">↗</span>
        </a>
        <span class="flex shrink-0 items-center gap-1">
          {size}
          <a href={f.url} download={f.name} aria-label={t('file_download', { name: f.name })} title={t('file_download', { name: f.name })}
            class="grid size-11 place-items-center rounded-md text-body-secondary hover:bg-surface-alt hover:text-body sm:size-8">
            <svg aria-hidden="true" viewBox="0 0 16 16" class="size-4" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round">
              <path d="M8 2v8M4.5 6.5 8 10l3.5-3.5M3 13h10" />
            </svg>
          </a>
        </span>
      </div>
    );
  }
  const format = formatOf(f);
  return (
    <div class="flex items-center justify-between gap-2">
      <a href={f.url} class="min-w-0 break-all" download={f.name}>
        {format && <span class="me-1.5 rounded-sm bg-surface-alt px-1 py-px font-mono text-[11px] font-semibold text-body-secondary">{format}</span>}
        {label}
      </a>
      {size}
    </div>
  );
}

function LinkItem({ link, href, follow, t, sourceName }: {
  link: BoardLink; href: (model: string | null) => string; follow: (target: string) => (e: MouseEvent) => void;
  t: BoardsT; sourceName: (s: string) => string;
}) {
  const by = <span class="text-xs text-body-secondary"> · {sourceName(link.source)}</span>;
  if (link.target) {
    return <span><a href={href(link.target)} onClick={follow(link.target)} class="font-mono">{link.label}</a>{by}</span>;
  }
  if (link.url && link.kind === 'stock_firmware') {
    return <span><a href={link.url} download>{link.label}</a>{by}</span>;
  }
  if (link.url) {
    return (
      <span>
        <a href={link.url} target="_blank" rel="noopener" title={t('new_tab')}>{link.label} <span aria-hidden="true">↗</span></a>
        {EXTERNAL.includes(link.kind) ? null : by}
      </span>
    );
  }
  return <span class="font-mono">{link.label}{by}</span>;
}

function Status({ status, t }: { status: Inside['status']; t: BoardsT }) {
  return status === 'confirmed'
    ? <span class="whitespace-nowrap rounded px-1.5 py-px text-xs font-semibold bg-[#e3f5ec] text-[#146c3c]">{t('inside_confirmed')}</span>
    : <span class="whitespace-nowrap rounded px-1.5 py-px text-xs font-semibold bg-[#fdf1e3] text-[#8a4b00]">{t('inside_likely')}</span>;
}

/**
 * What a finished device holds: each board with its photo and why the
 * catalogue says so, marked most likely until an owner's photo confirms it,
 * and, until then, how to send that photo.
 */
function InsideBlock({ rows, device, title, href, follow, locale, t }: {
  rows: Inside[]; device: Entry; title: string; href: (model: string | null) => string;
  follow: (target: string) => (e: MouseEvent) => void; locale: Locale; t: BoardsT;
}) {
  const confirmed = rows[0].status === 'confirmed';
  const [sending, setSending] = useState(false);
  return (
    <section aria-labelledby="board-panel-inside" class="grid gap-2 rounded-md bg-surface-alt px-3 py-2.5 text-sm">
      <div class="flex flex-wrap items-center gap-2">
        <h3 id="board-panel-inside" class="m-0 text-sm font-semibold">{t('inside_title')}</h3>
        <Status status={rows[0].status} t={t} />
      </div>
      {rows.map((r) => {
        const photo = r.board ? frontPhoto(r.board) : null;
        const meta = r.board
          ? [r.board.soc_label, r.board.coverage.pinouts > 0 ? t('cov_pinout') : null, ...(r.board.devices ?? []).map((d) => d.id)].filter(Boolean).join(' · ')
          : t('inside_not_listed');
        const card = (
          <>
            {photo && <img src={photo.thumb_url ?? photo.url} alt="" loading="lazy" class="h-[66px] w-[88px] rounded bg-white object-contain" />}
            <div class="min-w-0">
              <div class="font-mono text-[15px] font-semibold">{r.code}{r.board && ' →'}</div>
              <div class="text-[13px] text-body-secondary">{meta}</div>
            </div>
          </>
        );
        const box = `grid ${photo ? 'grid-cols-[88px_1fr]' : 'grid-cols-1'} items-center gap-3 rounded-md border border-hairline bg-white p-2 text-inherit no-underline`;
        return (
          <div key={r.board?.id ?? r.code} class="grid gap-1.5">
            {r.board
              ? <a href={href(r.board.id)} onClick={follow(r.board.id)} class={`${box} hover:border-brand-blue`}>{card}</a>
              : <div class={box}>{card}</div>}
            <p class="m-0 text-[13px] text-body-secondary">
              {r.basis === 'device_id'
                ? t('inside_why_device_id', { id: r.label ?? '' })
                : <>{t(`inside_why_${r.basis}`)} <a href={r.evidence ?? undefined} class="break-all font-mono">{r.label ?? r.evidence}</a></>}
              {!confirmed && <> {t('inside_unconfirmed')}</>}
            </p>
          </div>
        );
      })}
      {!confirmed && (
        <div class="grid gap-2 border-t border-dashed border-hairline pt-2 text-[13px]">
          <p class="m-0">
            {t('inside_ask')} <button type="button" class="cursor-pointer p-0 font-semibold text-brand-blue underline" onClick={() => setSending(true)}>
              {t('inside_ask_link')}
            </button>. {t('inside_ask_after')}
          </p>
          {sending && <SendForm model={device.id} kind="photo" locale={locale} t={t} note={t('inside_issue_title', { device: `${device.maker.name} ${title}` })} />}
        </div>
      )}
    </section>
  );
}

const SHOWN_OTHERS = 3;

/**
 * Under a photo its source shows for other boards too: how many, which (the
 * first few, the rest behind a button), and that it may be another board of
 * the family.
 */
function SharedNote({ count, source, others, href, follow, t }: {
  count: number; source: string; others: { id: string; model: string | null }[];
  href: (model: string | null) => string; follow: (target: string) => (e: MouseEvent) => void; t: BoardsT;
}) {
  const [all, setAll] = useState(false);
  const shown = all ? others : others.slice(0, SHOWN_OTHERS);
  const rest = others.length - shown.length;
  const items = [
    <Fragment key="self">{t('shared_this')}</Fragment>,
    ...shown.map((o) => <a key={o.id} href={href(o.id)} onClick={follow(o.id)} class="font-mono text-[12.5px] whitespace-nowrap text-inherit">{printedCode(o.model) ?? o.id}</a>),
    ...(rest > 0 ? [<button key="more" type="button" class="p-0 text-inherit underline" onClick={() => setAll(true)}>{t('shared_more', { count: rest })}</button>] : []),
  ];
  return (
    <p class="m-0 max-w-[80ch] rounded-md bg-[#fff4e2] px-3 py-2 text-[13px] text-[#8a5200]">
      <b>{t('shared_title')}</b>{t('shared_gap')}
      {t('shared_count', { count, source })}
      {others.length > 0 && <>{t('shared_colon')}{items.map((item, i) => (
        <Fragment key={i}>{i > 0 && (i === items.length - 1 ? t('shared_and') : t('shared_sep'))}{item}</Fragment>
      ))}</>}
      {t('shared_stop')}{t('shared_gap')}{t(count === 2 ? 'shared_tail_two' : 'shared_tail')}
    </p>
  );
}
