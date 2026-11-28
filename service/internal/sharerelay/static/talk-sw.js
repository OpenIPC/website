// The talk window's service worker (talk.js): network first, so a deploy
// reaches the next open, and the last copy fetched when this site cannot be
// reached -- a camera network with no Internet still gets the window it had.
// Only the talk host registers it, and only for its own page and files.
const CACHE = 'mj-talk';
const VERSIONED = /^\/__share\/v\/([0-9a-f]+)\//;

self.addEventListener('install', () => self.skipWaiting());
self.addEventListener('activate', (e) => e.waitUntil(self.clients.claim()));

self.addEventListener('fetch', (e) => {
  const u = new URL(e.request.url);
  if (e.request.method !== 'GET' || u.origin !== self.location.origin) return;
  if (e.request.mode !== 'navigate' && !u.pathname.startsWith('/__share/')) return;
  e.respondWith(fetch(e.request).then((r) => {
    if (r.ok) e.waitUntil(keep(e.request, r.clone(), u));
    return r;
  }, () => caches.match(e.request, { ignoreSearch: true }).then((r) => r || Response.error())));
});

// One version's files at a time: keeping a new one drops the others.
async function keep(req, res, u) {
  const c = await caches.open(CACHE);
  await c.put(req, res);
  const v = VERSIONED.exec(u.pathname);
  if (!v) return;
  for (const k of await c.keys()) {
    const kv = VERSIONED.exec(new URL(k.url).pathname);
    if (kv && kv[1] !== v[1]) await c.delete(k);
  }
}
