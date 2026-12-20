/**
 * Whether the browser showing a report is signed in to the Club as one of
 * OpenIPC's maintainers, who may download any file of it -- a private backup
 * too -- at /api/v1/club/reports/{id}/files/{position} (internal/club). A
 * visitor who never signed in is not asked: the page stays without a cookie.
 */
import { useEffect, useState } from 'preact/hooks';
import { CHANGED, FLAG, fetchMe, remembered, type Member } from '../../lib/club';

export function useMaintainer(): boolean {
  const [maintainer, setMaintainer] = useState(false);
  useEffect(() => {
    let live = true;
    const ask = () => {
      if (!remembered()) { setMaintainer(false); return; }
      fetchMe().then((me) => live && setMaintainer(!!me.member?.maintainer)).catch(() => {});
    };
    // A sign-in or out on this page (the header, the Telegram sheet) is
    // announced; one in another tab changes the flag.
    const follow = (e: Event) => setMaintainer(!!(e as CustomEvent<Member | null>).detail?.maintainer);
    const other = (e: StorageEvent) => { if (e.key === FLAG || e.key === null) ask(); };
    window.addEventListener(CHANGED, follow);
    window.addEventListener('storage', other);
    ask();
    return () => {
      live = false;
      window.removeEventListener(CHANGED, follow);
      window.removeEventListener('storage', other);
    };
  }, []);
  return maintainer;
}

/** A report's file as stored, for its sender and the maintainers. */
export const storedFileUrl = (id: string, position: number) => `/api/v1/club/reports/${id}/files/${position}`;
