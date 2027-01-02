// Google Cast v2: TLS na porcie 8009, wiadomości protobuf z JSON-em w środku.
const NS = 'urn:x-cast:com.google.cast.', MEDIA = 'CC1AD845';
const APPS = { yt: ['YouTube', '233637DE'], spotify: ['Spotify', 'CC32E753'], netflix: ['Netflix', 'CA5E8412'] };
const TYPES = { jpg: 'image/jpeg', jpeg: 'image/jpeg', png: 'image/png', webp: 'image/webp', gif: 'image/gif', mp4: 'video/mp4', webm: 'video/webm', m3u8: 'application/x-mpegURL', mp3: 'audio/mpeg' };
const links = String(settings.links || '').split('\n').map(l => l.split('|').map(x => x.trim())).filter(l => l[0] && /^https?:\/\//.test(l[1] || ''));
const linkId = (l, i) => l[0] + '+'.repeat(links.slice(0, i).filter(x => x[0] === l[0]).length); // z nazwy, żeby kolejność nie miała znaczenia
const devs = {};

const varint = n => { const o = []; do { o.push(n > 127 ? n & 127 | 128 : n); n >>>= 7; } while (n); return o; };
const field = (n, s) => { const b = bytes.from(s); return bytes.concat([n << 3 | 2], varint(b.length), b); };
function encode(src, dst, ns, payload) {
  const m = bytes.concat([8, 0], field(2, src), field(3, dst), field(4, ns), [40, 0], field(6, payload));
  return bytes.concat(bytes.u32(m.length), m);
}
function decode(b) {
  const out = {};
  let i = 0;
  const num = () => { let n = 0, s = 0, c; do { c = b[i++]; n |= (c & 127) << s; s += 7; } while (c & 128 && s < 35); return n >>> 0; };
  while (i < b.length) {
    const k = num(), f = k >> 3;
    if ((k & 7) === 0) out[f] = num();
    else if ((k & 7) === 2) { const n = num(); if (f < 7) out[f] = bytes.text(b.slice(i, i + n)); i += n; }
    else break;
  }
  return { src: out[2], ns: out[4], data: out[6] };
}

class Screen {
  constructor(id) { this.id = id; this.req = 1; this.online = false; this.wait = {}; this.loop(); }
  async loop() {
    let fails = 0;
    for (;;) {
      try { await this.session(() => fails = 0); } catch (e) { this.why = String(e.message || e); }
      this.online = false; this.conn = null; this.app = null; this.media = null; this.joined = null;
      for (const k in this.wait) this.wait[k].reject(new Error(tr('Ekran się rozłączył')));
      this.wait = {};
      publish();
      this.poke = false;
      for (let t = Math.min(5 * ++fails, 60) * 2; t > 0 && !this.poke; t--) await sleep(500);
    }
  }
  async session(ready) {
    const c = await net.tcp({ host: this.ip, port: this.port, tls: true });
    this.conn = c; this.buf = new Uint8Array(0); this.last = Date.now();
    const gone = new Promise(r => c.onClose = () => r('gone'));
    c.onData = b => this.feed(b);
    try {
      this.send('receiver-0', 'tp.connection', { type: 'CONNECT' });
      this.status(await this.ask('receiver-0', 'receiver', { type: 'GET_STATUS' }));
      this.online = true; ready(); publish();
      for (;;) {
        if (await Promise.race([gone, sleep(5000)]) === 'gone') return;
        if (Date.now() - this.last > 20000) throw new Error(tr('Ekran przestał odpowiadać'));
        this.send('receiver-0', 'tp.heartbeat', { type: 'PING' });
        // Plansza zmienia się w tle, więc co kwadrans wysyłamy ją od nowa.
        if (this.board && this.app && this.app.appId !== MEDIA) this.board = null;
        if (this.board && Date.now() - this.boardAt > 900000) this.show(this.board).catch(() => {});
      }
    } finally { c.close(); }
  }
  feed(b) {
    this.buf = bytes.concat(this.buf, b);
    while (this.buf.length >= 4) {
      const n = bytes.readU32(this.buf, 0);
      if (n > 262144) return this.conn.close();
      if (this.buf.length < 4 + n) return;
      const m = decode(this.buf.slice(4, 4 + n));
      this.buf = this.buf.slice(4 + n);
      this.last = Date.now();
      let j; try { j = JSON.parse(m.data); } catch (e) { continue; }
      this.got(m, j);
    }
  }
  got(m, j) {
    if (j.type === 'PING') return this.send(m.src, 'tp.heartbeat', { type: 'PONG' });
    if (j.type === 'CLOSE' && this.app && m.src === this.app.transportId) { this.joined = null; this.media = null; publish(); }
    if (j.type === 'RECEIVER_STATUS') this.status(j);
    if (j.type === 'MEDIA_STATUS') {
      const s = (j.status || [])[0];
      if (!s) this.media = null;
      else this.media = Object.assign({}, this.media && this.media.mediaSessionId === s.mediaSessionId ? this.media : {}, s, { at: Date.now() });
      if (this.media && this.media.playerState === 'IDLE') this.media = null;
      publish();
    }
    const w = j.requestId && this.wait[j.requestId];
    if (w) {
      delete this.wait[j.requestId];
      if (/ERROR|FAILED|CANCELLED|INVALID/.test(j.type)) w.reject(new Error(tr('Telewizor odmówił: ') + (j.reason || j.type))); else w.resolve(j);
    }
  }
  status(j) {
    const s = j.status || {};
    if (s.volume && !(this.hold > Date.now())) this.volume = s.volume;
    const a = (s.applications || [])[0];
    this.app = a && !a.isIdleScreen ? a : null;
    if (!this.app) { this.media = null; this.joined = null; if (!this.showing) this.board = null; } // ktoś zamknął planszę, więc nie wraca sama
    else if (this.joined !== a.transportId && (a.namespaces || []).some(n => n.name === NS + 'media')) {
      this.joined = a.transportId; this.media = null;
      this.send(a.transportId, 'tp.connection', { type: 'CONNECT' });
      this.send(a.transportId, 'media', { type: 'GET_STATUS', requestId: this.req++ });
    }
    publish();
  }
  send(dst, ns, obj) {
    if (!this.conn) throw new Error(tr('Ekran jest niedostępny'));
    this.conn.write(encode('sender-ajazz', dst, NS + ns, JSON.stringify(obj)));
  }
  ask(dst, ns, obj) {
    const id = this.req++;
    return new Promise((resolve, reject) => {
      this.wait[id] = { resolve, reject };
      setTimeout(() => { if (this.wait[id]) { delete this.wait[id]; reject(new Error(tr('Ekran nie odpowiada'))); } }, 8000);
      this.send(dst, ns, Object.assign({ requestId: id }, obj));
    });
  }
  mediaCmd(type, extra) {
    if (!this.media || !this.joined) throw new Error(tr('Na tym ekranie nic teraz nie gra'));
    return this.ask(this.joined, 'media', Object.assign({ type, mediaSessionId: this.media.mediaSessionId }, extra));
  }
  async launch(appId) {
    if (!this.app || this.app.appId !== appId) this.status(await this.ask('receiver-0', 'receiver', { type: 'LAUNCH', appId }));
  }
  async load(url, type, title, live) {
    await this.launch(MEDIA);
    for (let i = 0; i < 20 && !(this.app && this.app.appId === MEDIA && this.joined); i++) await sleep(250);
    if (!this.joined) throw new Error(tr('Telewizor nie otworzył odtwarzacza'));
    await this.ask(this.joined, 'media', {
      type: 'LOAD', autoplay: true,
      media: { contentId: url, contentType: type, streamType: type.startsWith('image/') ? 'NONE' : live ? 'LIVE' : 'BUFFERED', metadata: { metadataType: type.startsWith('image/') ? 4 : 0, title } }
    });
  }
  async chime() {
    if (this.media) // także wstrzymana muzyka, bo sygnał zamknąłby jej aplikację
      throw new Error(tr('Na tym głośniku teraz coś gra'));
    await this.load(boards.chime(this.ip), 'audio/wav', tr('Sygnał'));
    for (let i = 0; i < 16; i++) { await sleep(500); if (!this.media && i > 3) break; }
    const url = ((this.media || {}).media || {}).contentId || '';
    if (this.app && this.app.appId === MEDIA && (!url || /sygnal\.wav$/.test(url))) await this.ask('receiver-0', 'receiver', { type: 'STOP', sessionId: this.app.sessionId });
  }
  async show(id) {
    const b = boards.list().find(x => x.id === id);
    if (!b) throw new Error(tr('Ta plansza nie jest teraz dostępna'));
    this.showing = true;
    try { await this.load(boards.url(id, this.ip) + '?t=' + Date.now(), 'image/png', b.name); } finally { this.showing = false; }
    this.board = id; this.boardAt = Date.now();
  }
}

let timer = null;
const publish = () => { if (!timer) timer = setTimeout(() => { timer = null; publishNow(); }, 50); };
function publishNow() {
  const list = Object.values(devs), extra = boards.list().map(b => ({ id: 'board:' + b.id, label: tr('Pokaż: ') + b.name }));
  entities.set(list.map(d => {
    const v = Math.round(((d.volume || {}).level || 0) * 100), app = d.app && d.app.displayName;
    const title = d.media && d.media.media && d.media.media.metadata && d.media.media.metadata.title;
    const m = d.media || {}, len = m.media && m.media.streamType !== 'LIVE' && m.media.duration > 0 ? m.media.duration : 0;
    const paused = d.media && d.media.playerState === 'PAUSED';
    return {
      id: d.id, name: d.name, kind: 'screen', detail: d.model || tr('ekran'), link: d.online ? tr('Lokalnie') : tr('Brak połączenia'), icon: 'cast',
      state: !d.online ? 'offline' : app ? 'on' : 'off', plays: d.online, media: (m.media || {}).contentId || '',
      status: !d.online ? d.why || tr('Łączę') : !app ? tr('Nic nie wyświetla') : (paused ? tr('Pauza: ') : '') + app + (title && title !== app ? `, ${title}` : ''),
      actions: [{ id: 'toggle', label: tr('Odtwórz lub wstrzymaj') }, { id: 'stop', label: tr('Zakończ wyświetlanie') }, { id: 'mute', label: tr('Wycisz lub przywróć') },
        { id: 'next', label: tr('Następny') }, { id: 'prev', label: tr('Poprzedni') }]
        .concat(d.video ? [] : [{ id: 'chime', label: tr('Zagraj sygnał') }], Object.keys(APPS).map(k => ({ id: 'app:' + k, label: tr('Uruchom ') + APPS[k][0] })), extra, links.map((l, i) => ({ id: 'link:' + linkId(l, i), label: tr('Pokaż: ') + l[0] }))),
      levels: [{ id: 'volume', label: tr('Głośność'), value: v }, { id: 'position', label: tr('Przewijanie'), unit: 'time', value: m.currentTime || 0, max: len, at: m.playerState === 'PLAYING' ? m.at : 0 }]
    };
  }));
  const on = list.filter(d => d.online).length;
  status(list.length ? tr`Połączone ekrany: ${on} z ${list.length}` : tr('Nie widzę ekranów w sieci'), on > 0);
}

module.exports = {
  start() {
    status(tr('Szukam ekranów'), 'busy');
    setInterval(publish, 60000);
    net.mdns('_googlecast._tcp', s => {
      const id = s.txt.id || s.name;
      let d = devs[id];
      if (!d) { d = devs[id] = new Screen(id); d.poke = true; }
      const moved = d.ip !== s.ip || d.port !== s.port;
      d.ip = s.ip; d.port = s.port; d.name = s.txt.fn || 'Chromecast'; d.model = s.txt.md; d.video = !s.txt.ca || !!(+s.txt.ca & 1); // sygnał włączyłby telewizor
      if (moved || !d.online) d.poke = true;
    });
  },
  async action(id, what) {
    const d = devs[id];
    if (!d || !d.online) throw new Error(tr('Ekran jest niedostępny'));
    const [k, arg] = [what.split(':')[0], what.slice(what.indexOf(':') + 1)];
    if (k === 'toggle') return void await d.mediaCmd(d.media && d.media.playerState === 'PAUSED' ? 'PLAY' : 'PAUSE');
    if (k === 'next' || k === 'prev') return void await d.mediaCmd('QUEUE_UPDATE', { jump: k === 'next' ? 1 : -1 });
    if (k === 'stop') { d.board = null; if (d.app) await d.ask('receiver-0', 'receiver', { type: 'STOP', sessionId: d.app.sessionId }); return; }
    if (k === 'mute') return void await d.ask('receiver-0', 'receiver', { type: 'SET_VOLUME', volume: { muted: !(d.volume || {}).muted } });
    if (k === 'chime') return void d.chime().catch(e => log(e.message)); // gra dłużej, niż panel czeka na odpowiedź
    if (k === 'app') { d.board = null; return void await d.launch(APPS[arg][1]); }
    if (k === 'board') return d.show(arg);
    const l = links.find((x, i) => linkId(x, i) === arg);
    if (!l) throw new Error(tr('Nie ma już tego adresu w ustawieniach'));
    const ext = (/\.(\w+)(\?|#|$)/.exec(l[1]) || [])[1];
    d.board = null;
    await d.load(l[1], TYPES[(ext || '').toLowerCase()] || 'image/jpeg', l[0], ext === 'm3u8');
  },
  async play(id, m) {
    const d = devs[id];
    if (!d || !d.online) throw new Error(tr('Ekran jest niedostępny'));
    d.board = null;
    await d.load(m.url, m.type, m.title, true);
  },
  async level(id, what, v) {
    const d = devs[id];
    if (!d || !d.online) throw new Error(tr('Ekran jest niedostępny'));
    if (what === 'position') return void await d.mediaCmd('SEEK', { currentTime: v });
    d.hold = Date.now() + 1500; d.volume = Object.assign({}, d.volume, { level: v / 100 });
    publish();
    await d.ask('receiver-0', 'receiver', { type: 'SET_VOLUME', volume: { level: v / 100 } });
  }
};
