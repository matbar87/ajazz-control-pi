// Lokalny protokół Tuya 3.1, 3.3, 3.4 i 3.5. Opis protokołu: github.com/jasonacox/tinytuya
const CMD = { START: 3, RESP: 4, FINISH: 5, CONTROL: 7, STATUS: 8, HEART: 9, QUERY: 10, CONTROL_NEW: 13, QUERY_NEW: 16, REFRESH: 18 };
const UDP_KEY = crypto.md5('yGAdlopoPVldABfn');
const HOSTS = { eu: 'openapi.tuyaeu.com', 'eu-w': 'openapi-weaz.tuyaeu.com', us: 'openapi.tuyaus.com', 'us-e': 'openapi-ueaz.tuyaus.com', cn: 'openapi.tuyacn.com', in: 'openapi.tuyain.com' };

let known = store.get('devices') || {};   // id → {name, key, category, ip, version, sub}
const seen = {};                          // urządzenia wykryte w sieci, do których brakuje klucza
const links = {};                         // id → Link

const CRC = Array.from({ length: 256 }, (_, n) => { for (let k = 0; k < 8; k++) n = n & 1 ? 0xEDB88320 ^ n >>> 1 : n >>> 1; return n >>> 0; });
const crc32 = b => { let c = 0xFFFFFFFF; for (const x of b) c = CRC[(c ^ x) & 255] ^ c >>> 8; return (c ^ 0xFFFFFFFF) >>> 0; };

// ---- ramki ----

function frame55(seq, cmd, payload, hmacKey) {
  const head = bytes.concat(bytes.u32(0x55AA), bytes.u32(seq), bytes.u32(cmd), bytes.u32(payload.length + (hmacKey ? 36 : 8)), payload);
  return bytes.concat(head, hmacKey ? crypto.hmac(hmacKey, head) : bytes.u32(crc32(head)), bytes.u32(0xAA55));
}

function frame66(seq, cmd, payload, key) {
  const iv = crypto.random(12);
  const head = bytes.concat([0, 0], bytes.u32(seq), bytes.u32(cmd), bytes.u32(payload.length + 28));
  return bytes.concat(bytes.u32(0x6699), head, iv, crypto.gcmEncrypt(key, iv, payload, head), bytes.u32(0x9966));
}

// Wycina kolejne ramki z bufora. Zwraca {frames, rest}; ramka to {cmd, body, ok}.
function split(buf, key, hmac) {
  const frames = [];
  for (;;) {
    let i = 0;
    while (i + 4 <= buf.length && bytes.readU32(buf, i) !== 0x55AA && bytes.readU32(buf, i) !== 0x6699) i++;
    if (i) buf = buf.slice(i);
    if (buf.length < 20) return { frames, rest: buf };
    const v35 = bytes.readU32(buf, 0) === 0x6699;
    const len = bytes.readU32(buf, v35 ? 14 : 12), total = len + (v35 ? 22 : 16);
    if (len > 65536) { buf = buf.slice(4); continue; }
    if (buf.length < total) return { frames, rest: buf };
    const f = buf.slice(0, total);
    buf = buf.slice(total);
    if (v35) {
      try { frames.push({ cmd: bytes.readU32(f, 10), body: crypto.gcmDecrypt(key, f.slice(18, 30), f.slice(30, total - 4), f.slice(4, 18)), ok: true }); }
      catch (e) { frames.push({ cmd: bytes.readU32(f, 10), body: new Uint8Array(0), ok: false }); }
    } else {
      const end = hmac ? 36 : 8;
      if (len < end) continue;
      const ok = hmac ? bytes.equal(crypto.hmac(key, f.slice(0, total - 36)), f.slice(total - 36, total - 4))
        : crc32(f.slice(0, total - 8)) === bytes.readU32(f, total - 8);
      frames.push({ cmd: bytes.readU32(f, 8), body: f.slice(16, total - end), ok });
    }
  }
}

// Odpowiedzi urządzenia zaczynają się czterobajtowym kodem wyniku.
const dropCode = b => b.length >= 4 && b[0] === 0 && b[1] === 0 && b[2] === 0 ? b.slice(4) : b;

function parseJSON(b) {
  const s = bytes.text(b), i = s.indexOf('{'), j = s.lastIndexOf('}');
  if (i < 0 || j < i) return null;
  try { return JSON.parse(s.slice(i, j + 1)); } catch (e) { return null; }
}

// ---- połączenie z jednym urządzeniem ----

class Link {
  constructor(id) {
    this.id = id; this.dps = {}; this.online = false; this.why = 'Szukam w sieci'; this.seq = 1;
    this.fails = 0; this.waiting = []; this.closed = false;
    this.loop();
  }
  get dev() { return known[this.id]; }

  async loop() {
    while (!this.closed && this.dev) {
      if (this.dev.ip) {
        try { await this.session(); } catch (e) { this.why = String(e.message || e); }
      }
      this.down();
      if (this.closed) return;
      this.fails++;
      const until = Date.now() + Math.min(5000 * this.fails, 60000);
      while (Date.now() < until && !this.poke && !this.closed) await sleep(500);
      this.poke = false;
    }
  }
  down() {
    this.online = false; this.conn = null;
    for (const w of this.waiting) w.reject(new Error('Urządzenie się rozłączyło'));
    this.waiting = [];
    publish();
  }
  stop() { this.closed = true; if (this.conn) this.conn.close(); }

  async session() {
    const d = this.dev;
    this.real = bytes.from(d.key);
    if (this.real.length !== 16) throw new Error('Klucz lokalny powinien mieć 16 znaków');
    this.ver = Number(d.version || 3.3);
    this.key = this.real; this.buf = new Uint8Array(0);
    const c = await net.tcp({ host: d.ip, port: 6668 });
    this.conn = c; this.last = Date.now();
    const gone = new Promise(r => c.onClose = r);
    c.onData = b => this.data(b);
    try {
      if (this.ver >= 3.4) await this.handshake();
      this.query();
      await this.wait(f => f.dps, 5000).catch(() => { throw new Error('Brak danych. Klucz lokalny może być nieaktualny'); });
      this.online = true; this.fails = 0; this.why = ''; publish();
      let ticks = 0;
      while (this.conn === c && !this.closed) {
        const r = await Promise.race([gone.then(() => 'gone'), sleep(10000)]);
        if (r === 'gone') return;
        if (Date.now() - this.last > 35000) throw new Error('Urządzenie przestało odpowiadać');
        this.send(CMD.HEART, bytes.from('{}'));
        // Pobór mocy wiele gniazdek podaje dopiero po pytaniu.
        if (++ticks % 3 === 0 && ('19' in this.dps)) this.refresh();
      }
    } finally { c.close(); }
  }

  async handshake() {
    const local = crypto.random(16);
    this.send(CMD.START, local);
    const f = await this.wait(x => x.cmd === CMD.RESP, 4000).catch(() => { throw new Error('Urządzenie odrzuciło klucz lokalny'); });
    const remote = f.body.slice(0, 16);
    if (!bytes.equal(crypto.hmac(this.real, local), f.body.slice(16, 48))) throw new Error('Klucz lokalny jest nieprawidłowy');
    this.send(CMD.FINISH, crypto.hmac(this.real, remote));
    const mix = local.map((x, i) => x ^ remote[i]);
    this.key = this.ver >= 3.5 ? crypto.gcmEncrypt(this.real, local.slice(0, 12), mix, new Uint8Array(0)).slice(0, 16)
      : crypto.ecbEncrypt(this.real, mix, false);
  }

  send(cmd, payload) {
    if (!this.conn) throw new Error('Urządzenie jest niedostępne');
    const plain = [CMD.START, CMD.RESP, CMD.FINISH, CMD.HEART, CMD.QUERY, CMD.QUERY_NEW, CMD.REFRESH].includes(cmd);
    const tag = v => bytes.concat(v, new Uint8Array(12));
    let out;
    if (this.ver >= 3.5) {
      out = frame66(this.seq++, cmd, plain ? payload : bytes.concat(tag('3.5'), payload), this.key);
    } else if (this.ver >= 3.4) {
      out = frame55(this.seq++, cmd, crypto.ecbEncrypt(this.key, plain ? payload : bytes.concat(tag('3.4'), payload)), this.key);
    } else if (this.ver >= 3.2) {
      const e = crypto.ecbEncrypt(this.key, payload);
      out = frame55(this.seq++, cmd, plain ? e : bytes.concat(tag(this.ver.toFixed(1)), e));
    } else if (cmd === CMD.CONTROL) {
      const e = bytes.b64(crypto.ecbEncrypt(this.key, payload));
      const sign = bytes.hex(crypto.md5(bytes.concat('data=' + e + '||lpv=3.1||', this.key))).slice(8, 24);
      out = frame55(this.seq++, cmd, bytes.from('3.1' + sign + e));
    } else {
      out = frame55(this.seq++, cmd, payload);
    }
    this.conn.write(out);
  }

  data(b) {
    const { frames, rest } = split(bytes.concat(this.buf, b), this.key, this.ver === 3.4);
    this.buf = rest;
    for (const f of frames) {
      if (!f.ok) continue;
      this.last = Date.now();
      let body = f.body;
      if (f.cmd === CMD.RESP || f.cmd === CMD.HEART) {
        if (f.cmd === CMD.RESP) {
          body = dropCode(body);
          if (this.ver === 3.4) { try { body = crypto.ecbDecrypt(this.key, body); } catch (e) { continue; } }
          this.done({ cmd: f.cmd, body });
        }
        continue;
      }
      const msg = this.open(body);
      const dps = msg && (msg.dps || msg.data && msg.data.dps);
      if (dps) {
        const before = JSON.stringify(this.dps);
        Object.assign(this.dps, dps);
        if (this.online && JSON.stringify(this.dps) !== before) publish();
      } else if (!msg && /json obj data unvalid|data unvalid/.test(this.lastText)) {
        this.device22 = true; this.query();
      }
      this.done({ cmd: f.cmd, body, dps });
    }
  }
  open(b) {
    this.lastText = '';
    const plain = x => { const j = parseJSON(x); if (!j) this.lastText = bytes.text(x); return j; };
    b = dropCode(b);
    if (!b.length) return null;
    if (this.ver >= 3.5) return plain(b);
    if (this.ver === 3.4) { try { return plain(crypto.ecbDecrypt(this.key, b)); } catch (e) { return null; } }
    if (b[0] === 0x7B) return plain(b);
    if (bytes.text(b.slice(0, 3)) === '3.1') { try { return plain(crypto.ecbDecrypt(this.key, bytes.fromB64(bytes.text(b.slice(19))))); } catch (e) { return null; } }
    if (b[0] === 0x33 && b[1] === 0x2E) b = b.slice(15);
    try { return plain(crypto.ecbDecrypt(this.key, b)); } catch (e) { this.lastText = bytes.text(b); return null; }
  }
  wait(match, ms) {
    return new Promise((resolve, reject) => {
      const w = { match, resolve, reject };
      this.waiting.push(w);
      setTimeout(() => { const i = this.waiting.indexOf(w); if (i >= 0) { this.waiting.splice(i, 1); reject(new Error('Urządzenie nie odpowiada')); } }, ms);
    });
  }
  done(f) {
    for (const w of this.waiting.slice()) if (w.match(f)) { this.waiting.splice(this.waiting.indexOf(w), 1); w.resolve(f); }
  }

  query() {
    const t = String(Math.floor(Date.now() / 1000)), id = this.id;
    if (this.ver >= 3.4) return this.send(CMD.QUERY_NEW, bytes.from('{}'));
    if (this.device22) return this.send(CMD.CONTROL_NEW, bytes.from(JSON.stringify({ devId: id, uid: id, t, dps: { 1: null, 20: null } })));
    this.send(CMD.QUERY, bytes.from(JSON.stringify({ gwId: id, devId: id, uid: id, t })));
  }
  refresh() { this.send(CMD.REFRESH, bytes.from('{"dpId":[18,19,20]}')); }

  async set(dps) {
    if (!this.online) throw new Error(this.why || 'Urządzenie jest niedostępne');
    const t = Math.floor(Date.now() / 1000);
    if (this.ver >= 3.4) this.send(CMD.CONTROL_NEW, bytes.from(JSON.stringify({ protocol: 5, t, data: { dps } })));
    else this.send(CMD.CONTROL, bytes.from(JSON.stringify({ devId: this.id, uid: this.id, t: String(t), dps })));
    const changed = Object.keys(dps).some(k => this.dps[k] !== dps[k]);
    if (changed) await this.wait(f => f.dps && Object.keys(dps).some(k => k in f.dps), 5000);
  }
}

// ---- co widać na klawiszach ----

const ICONS = { dj: 'lamp', dd: 'strip', xdd: 'lamp', fwd: 'lamp', dc: 'strip', pc: 'plug', cz: 'plug', kg: 'power', tdq: 'power', fs: 'fan', qn: 'heater', kt: 'snow' };
const LIGHTS = ['dj', 'dd', 'xdd', 'fwd', 'dc', 'tgq', 'fsd'];

// Opisuje włączniki i ściemniacze na podstawie numerów punktów danych.
function parts(dev, dps) {
  const isLight = LIGHTS.includes(dev.category) || '20' in dps && typeof dps[20] === 'boolean' || '21' in dps && typeof dps[21] === 'string';
  if (isLight) {
    const p = { dp: '20' in dps ? '20' : '1', light: true };
    if (typeof dps[22] === 'number') Object.assign(p, { level: '22', min: 10, max: 1000 });
    else if (p.dp === '1') {
      // Ściemniacze mają jasność w punkcie 2, a w 3 najniższy poziom. Starsze żarówki trzymają w 2 tryb, a jasność w 3.
      const level = ['2', '3'].find(k => typeof dps[k] === 'number');
      if (level && dps[level] > 255 && !dev.wide) { dev.wide = true; save(); } // skali nie widać, gdy lampa jest przygaszona
      if (level) Object.assign(p, dev.wide || dev.category === 'tgq' ? { level, min: 10, max: 1000 } : { level, min: 25, max: 255 });
    }
    return [p];
  }
  const sw = Object.keys(dps).filter(k => /^[1-8]$/.test(k) && typeof dps[k] === 'boolean');
  return sw.map(dp => ({ dp, many: sw.length > 1 }));
}
const pct = (p, v) => Math.max(1, Math.min(100, Math.round((v - p.min) / (p.max - p.min) * 99 + 1)));
const unpct = (p, v) => Math.round((Math.max(1, v) - 1) / 99 * (p.max - p.min) + p.min);

let timer = null;
function publish() { if (!timer) timer = setTimeout(() => { timer = null; publishNow(); }, 30); }
function publishNow() {
  const out = [];
  let on = 0;
  for (const id in known) {
    const d = known[id], l = links[id];
    if (!l) continue;
    if (l.online) on++;
    // Gdy urządzenie zniknie z sieci, lista gniazd zostaje taka, jaka była.
    if (l.online && Object.keys(l.dps).some(k => !(k in (d.last || {})))) { d.last = Object.assign({}, d.last, l.dps); save(); }
    const dps = l.online ? l.dps : d.last || {};
    const list = parts(d, dps);
    for (const p of list.length ? list : [{ dp: '1' }]) {
      const v = l.online && dps[p.dp] === true;
      const e = {
        id: p.dp === '1' || p.dp === '20' ? id : id + '.' + p.dp,
        name: p.many ? d.name + ' ' + p.dp : d.name, kind: p.light ? 'light' : 'switch', detail: p.light ? 'lampa' : 'gniazdko',
        icon: d.icon || ICONS[d.category] || (p.light ? 'lamp' : 'plug'),
        link: l.online ? 'Lokalnie' : 'Brak połączenia',
        state: !l.online ? 'offline' : v ? 'on' : 'off', status: !l.online ? l.why : v ? 'Włączone' : 'Wyłączone',
        actions: [{ id: 'toggle', label: 'Przełącz' }, { id: 'on', label: 'Włącz' }, { id: 'off', label: 'Wyłącz' }], levels: []
      };
      if (p.level) {
        const n = pct(p, dps[p.level]);
        e.levels.push({ id: 'brightness', label: 'Jasność', value: v ? n : 0 });
        if (v) { e.big = n + '%'; e.status = 'Włączone, ' + n + '%'; }
      } else if (v && typeof dps[19] === 'number' && !p.many) {
        const w = dps[19] / 10;
        e.status = 'Włączone, ' + (w < 10 ? w.toFixed(1).replace('.', ',') : Math.round(w)) + ' W';
      }
      out.push(e);
    }
  }
  for (const id in seen) if (!known[id]) out.push({ id, name: 'Tuya ' + id.slice(-5), kind: 'switch', detail: id, icon: 'key', state: 'offline', link: seen[id].ip, status: 'Czeka na klucz', label: 'Brak klucza' });
  entities.set(out);
  const n = Object.keys(known).filter(id => !known[id].sub).length, k = Object.keys(seen).filter(x => !known[x]).length;
  if (login) return status('Czekam na potwierdzenie w aplikacji Smart Life', true);
  if (failed && (!n || k)) return status(failed, false);
  status(n ? `Połączone urządzenia: ${on} z ${n}` + (k ? `, bez klucza: ${k}` : '') : k ? `Znalezione urządzenia bez klucza: ${k}` : 'Połącz konto Smart Life', n > 0 && on === n);
}

function save() { store.set('devices', known); }

function connect() {
  for (const id in links) if (!known[id]) { links[id].stop(); delete links[id]; }
  for (const id in known) if (!known[id].sub && !links[id]) links[id] = new Link(id);
  publish();
}

// ---- wykrywanie ----

function found(buf, ip) {
  let msg = parseJSON(buf);
  if (!msg || !msg.gwId) {
    const v35 = buf.length > 4 && bytes.readU32(buf, 0) === 0x6699;
    const f = split(buf, UDP_KEY, false).frames[0];
    if (!f) return;
    const b = dropCode(f.body);
    if (v35) msg = parseJSON(b);
    else { msg = parseJSON(b); if (!msg) { try { msg = parseJSON(crypto.ecbDecrypt(UDP_KEY, b)); } catch (e) { return; } } }
  }
  const id = msg && (msg.gwId || msg.devId || msg.id);
  if (!id || msg.from === 'app') return;
  const at = msg.ip || ip, version = String(msg.version || '3.3');
  const d = known[id];
  if (!d) { if (!seen[id]) { seen[id] = { ip: at, version }; publish(); } return; }
  if (d.ip !== at || d.version !== version) {
    d.ip = at; d.version = version; save();
    const l = links[id];
    if (l) { l.poke = true; if (l.conn) l.conn.close(); }
  } else if (links[id] && !links[id].online) links[id].poke = true;
}

// ---- jednorazowe pobranie kluczy ----

// Zapisuje klucze z konta i łączy się z urządzeniami.
function take(list) {
  let n = 0;
  for (const d of list) {
    if (!d.local_key) continue;
    const old = known[d.id];
    const changed = old && old.key !== d.local_key;
    known[d.id] = Object.assign({}, old, { name: d.name, key: d.local_key, category: d.category, sub: !!d.sub || undefined });
    if (changed && links[d.id]) { links[d.id].stop(); delete links[d.id]; }
    if (seen[d.id]) Object.assign(known[d.id], seen[d.id]);
    if (!d.sub) n++;
  }
  save(); connect();
  const sub = list.filter(d => d.sub).length;
  return `Połączone urządzenia: ${n}.` + (sub ? ` Pominięto urządzenia za bramką (Zigbee, Bluetooth): ${sub}.` : '');
}

// Logowanie kodem QR w aplikacji Smart Life albo Tuya Smart. Tą drogą łączy się z Tuya Home Assistant,
// a jego identyfikator jest jawny. Zgodę daje użytkownik w aplikacji, hasła panel nie widzi.
const QR = 'https://apigw.iotbing.com/v1.0/m/life/home-assistant/qrcode/tokens', CLIENT = 'HA_3y9q4ak7g4ephrvke';
let login = null, done = null, failed = ''; // login: { code, token, until }
async function askQR(url, method) {
  const r = await http({ method, url, timeout: 15000 });
  try { return JSON.parse(r.body); } catch (e) { throw new Error('Tuya odpowiedziała błędem ' + r.status); }
}
async function startLogin(code) {
  if (!/^\w{3,40}$/.test(code)) throw new Error('Wpisz kod użytkownika z aplikacji Smart Life');
  const j = await askQR(`${QR}?clientid=${CLIENT}&usercode=${code}&schema=haauthorize`, 'POST');
  if (!j.success || !j.result || !j.result.qrcode) throw new Error('Tuya nie przyjęła kodu użytkownika: ' + (j.msg || j.code));
  login = { code, token: j.result.qrcode, until: Date.now() + 300000 }; done = null; failed = '';
  watch(login); publish();
  return { qr: 'tuyaSmart--qrLogin?token=' + login.token, then: 'scan', message: 'Zeskanuj ten kod w aplikacji Smart Life i potwierdź', help: 'Skaner jest w samej aplikacji Smart Life: na ekranie głównym dotknij plusa w rogu, a potem ikony skanowania. Osobna aplikacja do kodów nie jest potrzebna.' };
}
// Na zgodę czeka sam panel, a nie strona: telefon zamyka ją w tle, gdy użytkownik przechodzi do Smart Life.
async function watch(me) {
  while (login === me) {
    await new Promise(ok => setTimeout(ok, 2500));
    if (login !== me) return;
    let j; try { j = await askQR(`${QR}/${encodeURIComponent(me.token)}?clientid=${CLIENT}&usercode=${me.code}`, 'GET'); } catch (e) { j = {}; }
    if (login !== me) return;
    if (j.success && j.result && j.result.access_token) { login = null; done = collect(j.result); await done.catch(e => { failed = e.message; }); }
    else if (Date.now() > me.until) { login = null; failed = 'Kod QR stracił ważność. Pokaż nowy'; }
  }
  publish();
}
function finishLogin() { // wynik zostaje, bo telefon mógł nie odebrać odpowiedzi
  if (done) return done;
  if (login) return { wait: true };
  throw new Error(failed || 'Zacznij łączenie od nowa');
}
async function collect(a) {
  const list = [];
  for (const h of await share(a, 'GET', '/v1.0/m/life/users/homes') || []) list.push(...(await share(a, 'GET', '/v1.0/m/life/ha/home/devices', { homeId: String(h.ownerId) }) || []));
  // Klucze już są, więc dostęp do konta nie jest dłużej potrzebny.
  await share(a, 'POST', '/v1.0/m/token/terminal/expire', null, { accessToken: a.access_token, terminalId: a.terminal_id }).catch(e => log('wylogowanie z Tuya:', e.message));
  if (!list.length) throw new Error('Na tym koncie nie ma urządzeń. Udostępnione od innej osoby musi połączyć jej konto');
  return { message: take(list) };
}
// Zapytanie do konta: treść i odpowiedź są zaszyfrowane kluczem wyliczonym z numeru zapytania i żetonu.
async function share(a, method, path, query, body) {
  const x = bytes.hex(crypto.random(16)), rid = [x.slice(0, 8), x.slice(8, 12), x.slice(12, 16), x.slice(16, 20), x.slice(20)].join('-');
  const hash = bytes.hex(crypto.md5(rid + a.refresh_token)), secret = bytes.hex(crypto.hmac(rid, hash)).slice(0, 16);
  const seal = o => { const nonce = crypto.random(12); return o ? bytes.b64(nonce) + bytes.b64(crypto.gcmEncrypt(secret, nonce, JSON.stringify(o), '')) : ''; };
  const q = seal(query), b = seal(body), headers = { 'X-appKey': CLIENT, 'X-requestId': rid, 'X-time': String(Date.now()), 'X-token': a.access_token };
  headers['X-sign'] = bytes.hex(crypto.hmac(hash, Object.keys(headers).map(k => k + '=' + headers[k]).join('||') + q + b));
  if (b) headers['Content-Type'] = 'application/json';
  const r = await http({ method, url: a.endpoint + path + (q ? '?encdata=' + encodeURIComponent(q) : ''), headers, body: b ? JSON.stringify({ encdata: b }) : undefined, timeout: 15000 });
  let j; try { j = JSON.parse(r.body); } catch (e) { throw new Error('Tuya odpowiedziała błędem ' + r.status); }
  if (!j.success) throw new Error('Tuya: ' + (j.msg || j.code));
  if (typeof j.result !== 'string') return j.result;
  const d = bytes.fromB64(j.result), t = bytes.text(crypto.gcmDecrypt(secret, d.slice(0, 12), d.slice(12), ''));
  try { return JSON.parse(t); } catch (e) { return t; }
}

async function cloudKeys(input) {
  const host = HOSTS[input.region || 'eu'];
  const cid = String(input.accessId || '').trim(), secret = String(input.secret || '').trim();
  if (!host || !cid || !secret) throw new Error('Wpisz Access ID i Access Secret');
  let token = '';
  const call = async path => {
    const t = String(Date.now());
    const text = cid + token + t + 'GET\n' + bytes.hex(crypto.sha256('')) + '\n\n' + path;
    const headers = { client_id: cid, t, sign_method: 'HMAC-SHA256', sign: bytes.hex(crypto.hmac(secret, text)).toUpperCase() };
    if (token) headers.access_token = token;
    const r = await http({ url: 'https://' + host + path, headers, timeout: 20000 });
    let j; try { j = JSON.parse(r.body); } catch (e) { throw new Error('Tuya odpowiedziała błędem ' + r.status); }
    if (!j.success) throw new Error('Tuya: ' + (j.msg || j.code));
    return j.result;
  };
  token = (await call('/v1.0/token?grant_type=1')).access_token;
  const list = [];
  let row = '';
  for (let i = 0; i < 50; i++) {
    const r = await call('/v1.0/iot-01/associated-users/devices?' + (row ? 'last_row_key=' + encodeURIComponent(row) + '&' : '') + 'size=50');
    list.push(...(r.devices || []));
    row = r.last_row_key;
    if (!r.has_more) break;
  }
  if (!list.length) return { message: 'Konto działa, ale nie ma na nim urządzeń. Połącz projekt z aplikacją Smart Life w zakładce Devices.' };
  return { message: take(list) };
}

const target = id => {
  const [dev, dp] = id.split('.');
  const l = links[dev];
  if (!l) throw new Error('To urządzenie czeka na klucz');
  const p = parts(l.dev, l.dps).find(x => dp ? x.dp === dp : x.dp === '1' || x.dp === '20') || { dp: dp || '1' };
  return { l, p };
};

module.exports = {
  async start() {
    for (const port of [6666, 6667, 7000]) {
      try { net.udp(port, (b, ip) => { try { found(b, ip); } catch (e) { log('wykrywanie:', e.message || e); } }); }
      catch (e) { log('port', port, e.message || e); }
    }
    connect();
  },
  async action(id, what) {
    const { l, p } = target(id);
    await l.set({ [p.dp]: what === 'on' ? true : what === 'off' ? false : !l.dps[p.dp] });
  },
  async level(id, _, v) {
    const { l, p } = target(id);
    if (!p.level) throw new Error('Tego urządzenia nie da się ściemniać');
    if (v <= 0) return l.set({ [p.dp]: false });
    const dps = { [p.level]: unpct(p, v) };
    if (!l.dps[p.dp]) dps[p.dp] = true;
    await l.set(dps);
  },
  suggest(field) {
    if (field !== 'forget') return null;
    return Object.keys(known).filter(id => !known[id].sub).map(id => ({ value: id, label: known[id].name || id, note: known[id].ip || id }));
  },
  async setup(step, input) {
    if (step === 'account') return startLogin(String(input.code || '').trim());
    if (step === 'scan') return finishLogin();
    if (step === 'cloud') return cloudKeys(input);
    const id = String(input.id || '').trim();
    if (!id) throw new Error('Wpisz ID urządzenia');
    if (step === 'forget') {
      if (!known[id]) throw new Error('Nie mam takiego urządzenia');
      delete known[id]; save(); connect();
      return { message: 'Usunięto.' };
    }
    const key = String(input.key || '').trim();
    if (bytes.from(key).length !== 16) throw new Error('Klucz lokalny powinien mieć 16 znaków');
    if (links[id]) { links[id].stop(); delete links[id]; }
    known[id] = Object.assign({}, known[id], seen[id], { name: String(input.name || '').trim() || 'Tuya ' + id.slice(-5), key });
    if (input.ip) known[id].ip = String(input.ip).trim();
    save(); connect();
    return { message: known[id].ip ? 'Dodano. Łączę się z urządzeniem.' : 'Dodano. Czekam, aż urządzenie odezwie się w sieci.' };
  }
};
