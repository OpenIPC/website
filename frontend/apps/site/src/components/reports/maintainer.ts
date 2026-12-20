/**
 * Whether the browser showing a report is signed in to the Club as one of
 * OpenIPC's maintainers, who may download any file of it -- a private backup
 * too -- at /api/v1/club/reports/{id}/files/{position} (internal/club). A
 * visitor who never signed in is not asked: the page stays without a cookie.
 */
import { useEffect, useState } from 'preact/hooks';
import { fetchMe, remembered } from '../../lib/club';

export function useMaintainer(): boolean {
  const [maintainer, setMaintainer] = useState(false);
  useEffect(() => {
    if (!remembered()) return;
    let live = true;
    fetchMe().then((me) => live && setMaintainer(!!me.member?.maintainer)).catch(() => {});
    return () => { live = false; };
  }, []);
  return maintainer;
}

/** A report's file as stored, for its sender and the maintainers. */
export const storedFileUrl = (id: string, position: number) => `/api/v1/club/reports/${id}/files/${position}`;
