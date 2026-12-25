/**
 * What a member says about a camera of theirs on its Open Wall page (#704):
 * a text, and which board of the catalogue it is, picked rather than typed so
 * that the two pages can link to each other. The catalogue is fetched only
 * when the member goes to pick.
 */
import { useState } from 'preact/hooks';
import type { BoardsT } from '../../lib/boards-i18n';
import { fetchBoards } from '../../lib/boards/api';
import { entries, heading, matchBoards, type Entry } from '../../lib/boards/model';
import { boardPath } from '../../lib/boards/shell';
import { MAX_ABOUT, describeCamera, type Camera } from '../../lib/club';
import { pathFor, type Locale } from '../../lib/i18n';
import { hasForeignLink } from '../../lib/own-links';
import OwnText from '../wall/OwnText';

const field = 'w-full rounded-md border border-hairline bg-white px-2.5 py-1.5 text-sm text-body';
const SHOWN = 8;

const nameOf = (m: Entry) => [m.maker.name, heading(m).text].filter(Boolean).join(' ');

/** Boards by their code or name, or by the maker's name and then those. */
export function pickBoards(all: Entry[], q: string): Entry[] {
  const found = matchBoards(all, q);
  const [maker, ...rest] = q.trim().toLowerCase().split(/\s+/);
  if (found.length > 0 || !maker) return found;
  const theirs = all.filter((m) => [m.maker.name, ...(m.maker.aliases ?? [])].some((n) => n.toLowerCase().startsWith(maker)));
  return rest.length > 0 ? matchBoards(theirs, rest.join(' ')) : theirs;
}

export default function CameraAbout({ cam, locale, t, onChange }: { cam: Camera; locale: Locale; t: BoardsT; onChange: () => void }) {
  const [editing, setEditing] = useState(false);
  const { text = '', board } = cam.about;
  if (editing) return <Editor cam={cam} locale={locale} t={t} onDone={(saved) => { setEditing(false); if (saved) onChange(); }} />;
  return (
    <div class="grid gap-1 text-[13px]">
      {cam.about_hidden && (
        <p class="m-0 rounded-md bg-[#fff4e2] px-3 py-2 text-[#8a4b00]" role="note">{t('club.about_hidden', { reason: cam.about_hidden })}</p>
      )}
      {text && <OwnText text={text} class="m-0" />}
      {board && <div>{t('club.about_board')}: <a href={pathFor(locale, boardPath(board.id))}>{board.name}</a></div>}
      <button type="button" class="w-fit cursor-pointer p-0 text-brand-blue underline" onClick={() => setEditing(true)}>
        {t(text || board ? 'club.about_edit' : 'club.about_add')}
      </button>
    </div>
  );
}

function Editor({ cam, locale, t, onDone }: { cam: Camera; locale: Locale; t: BoardsT; onDone: (saved: boolean) => void }) {
  const [text, setText] = useState(cam.about.text ?? '');
  const [board, setBoard] = useState(cam.about.board ?? null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const save = (e: Event) => {
    e.preventDefault();
    if (hasForeignLink(text)) {
      setError(t('club.about_links'));
      return;
    }
    setBusy(true);
    setError(null);
    describeCamera(cam.token, text, board?.id ?? '')
      .then(() => onDone(true))
      .catch((err: Error) => { setError(t('club.add_failed', { error: err.message })); setBusy(false); });
  };
  return (
    <form class="grid gap-2.5 rounded-md border border-hairline bg-surface-alt p-3 text-[13px]" onSubmit={save}>
      <p class="m-0 rounded-md bg-[#fff4e2] px-3 py-2 text-[#8a4b00]" role="note">{t('club.about_public')}</p>
      <label class="grid gap-1 text-body-secondary">{t('club.about_text')}
        <textarea value={text} maxLength={MAX_ABOUT} rows={4} class={`${field} resize-y`}
          onInput={(e) => setText((e.target as HTMLTextAreaElement).value)} />
      </label>
      <p class="m-0 flex justify-between gap-3 text-[12px] text-body-secondary">
        <span>{t('club.about_links')}</span><span class="tabular-nums">{text.length}/{MAX_ABOUT}</span>
      </p>
      {board
        ? (
          <p class="m-0">{t('club.about_board')}: <b>{board.name}</b>{' '}
            <button type="button" class="cursor-pointer p-0 text-brand-blue underline" onClick={() => setBoard(null)}>{t('club.about_board_clear')}</button>
          </p>
        )
        : <BoardPicker locale={locale} t={t} onPick={(m) => setBoard({ id: m.id, name: nameOf(m) })} />}
      {error && <p class="m-0 text-[#a3262e]" role="alert">{error}</p>}
      <div class="flex gap-2">
        <button type="submit" disabled={busy} class="site-btn site-btn-primary site-btn-sm disabled:opacity-55">{t('club.about_save')}</button>
        <button type="button" class="cursor-pointer p-0 text-body-secondary underline" onClick={() => onDone(false)}>{t('club.confirm_cancel')}</button>
      </div>
    </form>
  );
}

function BoardPicker({ locale, t, onPick }: { locale: Locale; t: BoardsT; onPick: (m: Entry) => void }) {
  const [all, setAll] = useState<Entry[] | null>(null);
  const [failed, setFailed] = useState(false);
  const [q, setQ] = useState('');
  const load = () => {
    if (all) return;
    setFailed(false);
    fetchBoards(locale).then((f) => setAll(entries(f))).catch(() => setFailed(true));
  };
  const found = all && q.trim() ? pickBoards(all, q) : [];
  return (
    <div class="grid gap-1">
      <label class="grid gap-1 text-body-secondary">{t('club.about_board_find')}
        <input type="search" value={q} class={field} autocomplete="off" onFocus={load}
          onInput={(e) => { load(); setQ((e.target as HTMLInputElement).value); }}
          onKeyDown={(e) => { if (e.key === 'Enter') e.preventDefault(); }} />
      </label>
      {failed && <p class="m-0 text-[#a3262e]" role="alert">{t('club.about_board_failed')}</p>}
      {all && q.trim() && found.length === 0 && <p class="m-0 text-body-secondary" role="status">{t('club.about_board_none')}</p>}
      {found.length > 0 && (
        <ul class="m-0 grid list-none gap-0.5 rounded-md border border-hairline bg-white p-1">
          {found.slice(0, SHOWN).map((m) => (
            <li key={m.id}>
              <button type="button" class="w-full cursor-pointer rounded px-2 py-1 text-left hover:bg-surface-alt" onClick={() => onPick(m)}>
                {nameOf(m)} {m.soc_label && <span class="font-mono text-[12px] text-body-secondary">{m.soc_label}</span>}
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
