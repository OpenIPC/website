/**
 * The links a camera owner's text may carry: the project's site and its
 * GitHub, and nothing else (#704). The service refuses any other when the
 * text is saved (service/internal/wallstars/about.go); this decides again
 * before anything becomes a link.
 */
const LINK = /[a-z][a-z0-9+.-]*:\/\/\S*|\bwww\.\S*/gi;
const TRAILING = /[.,;:!?)\]}'"»]+$/;

function own(link: string): string | null {
  if (!/^https:\/\//i.test(link) || link.includes('\\')) return null;
  let u: URL;
  try { u = new URL(link); } catch { return null; }
  if (u.username || u.password) return null;
  if (u.host === 'openipc.org' || u.host === 'openipc.ru') return u.href;
  return u.host === 'github.com' && /^\/openipc(\/|$)/i.test(u.pathname) ? u.href : null;
}

export interface Piece { text: string; href?: string }

/** The text in pieces, those that are allowed links with where they go. */
export function pieces(text: string): Piece[] {
  const out: Piece[] = [];
  let at = 0;
  for (const m of text.matchAll(LINK)) {
    const link = m[0].replace(TRAILING, '');
    const href = own(link);
    if (!href) continue;
    if (m.index > at) out.push({ text: text.slice(at, m.index) });
    out.push({ text: link, href });
    at = m.index + link.length;
  }
  if (at < text.length) out.push({ text: text.slice(at) });
  return out;
}

/** Whether the text holds a link the service will refuse. */
export function hasForeignLink(text: string): boolean {
  return [...text.matchAll(LINK)].some((m) => !own(m[0].replace(TRAILING, '')));
}
