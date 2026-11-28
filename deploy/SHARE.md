# Camera sharing links: share.openipc.cloud

The `share` role (`openipc serve --role share`, :3004 prod / :3014 dev) is the
signalling relay and the page behind links like
`https://<id>.share.openipc.cloud/#<secret>`. Cameras dial
`wss://share.openipc.cloud/__share/device`.

**Why these names, and why they point at the openipc.kz host.** Some
providers -- Russia's among them -- filter openipc.org's addresses, so a
guest behind one could not open a link served from here, and a camera behind
one could not register a share. The openipc.kz host (194.238.42.216) is
reachable from both sides, so the share names point there.

**The relay runs there too.** Pages and cameras both come in through that
host's nginx. With the relay on the origin, every signalling message crossed
to it and back -- 58 ms each way, twice for an offer and its answer. So the
share role runs on the openipc.kz host as a systemd service on
127.0.0.1:3004 (`mirrors/kz/share-relay/`), and its nginx passes the share
names to it. There is still **one** relay: it keeps its registry in memory,
and a second one answering the same names would split cameras from their
guests. The origin keeps its share role and its door-closed vhost as the
way back, but the share names no longer reach it. Only signalling takes this
path -- a session's traffic goes peer to peer, or through a TURN relay
(below).

`deploy.sh` still deploys the origin's share role with the other two. The
relay that serves the names is installed separately, and what neither can do
on its own is give it a name. In order:

1. **DNS.** `share.openipc.cloud` and `*.share.openipc.cloud`, A records to
   194.238.42.216, in the Hetzner zone `openipc.cloud`.

2. **Certificate.** One wildcard, `share.openipc.cloud` + `*.share.openipc.cloud`,
   issued here, in `/var/lib/dehydrated/certs/share.openipc.cloud/`. HTTP-01
   cannot issue a wildcard, so this one certificate uses DNS-01 and the others
   keep HTTP-01:
   - `/etc/dehydrated/domains.txt` lists `share.openipc.cloud *.share.openipc.cloud`;
   - `/var/lib/dehydrated/certs/share.openipc.cloud/config` sets
     `CHALLENGETYPE="dns-01"` for it alone;
   - `/etc/dehydrated/hook.sh` (`deploy/dehydrated/`) hands
     `deploy_challenge`/`clean_challenge` for those two names to
     `/etc/dehydrated/hetzner-dns01.py`, which adds the `_acme-challenge.share`
     TXT value through the Hetzner Cloud API, waits for every authoritative
     nameserver to serve it, and removes it afterwards;
   - the API token is `/etc/dehydrated/hetzner-dns.token` (0600, root).

   The nightly `dehydrated -c -g` renews it with the rest. The chain must end
   in ISRG Root X1 or X2: cameras pin those two and nothing else.

   The openipc.kz host needs the same certificate and keeps no DNS token by
   design (its `install-tls.sh` says why), so `hook.sh` hands the pair over on
   every run -- `deploy_cert` and the nightly `unchanged_cert` alike, so a
   failed hand-over is retried the next night -- as a tar over ssh with
   `/root/.ssh/share-cert-push`. Its authorized_keys entry there is
   `restrict,command="sudo -n /usr/local/sbin/install-share-cert"`, and that
   installer (`mirrors/kz/share-cert/`) accepts exactly two regular files,
   checks that they are a pair naming the wildcard and chaining to a trusted
   root, leaves a pair it already has alone, and swaps both files together,
   restoring the previous pair if nginx will not take the new one.

3. **The vhosts.** There,
   `deploy/nginx/mirrors/kz/sites-available/cloud.openipc.share`, with that
   directory's `push.sh --apply`: it serves the share names with the wildcard
   and passes them to the relay on 127.0.0.1:3004, with the reader's Host (the
   relay reads the share id from it) and X-Real-IP (its per-address limits
   read it). Here, `deploy/nginx/sites-available/cloud.openipc.share`, with
   `deploy/push-nginx.sh --apply`: the standby that answers the share names
   from the openipc.kz host alone, for the way back.

4. **The relay**, with `deploy/nginx/mirrors/kz/share-relay/install.sh <sha>`:
   - It takes the static binary out of the release image and runs it there
     under systemd, keeping the previous version to roll back to
     (`install.sh rollback`).
   - Its settings are the `SHARE_*` lines of the production env file, copied
     over the first time; `KZ_SHARE_ENV_REFRESH=1` copies them again after
     one changes.
   - **Run it for every release that changes `service/internal/sharerelay`:**
     `openipc-deploy prod <sha>` updates only the origin's standby.
   - The first time, and whenever cameras must move from one relay to the
     other, restart the relay they are leaving. A camera holds its socket
     through the old path until it drops, and reconnects to wherever the
     names now go within its 1 s backoff.

5. **Check.**
   - `curl -s https://share.openipc.cloud/__share/ice` answers the ICE list
     (STUN only: TURN is for a live share's own host).
   - `curl -si https://share.openipc.cloud/__share/device` answers 426 (a
     WebSocket is expected).
   - `install.sh status` answers from the relay itself.
   - Then share a camera from its WebUI and open the link from another
     network.

**The way back.** Point `share_relay` in the openipc.kz vhost at
`openipc.org:443`, with the `proxy_ssl_*` checks git history has for it, and
apply it with `push.sh --apply`. Then restart the openipc.kz relay so cameras
move over.

## The talk window: talk.share.openipc.cloud

The same role serves one more page, on a host of its own: the window a
camera's plain-HTTP Live page opens for Talk (OpenIPC/majestic-webui#762). A
browser gives a microphone only to a secure page, and most cameras have no
certificate. A popup is a top-level window, so this one is a secure context
whatever opened it. It holds the microphone and a sound-only WebRTC session
with the camera. The camera's page carries that session's signalling over its
own `/ws/webrtc` socket, in `postMessage` frames, and the audio goes straight
to the camera on the local network. Nothing of a talk session passes through
this host: it serves the page and nothing else. `static/talk.js` has the
message table and the reasoning.

- **Nothing to set up.** `*.share.openipc.cloud` already has the DNS name and
  the wildcard certificate, and both vhosts pass every name in it to the relay
  with its Host. `talkHost` in `server.go` answers `/` on `talk.` with the
  window and 404s every other page path, so no camera page a share carries
  opens under that name.
- **Its policy is its own** (`talkCSP`): its script, style and service worker
  only, no inline script, and no connection anywhere, this site included.
  It is not frameable, and the microphone is for that page alone. It has **no
  opener policy**, because the window is useless cut off from the camera page
  that carries its signalling.
- **The audio stays on the local network.** The peer connection gets no ICE
  servers, and every camera candidate off a private, link-local, CGNAT or ULA
  address is dropped, trickled or written into the answer alike. Any http://
  page can open the window, so this is what stops it being a microphone for
  them.
- **A camera with no Internet** still gets the window it last had:
  `talk-sw.js` keeps the last copy fetched, network first.
- **Check:**
  - `curl -sI https://talk.share.openipc.cloud/` answers 200 with the talk policy.
  - `curl -so /dev/null -w '%{http_code}' https://talk.share.openipc.cloud/cgi-bin/live.cgi` answers 404.
  - Then press Talk on an http:// camera's Live page.

## Settings

In `/srv/www/.env.go-<env>`, all optional:

| Variable | Default | |
|---|---|---|
| `SHARE_ORIGINS` | `*.share.openipc.cloud` | Hosts a page's signalling socket may come from. |
| `SHARE_STUN_URLS` | `stun:stun.cloudflare.com:3478` | Given to the page. Prod: `stun:openipc.kz:3478` first -- Cloudflare is throttled in places. |
| `SHARE_TURN_URLS` | none | TURN for guests whose network and the camera's cannot meet directly. |
| `SHARE_TURN_SECRET` | none | coturn's `static-auth-secret`; credentials are minted per page (TURN REST). |

Without TURN a guest whose network blocks UDP, or two ends that both sit
behind address-per-destination NATs (mobile carriers, some offices), cannot
connect; everything else goes peer to peer. The camera itself needs no TURN:
it reaches whatever relay the page allocates with ordinary outbound UDP.

## TURN

coturn runs on the three hosts behind openipc.org, openipc.kz and openipc.ru,
each on UDP and TCP 3478 with relay ports 49160-49999, all holding the same
secret:

```
SHARE_TURN_URLS=turn:openipc.kz:3478?transport=udp,turn:openipc.ru:3478?transport=udp,turn:openipc.org:3478?transport=udp,turn:openipc.kz:3478?transport=tcp,turn:openipc.ru:3478?transport=tcp,turn:openipc.org:3478?transport=tcp
```

The page is given every URL and ICE keeps whichever relay works -- Chrome
prefers them in the order given, so openipc.kz, reachable from everywhere,
comes first. A direct path, when there is one, still wins over all of them.

**Credentials.** `/__share/ice` issues a TURN credential only to a page that
sends the share's relay token (`X-Share-Token`, derived from the link's
secret; the share id alone is in the host name and proves nothing) for a
share a camera is serving right now, and it expires five minutes later, named
`<expiry>:<share id>` so coturn's log says whose relay it was. coturn checks
it when the page allocates; an allocation it granted lives on for as long as
the page refreshes it, so a session outlasts its credential. A credential
copied out of a page is worth minutes of relay, not the link's lifetime.

**What a relay may reach.** Only the Internet: `deploy/turn/turnserver.conf`
denies every private, loopback, link-local and multicast range, and the host's
own address, as a peer. TCP relaying is off -- the camera end is always UDP.

**Install or update** with `deploy/turn/install.sh`, the secret in a file:

```
TURN_SECRET_FILE=~/turn.secret deploy/turn/install.sh 37.27.251.71 -p 35242 root@openipc.org
TURN_SECRET_FILE=~/turn.secret deploy/turn/install.sh 194.238.42.216 ubuntu@194.238.42.216
TURN_SECRET_FILE=~/turn.secret TURN_DOCKER=1 deploy/turn/install.sh 194.58.109.202 -p 35242 root@194.58.109.202
```

openipc.ru's host is shared with other sites, so coturn runs there as the
upstream image (`coturn-share`, host network) and leaves its packages alone.
Rotating the secret means all three hosts and `SHARE_TURN_SECRET`, then a
restart of the share role. Restarting coturn drops the sessions it is
relaying at that moment; direct ones are untouched.

**Check** a host without a browser, from any other one, with a credential
minted from the secret: `turnutils_uclient -e <public echo peer> -u <user> -w
<pass> <host>` answers with the round trip, and an expired credential must be
refused. In a browser, `#<secret>&relay` on a share link forces the page to use
a relay, and Diagnostics shows which one it took.

## What the relay holds

Nothing that outlives a socket, and nothing secret: which camera socket
registered which share id, until the share expires or the socket closes. The
share's secret never reaches it -- the page and the camera prove it to each
other over their own DTLS connection. A restart costs every camera one
reconnect (1 s, backing off to 2 min).

It does keep a record, in its journal (`journalctl -u openipc-share` on the
openipc.kz host), and that record is what answers a guest's report:

- `share: registered`: a camera put a link up. The camera's address, the
  link's end, and what the camera says it is, when its majestic says:
  `cam_soc`, `cam_sensor`, `cam_ram_mb`, `cam_majestic`, `cam_firmware`.
- `share: session`: one guest's attempt, written once when its setup ends.
  - The outcome: `refused` by the relay, `connected`, `error` / `busy` /
    `closed` from the camera, `no-answer`, `page-left`, or `relay-closed`.
  - The reason as the camera gave it, and how long it took.
  - The guest's address and browser.
  - How many other guests the camera was holding at that moment.
  - The camera's `detail`: what it was holding when it refused, from a
    majestic that sends it.
- `share: page said`: a guest's page that could not connect sends its
  verdict (where it stopped, the sentence shown, the path) under its session.
  Some refusals travel inside the encrypted link and never pass the relay:
  the camera's REFUSED frame, a key proof that does not verify. For those,
  the relay's own record says only `page-left`, and this says why. It is
  capped at 32 per share, and accepted only from the share's own page.
- `share: ended`: the link came down, revoked or expired.

## When a guest cannot connect

The failure screen shows the page's verdict before anything that scrolls, so
a screenshot of it is enough:

- Stopped at: the browser, the relay, the network, or the camera, before or
  after the encrypted link was up.
- Path: how far ICE got, and with which candidates.
- Browser.
- Ref: `<share>/<session> · hh:mm:ssZ`.

The ref finds the rest:

    deploy/share-why.sh 030c071fede86fb8/3f2a9c0e1b7d4a55

That prints the share's registration, with what the camera is, then that
attempt: what the camera said, the guest's browser, who else was on the
camera, and the camera's `detail`. Pass the share alone for every attempt on
the link. `SINCE="-30 days"` looks further back.

The camera's own facts and counts stay in this record, and are never shown to
the guest, who holds only the link.
