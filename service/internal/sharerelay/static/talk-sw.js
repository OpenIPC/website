// The talk window's service worker (talk.js): network first, so a deploy
// reaches the next open, and the last complete copy when this site cannot be
// reached -- a camera network with no Internet still gets the window it had.
// Only the talk host registers it, and only for its own page and files.
//
// The network gets NET_WAIT_MS; then the kept copy answers.
//
// A copy is the page and the versioned script and style it names, kept as a
// set. The set is fetched whole when the worker installs, which covers the
// very first visit (its own page loaded before the worker existed). It is
// fetched again after every page that loads from the network. A version's
// files replace the previous version's only once all of them are stored.
// Assets are never cached one at a time, so a late answer for an old page
// cannot evict the new one's files.
const CACHE = 'mj-talk';
// How long the network gets before the kept copy answers. A network that is
// down often does not refuse, it just never answers (a resolver or a route
// that times out), and a window that waits for that opens a minute late.
const NET_WAIT_MS = 3000;
const ASSET = /\/__share\/v\/[0-9a-f]+\/talk\.(?:js|css)/g;
const VERSIONED = /^\/__share\/v\/([0-9a-f]+)\//;

self.addEventListener('install', (e) => e.waitUntil(keepCopy().catch(() => {}).then(() => self.skipWaiting())));
self.addEventListener('activate', (e) => e.waitUntil(self.clients.claim()));

self.addEventListener('fetch', (e) => {
  const u = new URL(e.request.url);
  if (e.request.method !== 'GET' || u.origin !== self.location.origin) return;
  if (e.request.mode === 'navigate') {
    const net = fetch(e.request);
    // A page that loaded from the network refreshes the kept copy.
    e.waitUntil(net.then((r) => (r.ok ? keepCopy() : null)).catch(() => {}));
    e.respondWith(firstOf(net, '/'));
    return;
  }
  if (!u.pathname.startsWith('/__share/')) return;
  e.respondWith(firstOf(fetch(e.request), u.pathname));
});

// The network's answer if it is a good one and comes in time, else the kept
// copy, else whatever the network says in the end.
function firstOf(net, path) {
  return new Promise((resolve) => {
    let done = false;
    const answer = (r) => { if (!done && r) { done = true; resolve(r); } };
    const kept = fromCache(path).catch(() => null);
    const timer = setTimeout(() => kept.then(answer), NET_WAIT_MS);
    net.then((r) => {
      if (r.ok) { clearTimeout(timer); answer(r); return; }
      kept.then((c) => { clearTimeout(timer); answer(c || r); });
    }, () => kept.then((c) => { clearTimeout(timer); answer(c || Response.error()); }));
  });
}

function fromCache(path) {
  return caches.open(CACHE).then((c) => c.match(path, { ignoreSearch: true }));
}

// The page and what it names, all or nothing.
async function keepCopy() {
  const page = await fetch('/', { cache: 'no-store' });
  if (!page.ok) return;
  const html = await page.clone().text();
  const assets = [...new Set(html.match(ASSET) || [])];
  const versions = new Set(assets.map((a) => VERSIONED.exec(a)[1]));
  if (assets.length < 2 || versions.size !== 1) return;
  const got = await Promise.all(assets.map((a) => fetch(a, { cache: 'no-store' })));
  if (got.some((r) => !r.ok)) return;
  const c = await caches.open(CACHE);
  await Promise.all(assets.map((a, i) => c.put(a, got[i])));
  await c.put('/', page);
  const keep = [...versions][0];
  for (const k of await c.keys()) {
    const v = VERSIONED.exec(new URL(k.url).pathname);
    if (v && v[1] !== keep) await c.delete(k);
  }
}
