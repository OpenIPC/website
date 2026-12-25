/**
 * The cameras on the Open Wall whose owners say they are this board (#704).
 * Nothing is rendered for a board that has none.
 */
import { useEffect, useState } from 'preact/hooks';
import type { BoardsT } from '../../lib/boards-i18n';
import { fetchBoardCameras, type WallCamera } from '../../lib/boards/api';
import { pathFor, type Locale } from '../../lib/i18n';

export default function WallCameras({ model, locale, t }: { model: string; locale: Locale; t: BoardsT }) {
  const [cameras, setCameras] = useState<WallCamera[]>([]);

  useEffect(() => {
    let live = true;
    setCameras([]);
    fetchBoardCameras(model).then((v) => live && setCameras(v.cameras)).catch(() => {});
    return () => { live = false; };
  }, [model]);

  if (cameras.length === 0) return null;
  return (
    <section aria-labelledby="board-panel-wall" class="grid gap-2 text-sm">
      <h3 id="board-panel-wall" class="m-0 text-base font-semibold">{t('on_wall_title')}</h3>
      <ul class="m-0 grid gap-1 pl-5">
        {cameras.map((c) => {
          const hardware = [c.soc, c.sensor].filter(Boolean).join(' + ').toUpperCase();
          return (
            <li key={c.camera}>
              <a href={pathFor(locale, `/open-wall/camera/${c.camera}`)}>{c.caption || hardware || c.camera}</a>
              {c.caption && hardware && <span class="text-body-secondary"> · {hardware}</span>}
            </li>
          );
        })}
      </ul>
    </section>
  );
}
