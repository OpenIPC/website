/** What an owner wrote of their camera: its lines as typed, its own-project links as links. */
import { pieces } from '../../lib/own-links';

export default function OwnText({ text, class: cls = '' }: { text: string; class?: string }) {
  return (
    <p class={`max-w-[75ch] break-words whitespace-pre-line ${cls}`}>
      {pieces(text).map((p, i) => (p.href ? <a key={i} href={p.href} rel="nofollow ugc">{p.text}</a> : p.text))}
    </p>
  );
}
