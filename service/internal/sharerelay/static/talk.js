// Talk for a camera served over plain HTTP (OpenIPC/majestic-webui#762).
//
// A browser gives a microphone only to a secure page, and most cameras have
// no certificate: on their own http:// Live page the Talk button can never
// work. The camera's page opens this one instead, as a popup. A popup is a
// window of its own, so it is a secure context whatever opened it. It holds
// the microphone and the peer connection; the camera's page only carries the
// session's signalling, over the WebSocket it already has, in postMessage
// frames:
//
//   this -> opener   {ns, t:'hello'}          until the opener answers
//   opener -> this   {ns, t:'camera', name}   the opener's origin is the camera
//   this -> opener   {ns, t:'open', sid}      a fresh /ws/webrtc socket, please
//   opener -> this   {ns, t:'up', sid} / {ns, t:'down', sid}
//   this -> opener   {ns, t:'send', data}     a text frame for the camera
//   opener -> this   {ns, t:'recv', sid, data} a text frame from it
//
// sid is this window's session number. The opener sends it back with every
// word about that socket, so a late reply from a socket this window has
// moved past cannot land in the session that replaced it. The opener forwards
// only an offer with one audio section, and candidates.
//   this -> opener   {ns, t:'state', s, why}  asking | live | on | off
//   opener -> this   {ns, t:'stop'}           the Talk button was turned off
//
// The media goes from this window straight to the camera. Nothing of it,
// and nothing of the signalling, passes through this site.
//
// What it refuses, and why:
//
//  * To be a microphone for any page that opens it. Any http:// page can open
//    this window, and a granted microphone is remembered for this origin.
//    The peer connection therefore gets no STUN or TURN servers, and keeps
//    only the remote candidates on a private, link-local, CGNAT or ULA
//    address. The camera never connects toward the browser on its own: a
//    session with every candidate dropped stays unconnected. So the voice can
//    only reach a device on the user's own network. On top of that, the
//    first session with a camera starts only on a click in this window,
//    which names the page that asked.
//  * To wait silently on the local-network permission. Chrome has a
//    permission for a public page reaching a private address, and its
//    WebRTC variant is coming. Measured in Chrome 158 with that check
//    forced on: ICE stays 'new' for ever while the prompt is unanswered or
//    refused, and nothing in the peer connection reports it. A grant that
//    comes late does not revive the session that was waiting. So the
//    permission is watched: a refusal is said in words, and a grant starts
//    a fresh session.
//  * To play the camera's sound. The camera takes a microphone only on a
//    two-way audio section, so it sends its own audio here too. Listening
//    stays the camera page's own control, and this window plays nothing.
(function () {
  'use strict';

  const NS = 'mj-talk/1';
  const TRUSTED_KEY = 'mj-talk-trusted';
  // How long a session may take to connect before it is said to have
  // failed; longer while the browser may be showing its local-network prompt.
  const CONNECT_MS = 15000;
  const PROMPT_MS = 60000;
  const LNA_DENIED = 'this browser refused the window access to devices on your local network';

  const $ = (id) => document.getElementById(id);
  const op = window.opener;

  // ---- addresses --------------------------------------------------------

  function ipv4(h) {
    const m = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(h);
    if (!m) return null;
    const o = m.slice(1).map(Number);
    return o.every((x) => x <= 255) ? o : null;
  }
  // 10/8, 172.16/12, 192.168/16, 169.254/16, and 100.64/10, where Tailscale
  // and carriers put addresses that are still the user's own network.
  function localV4(o) {
    const a = o[0], b = o[1];
    return a === 10 || (a === 172 && b >= 16 && b <= 31) || (a === 192 && b === 168) ||
      (a === 169 && b === 254) || (a === 100 && b >= 64 && b <= 127);
  }
  // fc00::/7 (ULA) and fe80::/10 (link-local).
  function localV6(h) {
    h = h.toLowerCase();
    return /^f[cd][0-9a-f]{0,2}:/.test(h) || /^fe[89ab][0-9a-f]?:/.test(h);
  }
  function localAddress(addr) {
    if (!addr) return false;
    const v4 = ipv4(addr);
    if (v4) return localV4(v4);
    return addr.includes(':') && localV6(addr);
  }
  // The page that opened this is the camera. One at a public address
  // literal is not a camera on this network. A name may be anything, and the
  // candidates decide.
  function plausibleCamera(origin) {
    let u;
    try { u = new URL(origin); } catch (e) { return false; }
    if (u.protocol !== 'http:' && u.protocol !== 'https:') return false;
    if (u.origin === location.origin) return false;
    const h = u.hostname.replace(/^\[|\]$/g, '');
    const v4 = ipv4(h);
    if (v4) return localV4(v4);
    if (h.includes(':')) return localV6(h);
    return true;
  }

  // ---- what this window shows -------------------------------------------

  function say(text, cls) {
    const s = $('status');
    s.textContent = text ? text.charAt(0).toUpperCase() + text.slice(1) : '';
    s.className = cls || '';
  }
  function buttons() {
    const running = state === 'asking' || state === 'live' || state === 'on';
    $('start').hidden = !peer || running;
    $('start').textContent = state === 'off' ? 'Talk again' : 'Start talking';
    $('stop').hidden = !running;
    $('forget-row').hidden = !(peer && trusted(peer));
  }

  function trustedList() {
    try { const v = JSON.parse(localStorage.getItem(TRUSTED_KEY) || '[]'); return Array.isArray(v) ? v : []; } catch (e) { return []; }
  }
  function trusted(origin) { return trustedList().includes(origin); }
  function remember(origin) {
    const v = trustedList().filter((o) => o !== origin);
    v.unshift(origin);
    try { localStorage.setItem(TRUSTED_KEY, JSON.stringify(v.slice(0, 32))); } catch (e) { /* this session only */ }
  }
  function forget(origin) {
    try { localStorage.setItem(TRUSTED_KEY, JSON.stringify(trustedList().filter((o) => o !== origin))); } catch (e) { /* nothing kept */ }
  }

  // ---- the session ------------------------------------------------------

  let peer = null;      // the opener's origin, from its first word
  let state = 'idle';   // idle | asking | live | on | off
  let mic = null, pc = null, timer = null;
  let answered = false, pending = [];
  // Every socket and peer connection pair is one session; a reply or an
  // event from one this window has moved past is dropped.
  let session = 0;
  let lna = null;       // the local-network permission, where the browser has one

  function post(m) {
    try { op.postMessage(Object.assign({ ns: NS }, m), peer || '*'); } catch (e) { /* the opener is gone */ }
  }
  function setState(s, why) {
    state = s;
    post({ t: 'state', s: s, why: why || '' });
    buttons();
  }
  function send(req, data) { post({ t: 'send', data: JSON.stringify({ req: req, data: data }) }); }

  function closePeer() {
    if (pc) { try { pc.close(); } catch (e) { /* closed */ } pc = null; }
    answered = false;
    pending = [];
  }

  // Every ending goes through here, with the reason the camera's page shows
  // under its Talk button.
  function finish(why) {
    clearTimeout(timer);
    session++;
    closePeer();
    if (mic) { mic.onended = null; try { mic.stop(); } catch (e) { /* stopped */ } mic = null; }
    if (state === 'idle' || state === 'off') return;
    setState('off', why);
    say(why || 'Stopped.', why ? 'bad' : '');
  }

  async function start() {
    if (!peer || state === 'asking' || state === 'live' || state === 'on') return;
    setState('asking');
    say('Asking for the microphone…');
    let track;
    try {
      const s = await navigator.mediaDevices.getUserMedia({ audio: { echoCancellation: true, noiseSuppression: true } });
      track = s.getAudioTracks()[0];
    } catch (e) {
      const n = e && e.name;
      finish(n === 'NotAllowedError' ? 'permission refused'
        : n === 'NotFoundError' ? 'no microphone available' : 'the microphone could not be opened');
      return;
    }
    // Stopped while the prompt was up.
    if (state !== 'asking') { track.stop(); return; }
    mic = track;
    mic.onended = () => finish('the microphone stopped');
    if (lna && lna.state === 'denied') { finish(LNA_DENIED); return; }
    setState('live');
    say('Connecting to the camera…');
    connect();
  }

  // A fresh socket from the opener, and a fresh peer connection when it is up.
  function connect() {
    session++;
    closePeer();
    clearTimeout(timer);
    timer = setTimeout(slow, CONNECT_MS);
    post({ t: 'open', sid: session });
  }

  function slow() {
    if (state !== 'live') return;
    if (lna && lna.state === 'prompt') {
      // The browser may be asking right now; a grant starts a fresh session.
      say('Allow this window to reach devices on your local network, if the browser asks.');
      timer = setTimeout(() => {
        if (state === 'live') finish('could not reach the camera on your local network');
      }, PROMPT_MS);
      return;
    }
    finish('could not reach the camera on your local network');
  }

  async function negotiate() {
    if (state !== 'live' || !mic) return;
    const my = session;
    closePeer();
    const p = pc = new RTCPeerConnection({ iceServers: [] });
    p.addTransceiver(mic, { direction: 'sendrecv' });
    p.onicecandidate = (ev) => {
      if (my === session && ev.candidate && ev.candidate.candidate) send('candidate', ev.candidate.candidate);
    };
    p.oniceconnectionstatechange = () => {
      if (my !== session) return;
      const s = p.iceConnectionState;
      if (s === 'connected' || s === 'completed') connected();
      else if (s === 'failed') finish(state === 'on' ? 'the connection to the camera was lost'
        : 'could not reach the camera on your local network');
      else if (s === 'disconnected' && state === 'on') say('The connection to the camera is unsteady…');
    };
    try {
      await p.setLocalDescription(await p.createOffer());
    } catch (e) {
      // Only this session's failure ends it: a peer a newer session replaced
      // fails quietly.
      if (my === session && p === pc) finish('this browser could not start a session');
      return;
    }
    if (my === session) send('offer', p.localDescription.sdp);
  }

  // The same guard for candidates written into the answer itself: a camera
  // trickles its own, but nothing makes an answerer do so.
  function localOnly(sdp) {
    return sdp.split(/\r?\n/).filter((l) => !/^a=candidate:/.test(l) ||
      localAddress(l.trim().split(/\s+/)[4] || '')).join('\r\n');
  }

  // Did the camera take what we offered to send? A camera whose speaker is
  // off answers with its own direction only.
  function sending(p) {
    return p.getTransceivers().some((t) => t.sender && t.sender.track &&
      (t.currentDirection === 'sendrecv' || t.currentDirection === 'sendonly'));
  }

  function connected() {
    if (state === 'on') { say('Talking', 'on'); return; }
    if (state !== 'live' || !pc) return;
    clearTimeout(timer);
    if (!sending(pc)) { finish('the camera is not accepting audio'); return; }
    setState('on');
    say('Talking', 'on');
    remember(peer);
    buttons();
  }

  function reply(d) {
    if (typeof d !== 'string' || !pc) return;
    let m;
    try { m = JSON.parse(d); } catch (e) { return; }
    if (!m || typeof m.reply !== 'string') return;
    const p = pc, my = session;
    if (m.reply === 'answer') {
      if (p.signalingState !== 'have-local-offer' || typeof m.data !== 'string') return;
      p.setRemoteDescription({ type: 'answer', sdp: localOnly(m.data) }).then(() => {
        if (my !== session) return;
        answered = true;
        pending.splice(0).forEach((c) => p.addIceCandidate(c).catch(() => {}));
        if (!sending(p)) finish('the camera is not accepting audio');
      }, () => { if (my === session) finish('the camera’s answer was refused'); });
    } else if (m.reply === 'candidate') {
      // The guard: only the camera's own network.
      const addr = String(m.data || '').trim().split(/\s+/)[4] || '';
      if (!localAddress(addr)) return;
      const c = m.mid != null && m.mid !== '' ? { candidate: m.data, sdpMid: String(m.mid) }
        : { candidate: m.data, sdpMLineIndex: 0 };
      if (answered) p.addIceCandidate(c).catch(() => {}); else pending.push(c);
    } else if (m.reply === 'busy') {
      finish(m.data || 'the camera is busy');
    } else if (m.reply === 'error') {
      finish(m.data || 'the camera could not answer');
    } else if (m.reply === 'closed') {
      finish(m.data || 'the camera ended the session');
    }
  }

  async function watchLocalNetwork() {
    if (!navigator.permissions || !navigator.permissions.query) return;
    for (const name of ['local-network', 'local-network-access']) {
      try { lna = await navigator.permissions.query({ name: name }); break; } catch (e) { /* not this name */ }
    }
    if (!lna) return;
    lna.onchange = () => {
      if (lna.state === 'denied' && (state === 'live' || state === 'on')) finish(LNA_DENIED);
      // The session that waited on the prompt never resumes: a new one.
      else if (lna.state === 'granted' && state === 'live') connect();
    };
  }

  // ---- the opener -------------------------------------------------------

  addEventListener('message', (e) => {
    if (!op || e.source !== op) return;
    const m = e.data;
    if (!m || m.ns !== NS || typeof m.t !== 'string') return;
    if (peer === null) {
      if (m.t !== 'camera') return;
      if (!plausibleCamera(e.origin)) {
        $('camera').textContent = 'This page is not a camera on your network';
        $('origin').textContent = e.origin;
        say('Talking through this window works only for a camera on your own network.', 'bad');
        return;
      }
      peer = e.origin;
      $('camera').textContent = String(m.name || '').slice(0, 80) || new URL(peer).host;
      $('origin').textContent = peer;
      buttons();
      if (trusted(peer)) start();
      else say('Talk to this camera from this window?');
      return;
    }
    if (e.origin !== peer) return;
    // A socket this window has moved past.
    if ((m.t === 'up' || m.t === 'recv' || m.t === 'down') && m.sid !== session) return;
    if (m.t === 'up') negotiate();
    else if (m.t === 'recv') reply(m.data);
    else if (m.t === 'down') { if (state === 'live') finish('the camera’s page closed the connection'); }
    else if (m.t === 'stop') { finish(''); setTimeout(() => window.close(), 0); }
  });

  $('start').addEventListener('click', () => start());
  $('stop').addEventListener('click', () => { finish(''); window.close(); });
  $('forget').addEventListener('click', (e) => { e.preventDefault(); if (peer) forget(peer); buttons(); });
  addEventListener('pagehide', () => finish(''));

  if (!op) {
    $('camera').textContent = 'Open this window from the Talk button on a camera’s Live page.';
  } else {
    watchLocalNetwork();
    // Until the opener answers: it may still be setting up when this loads.
    let tries = 0;
    const hello = setInterval(() => {
      if (peer || ++tries > 40) { clearInterval(hello); return; }
      post({ t: 'hello' });
    }, 250);
    post({ t: 'hello' });
    // The camera's page went away without saying so.
    setInterval(() => {
      if (op.closed) { finish(''); window.close(); }
    }, 1000);
  }

  // Kept for a camera network with no Internet: the last copy fetched
  // answers when this site cannot be reached.
  if ('serviceWorker' in navigator) navigator.serviceWorker.register('/__share/talk-sw.js', { scope: '/' }).catch(() => {});
})();
