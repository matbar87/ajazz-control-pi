// Lokalny protokół Tuya 3.1, 3.3, 3.4 i 3.5. Opis protokołu: github.com/jasonacox/tinytuya
const CMD = { START: 3, RESP: 4, FINISH: 5, CONTROL: 7, STATUS: 8, HEART: 9, QUERY: 10, CONTROL_NEW: 13, QUERY_NEW: 16, REFRESH: 18 };
const UDP_KEY = crypto.md5('yGAdlopoPVldABfn'), ASK = 0x25;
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
  // Próba pod podanym adresem (guess) sprawdza tylko, czy odpowiada tam to urządzenie.
  constructor(id, guess) {
    this.id = id; this.dps = {}; this.online = false; this.why = tr('Szukam w sieci'); this.seq = 1;
    this.fails = 0; this.waiting = []; this.closed = false; this.guess = guess;
    this.far = null; // to, co o urządzeniu wie konto: { on, at, dps, codes }
    if (!guess && !this.dev.sub) this.loop();
  }
  get dev() { return this.guess ? Object.assign({}, known[this.id], this.guess) : known[this.id]; }
  get cloud() { return !this.online && !!account && !!this.far && this.far.on && time.mono() - this.far.at < 120000; } // konto pytamy co 30 s
  get now() { return this.online ? this.dps : this.cloud ? this.far.dps : null; }

  async loop() {
    while (!this.closed && this.dev) {
      if (this.dev.ip) {
        try { await this.session(); } catch (e) { this.why = String(e.message || e); }
      }
      const was = this.online;
      this.down();
      if (this.closed) return;
      if (was) pollSoon(1000);
      this.fails++;
      // Urządzenia źle znoszą gęste próby, więc nawet po ogłoszeniu w sieci zostaje kilka sekund przerwy.
      const from = Date.now(), until = from + Math.min(5000 * this.fails, 60000);
      while (Date.now() < until && !(this.poke && Date.now() > from + 2500) && !this.closed) await sleep(500);
      this.poke = false;
    }
  }
  down() {
    this.online = false; this.conn = null; this.drop(tr('Urządzenie się rozłączyło'));
    publish();
  }
  drop(why) {
    for (const w of this.waiting.splice(0)) w.reject(new Error(why));
  }
  stop() { this.closed = true; if (this.conn) this.conn.close(); }

  async session() {
    const d = this.dev;
    this.real = bytes.from(d.key);
    if (this.real.length !== 16) throw new Error(tr('Klucz lokalny powinien mieć 16 znaków'));
    this.ver = Number(d.version || 3.3);
    this.key = this.real; this.buf = new Uint8Array(0);
    const c = await net.tcp({ host: d.ip, port: 6668, timeout: 5000 }).catch(e => { throw new Error(tr`Nie łączy się w sieci domowej (${d.ip}): ${e.message}`); });
    this.conn = c; this.last = Date.now();
    const gone = new Promise(r => c.onClose = () => { this.drop(tr('Urządzenie przerwało połączenie')); r(); });
    c.onData = b => this.data(b);
    try {
      if (this.ver >= 3.4) await this.handshake();
      this.query();
      await this.first();
      if (this.guess) return;
      this.online = true; this.fails = 0; this.why = ''; publish();
      let ticks = 0;
      while (this.conn === c && !this.closed) {
        const r = await Promise.race([gone.then(() => 'gone'), sleep(10000)]);
        if (r === 'gone') return;
        if (Date.now() - this.last > 35000) throw new Error(tr('Urządzenie przestało odpowiadać'));
        this.send(CMD.HEART, bytes.from('{}'));
        // Pobór mocy wiele gniazdek podaje dopiero po pytaniu.
        if (++ticks % 3 === 0 && ('19' in this.dps)) this.refresh();
      }
    } finally { c.close(); }
  }

  // Niektóre urządzenia na zwykłe pytanie milczą, a odpowiadają dopiero na listę punktów danych.
  async first() {
    const got = ms => this.wait(f => f.dps, ms);
    try { await got(this.guess ? 2500 : 5000); return; } catch (e) { if (this.guess || !this.conn) throw e; }
    try {
      if (this.ver < 3.4) { this.device22 = !this.device22; this.query(); }
      this.refresh();
      await got(4000);
    } catch (e) { throw new Error(tr('Brak danych. Klucz lokalny może być nieaktualny')); }
  }

  async handshake() {
    const local = crypto.random(16);
    this.send(CMD.START, local);
    const f = await this.wait(x => x.cmd === CMD.RESP, this.guess ? 2500 : 4000).catch(() => { throw new Error(tr('Urządzenie odrzuciło klucz lokalny')); });
    const remote = f.body.slice(0, 16);
    if (!bytes.equal(crypto.hmac(this.real, local), f.body.slice(16, 48))) throw new Error(tr('Klucz lokalny jest nieprawidłowy'));
    this.send(CMD.FINISH, crypto.hmac(this.real, remote));
    const mix = local.map((x, i) => x ^ remote[i]);
    this.key = this.ver >= 3.5 ? crypto.gcmEncrypt(this.real, local.slice(0, 12), mix, new Uint8Array(0)).slice(0, 16)
      : crypto.ecbEncrypt(this.real, mix, false);
  }

  send(cmd, payload) {
    if (!this.conn) throw new Error(tr('Urządzenie jest niedostępne'));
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
      setTimeout(() => { const i = this.waiting.indexOf(w); if (i >= 0) { this.waiting.splice(i, 1); reject(new Error(tr('Urządzenie nie odpowiada'))); } }, ms);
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
    if (this.cloud) return this.order(dps);
    if (!this.online) throw new Error(this.why || tr('Urządzenie jest niedostępne'));
    const t = Math.floor(Date.now() / 1000);
    if (this.ver >= 3.4) this.send(CMD.CONTROL_NEW, bytes.from(JSON.stringify({ protocol: 5, t, data: { dps } })));
    else this.send(CMD.CONTROL, bytes.from(JSON.stringify({ devId: this.id, uid: this.id, t: String(t), dps })));
    const changed = Object.keys(dps).some(k => this.dps[k] !== dps[k]);
    if (changed) await this.wait(f => f.dps && Object.keys(dps).some(k => k in f.dps), 5000);
  }
  // Polecenie przez konto.
  async order(dps) {
    const f = this.far;
    const commands = Object.keys(dps).map(k => ({ code: f.codes[k], value: dps[k] }));
    if (commands.some(c => !c.code)) throw new Error(tr('Tego polecenia nie da się wysłać przez internet'));
    await ask('POST', `/v1.1/m/thing/${this.id}/commands`, null, { commands });
    Object.assign(f.dps, dps); publish(); pollSoon(3000);
  }
}

// ---- konto jako rezerwa ----

// Nazwy z konta na numery punktów danych, takie same jak w połączeniu lokalnym.
function fromCloud(list) {
  const dps = {}, codes = {}, has = c => list.some(s => s.code === c);
  const old = has('bright_value') && !has('bright_value_v2'); // starsze żarówki mają jasność 25–255
  for (const { code, value } of list) {
    const n = /^switch_([1-8])$/.exec(code);
    const dp = n ? n[1] : { switch: '1', switch_led: old ? '1' : '20', switch_led_1: '1', bright_value_v2: '22', bright_value: '3', bright_value_1: '2', cur_power: '19' }[code];
    if (dp && !(dp in dps)) { dps[dp] = value; codes[dp] = code; }
  }
  return { dps, codes };
}
function heard(d) { // stan urządzenia z konta
  const l = links[d.id];
  if (!l) return;
  l.far = Object.assign({ on: d.online !== false, at: time.mono() }, fromCloud(d.status || []));
  if (!l.online && !l.far.on) l.why = tr('Wyłączone z prądu albo bez Wi‑Fi');
}

let renewing = null;
const keep = a => { account = a; store.set('account', a); };
async function renew(old) {
  const r = await share(old, 'GET', '/v1.0/m/token/' + old.refresh_token);
  if (!r || !r.accessToken) throw Object.assign(new Error(tr('Tuya nie odnowiła dostępu')), { api: true });
  if (account === old) keep(Object.assign({}, old, { access_token: r.accessToken, refresh_token: r.refreshToken, until: Date.now() + (r.expireTime || 7200) * 1000 }));
}
// Zapytanie do zapamiętanego konta; kończący się dostęp odnawia się sam.
async function ask(method, path, query, body) {
  if (!account) throw new Error(tr('Zaloguj się jeszcze raz aplikacją Smart Life'));
  if (account.until - Date.now() < 60000) await (renewing = renewing || renew(account).finally(() => { renewing = null; }));
  return share(account, method, path, query, body);
}

let pollAt = 0, refused = 0, trouble = '';
// O jedno urządzenie, którego nie ma już na koncie, Tuya może odmówić całej odpowiedzi; wtedy pytamy o każde osobno.
async function details(ids) {
  const get = some => ask('GET', '/v1.0/m/life/ha/devices/detail', { devIds: some.join(',') });
  try { return await get(ids) || []; } catch (e) {
    if (!e.api || ids.length < 2) throw e;
    const out = []; let bad = e, good = false;
    for (const id of ids) try { out.push(...(await get([id]) || [])); good = true; } catch (x) { if (!x.api) throw x; bad = x; }
    if (!good) throw bad;
    return out;
  }
}
function pollSoon(ms) { pollAt = Math.min(pollAt, Date.now() + ms); }
async function poll() {
  const ids = Object.keys(links).filter(id => !links[id].online && known[id].home); // tylko urządzenia z tego konta
  let n = 0;
  try { for (let i = 0; i < ids.length; i += 20) for (const d of await details(ids.slice(i, i + 20))) { heard(d); n++; } } catch (e) { if (!e.api) throw e; log(tr('konto Tuya:'), e.message); }
  if (!n && ids.length) for (const d of await homes(ask)) heard(d); // tą drogą przyszła lista przy logowaniu
  refused = 0; trouble = '';
}
async function watchAccount() {
  for (;;) {
    await sleep(500);
    if (!account || Date.now() < pollAt) continue;
    pollAt = Date.now() + 30000;
    try { await poll(); } catch (e) {
      log(tr('konto Tuya:'), e.message || e);
      // Konto zostaje, bo odmowa bywa chwilowa; pytamy tylko rzadziej.
      if (++refused < 3) { /* może zaraz przejdzie */ }
      else if (e.api) { pollAt = Date.now() + 600000; trouble = tr`Konto Smart Life odmawia odpowiedzi (${e.message}). Jeśli to nie minie, zaloguj się jeszcze raz`; }
      else trouble = tr`Nie mogę połączyć się z kontem Smart Life: ${e.message || e}`;
    }
    publish();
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
  let on = 0, all = 0;
  for (const id in known) {
    const d = known[id], l = links[id];
    if (!l) continue;
    const live = l.now;
    if (d.sub && !(l.far && Object.keys(l.far.dps).length)) continue; // czujniki i inne, których panel nie obsługuje
    all++;
    if (live) on++;
    // Gdy urządzenie zniknie z sieci, lista gniazd zostaje taka, jaka była.
    if (live && Object.keys(live).some(k => !(k in (d.last || {})))) { d.last = Object.assign({}, d.last, live); save(); }
    const dps = live || d.last || (l.far || {}).dps || {};
    const list = parts(d, dps);
    for (const p of list.length ? list : [{ dp: '1' }]) {
      const v = !!live && dps[p.dp] === true;
      const e = {
        id: p.dp === '1' || p.dp === '20' ? id : id + '.' + p.dp,
        name: p.many ? d.name + ' ' + p.dp : d.name, kind: p.light ? 'light' : 'switch', detail: p.light ? tr('lampa') : tr('gniazdko'),
        icon: d.icon || ICONS[d.category] || (p.light ? 'lamp' : 'plug'),
        link: l.online ? tr('Lokalnie') : live ? tr('Przez internet') : tr('Brak połączenia'),
        state: !live ? 'offline' : v ? 'on' : 'off', status: !live ? l.why || tr('Szukam w sieci') : v ? tr('Włączone') : tr('Wyłączone'),
        actions: [{ id: 'toggle', label: tr('Przełącz') }, { id: 'on', label: tr('Włącz') }, { id: 'off', label: tr('Wyłącz') }], levels: []
      };
      if (p.level) {
        const n = pct(p, dps[p.level]);
        e.levels.push({ id: 'brightness', label: tr('Jasność'), value: v ? n : 0 });
        if (v) { e.big = n + '%'; e.status = tr('Włączone, ') + n + '%'; }
      } else if (v && typeof dps[19] === 'number' && !p.many) {
        const w = dps[19] / 10;
        e.status = tr('Włączone, ') + (w < 10 ? num(w.toFixed(1)) : Math.round(w)) + ' W';
      }
      out.push(e);
    }
  }
  for (const id in seen) if (!known[id]) out.push({ id, name: 'Tuya ' + id.slice(-5), kind: 'switch', detail: id, icon: 'key', state: 'offline', link: seen[id].ip, status: tr('Czeka na klucz'), label: tr('Brak klucza') });
  entities.set(out);
  const n = all, k = Object.keys(seen).filter(x => !known[x]).length;
  if (login) return status(tr('Czekam na potwierdzenie w aplikacji Smart Life'), 'busy');
  if (reading) return status(tr('Pobieram urządzenia z konta'), 'busy');
  if (failed && !on) return status(failed, false);
  if (trouble && on < n) return status(trouble, on > 0);
  if (n && on < n && Date.now() < fresh) return status(tr`Łączę się z urządzeniami: ${on} z ${n}`, 'busy');
  if (n > on && !account) return status(tr`Połączone urządzenia: ${on} z ${n}. ` + tr('Zaloguj się niżej aplikacją Smart Life, a te, których nie widać w sieci domowej, zadziałają przez internet'), on > 0);
  status(n ? tr`Połączone urządzenia: ${on} z ${n}` + (k ? tr`, bez klucza: ${k}` : '') : k ? tr`Znalezione urządzenia bez klucza: ${k}` : tr('Połącz konto Smart Life'), on > 0);
}

// Tyle trwa pierwsze szukanie; dopiero potem brak połączenia to kłopot, o którym trzeba powiedzieć.
let fresh = 0, reading = false;
function hurry() { fresh = Date.now() + 45000; asked = 0; swept = 0; setTimeout(publish, 45100); }

function save() { store.set('devices', known); }

function connect() {
  for (const id in links) if (!known[id] || known[id].sub && !account) { links[id].stop(); delete links[id]; }
  for (const id in known) if ((!known[id].sub || account) && !links[id]) links[id] = new Link(id);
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
  spoke[msg.ip || ip] = true;
  const at = msg.ip || ip, version = String(msg.version || '3.3');
  const d = known[id];
  if (!d) { if (!seen[id]) { seen[id] = { ip: at, version }; publish(); } return; }
  if (d.ip !== at || d.version !== version) {
    const l = links[id], moved = d.ip !== at;
    d.ip = at; d.version = version; save();
    if (l) { l.poke = true; if (l.conn && (moved || !l.online)) l.conn.close(); }
  } else if (links[id] && !links[id].online) links[id].poke = true;
}

// Nowsze urządzenia (3.5) nie ogłaszają się same: odpowiadają dopiero na takie pytanie, jakie wysyła aplikacja.
const spoke = {}; // adresy, które już się ogłosiły, więc wiadomo, co tam jest
let caller = null, asked = 0, swept = 0;
function call() {
  for (const ip of net.addresses()) {
    const q = frame66(0, ASK, bytes.from(JSON.stringify({ from: 'app', ip })), UDP_KEY);
    for (const to of ['255.255.255.255', ip.replace(/\d+$/, '255')]) caller.send(q, to, 7000);
  }
}
// Gdy któreś nadal milczy, sprawdza adresy, pod którymi coś słucha na porcie Tuya, kluczami brakujących urządzeń.
async function sweep() {
  const lost = () => Object.keys(links).filter(id => !links[id].online && !known[id].sub);
  const ips = (await net.scan(6668)).filter(ip => !spoke[ip] && !Object.keys(links).some(id => links[id].online && known[id].ip === ip));
  await Promise.all(ips.map(async ip => {
    for (const version of ['3.4', '3.5', '3.3']) for (const id of lost()) {
      const l = new Link(id, { ip, version });
      try { await l.session(); } catch (e) { continue; } finally { l.stop(); }
      if (!links[id] || links[id].online) return;
      Object.assign(known[id], { ip, version }); save(); links[id].poke = true;
      return;
    }
  }));
}
async function search() {
  const from = Date.now();
  for (;;) {
    await sleep(1000);
    const lost = Object.keys(links).some(id => !links[id].online && !known[id].sub);
    if (!lost && Object.keys(known).length) continue;
    const t = Date.now();
    if (caller && t - asked > (t < fresh || t - from < 60000 ? 6000 : 30000)) { asked = t; try { call(); } catch (e) { log('szukanie:', e.message || e); } }
    if (lost && t > fresh - 30000 && t - swept > 900000) { swept = t; await sweep().catch(e => log(tr('sprawdzanie adresów:'), e.message || e)); }
  }
}

// ---- konto i klucze ----

// Zapisuje klucze z konta i łączy się z urządzeniami.
function take(list, home) {
  let n = 0;
  if (home) for (const id in known) delete known[id].home;
  for (const d of list) {
    if (!d.local_key) continue;
    const old = known[d.id];
    const changed = old && old.key !== d.local_key;
    known[d.id] = Object.assign({}, old, { name: d.name, key: d.local_key, category: d.category, sub: !!d.sub || undefined }, home && { home: true });
    if (changed && links[d.id]) { links[d.id].stop(); delete links[d.id]; }
    if (seen[d.id]) Object.assign(known[d.id], seen[d.id]);
    if (!d.sub) n++;
  }
  save(); connect();
  if (account) for (const d of list) heard(d);
  const more = list.filter(d => d.sub && links[d.id] && links[d.id].far && Object.keys(links[d.id].far.dps).length).length, sub = list.filter(d => d.sub).length - more;
  hurry(); publish();
  return tr`Znalezione urządzenia: ${n + more}. Łączę się z nimi.` + (sub ? tr` Pominięto czujniki i inne urządzenia za bramką: ${sub}.` : '');
}

// Logowanie kodem QR w aplikacji Smart Life albo Tuya Smart. Tą drogą łączy się z Tuya Home Assistant,
// a jego identyfikator jest jawny. Zgodę daje użytkownik w aplikacji, hasła panel nie widzi.
const QR = 'https://apigw.iotbing.com/v1.0/m/life/home-assistant/qrcode/tokens', CLIENT = 'HA_3y9q4ak7g4ephrvke';
let account = store.get('account') || null; // { endpoint, access_token, refresh_token, terminal_id, until }
let login = null, done = null, failed = ''; // login: { code, token, until }
async function askQR(url, method) {
  const r = await http({ method, url, timeout: 15000 });
  try { return JSON.parse(r.body); } catch (e) { throw new Error(tr('Tuya odpowiedziała błędem ') + r.status); }
}
async function startLogin(code) {
  if (!/^\w{3,40}$/.test(code)) throw new Error(tr('Wpisz kod użytkownika z aplikacji Smart Life'));
  const j = await askQR(`${QR}?clientid=${CLIENT}&usercode=${code}&schema=haauthorize`, 'POST');
  if (!j.success || !j.result || !j.result.qrcode) throw new Error(tr('Tuya nie przyjęła kodu użytkownika: ') + (j.msg || j.code));
  login = { code, token: j.result.qrcode, until: Date.now() + 300000 }; done = null; failed = '';
  watch(login); publish();
  return { qr: 'tuyaSmart--qrLogin?token=' + login.token, then: 'scan', message: tr('Zeskanuj ten kod w aplikacji Smart Life i potwierdź'), help: tr('Skaner jest w samej aplikacji Smart Life: na ekranie głównym dotknij + w prawym górnym rogu i wybierz Skanuj. Osobna aplikacja do kodów nie jest potrzebna.') };
}
// Na zgodę czeka sam panel, a nie strona: telefon zamyka ją w tle, gdy użytkownik przechodzi do Smart Life.
async function watch(me) {
  while (login === me) {
    await new Promise(ok => setTimeout(ok, 2500));
    if (login !== me) return;
    let j; try { j = await askQR(`${QR}/${encodeURIComponent(me.token)}?clientid=${CLIENT}&usercode=${me.code}`, 'GET'); } catch (e) { j = {}; }
    if (login !== me) return;
    if (j.success && j.result && j.result.access_token) { login = null; reading = true; publish(); done = collect(j.result); await done.catch(e => { failed = e.message; }); reading = false; }
    else if (Date.now() > me.until) { login = null; failed = tr('Kod QR stracił ważność. Pokaż nowy'); }
  }
  publish();
}
function finishLogin() { // wynik zostaje, bo telefon mógł nie odebrać odpowiedzi
  if (done) return done;
  if (login) return { wait: true };
  throw new Error(failed || tr('Zacznij łączenie od nowa'));
}
async function homes(ask) { // wszystkie urządzenia z konta
  const list = [];
  for (const h of await ask('GET', '/v1.0/m/life/users/homes') || []) list.push(...(await ask('GET', '/v1.0/m/life/ha/home/devices', { homeId: String(h.ownerId) }) || []));
  return list;
}
async function collect(a) {
  const list = await homes((...x) => share(a, ...x));
  await logout();
  keep({ endpoint: a.endpoint, access_token: a.access_token, refresh_token: a.refresh_token, terminal_id: a.terminal_id, until: Date.now() + (a.expire_time || 7200) * 1000 });
  refused = 0; trouble = ''; pollAt = Date.now() + 30000;
  if (!list.length) throw new Error(tr('Na tym koncie nie ma urządzeń. Udostępnione od innej osoby musi połączyć jej konto'));
  return { message: take(list, true) };
}
async function logout() {
  const a = account;
  if (!a) return;
  keep(null);
  await share(a, 'POST', '/v1.0/m/token/terminal/expire', null, { accessToken: a.access_token, terminalId: a.terminal_id }).catch(e => log(tr('wylogowanie z Tuya:'), e.message));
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
  let j; try { j = JSON.parse(r.body); } catch (e) { throw new Error(tr('Tuya odpowiedziała błędem ') + r.status); }
  if (!j.success) throw Object.assign(new Error('Tuya: ' + (j.msg || j.code)), { api: true });
  if (typeof j.result !== 'string') return j.result;
  const d = bytes.fromB64(j.result), t = bytes.text(crypto.gcmDecrypt(secret, d.slice(0, 12), d.slice(12), ''));
  try { return JSON.parse(t); } catch (e) { return t; }
}

async function cloudKeys(input) {
  const host = HOSTS[input.region || 'eu'];
  const cid = String(input.accessId || '').trim(), secret = String(input.secret || '').trim();
  if (!host || !cid || !secret) throw new Error(tr('Wpisz Access ID i Access Secret'));
  let token = '';
  const call = async path => {
    const t = String(Date.now());
    const text = cid + token + t + 'GET\n' + bytes.hex(crypto.sha256('')) + '\n\n' + path;
    const headers = { client_id: cid, t, sign_method: 'HMAC-SHA256', sign: bytes.hex(crypto.hmac(secret, text)).toUpperCase() };
    if (token) headers.access_token = token;
    const r = await http({ url: 'https://' + host + path, headers, timeout: 20000 });
    let j; try { j = JSON.parse(r.body); } catch (e) { throw new Error(tr('Tuya odpowiedziała błędem ') + r.status); }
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
  if (!list.length) return { message: tr('Konto działa, ale nie ma na nim urządzeń. Połącz projekt z aplikacją Smart Life w zakładce Devices.') };
  return { message: take(list) };
}

const target = id => {
  const [dev, dp] = id.split('.');
  const l = links[dev];
  if (!l) throw new Error(tr('To urządzenie czeka na klucz'));
  const p = parts(l.dev, l.now || l.dps).find(x => dp ? x.dp === dp : x.dp === '1' || x.dp === '20') || { dp: dp || '1' };
  return { l, p };
};

module.exports = {
  async start() {
    for (const port of [6666, 6667, 7000]) {
      try { const u = net.udp(port, (b, ip) => { try { found(b, ip); } catch (e) { log(tr('wykrywanie:'), e.message || e); } }); if (port === 7000) caller = u; }
      catch (e) { log('port', port, e.message || e); }
    }
    connect(); hurry(); search(); watchAccount();
  },
  async action(id, what) {
    const { l, p } = target(id);
    await l.set({ [p.dp]: what === 'on' ? true : what === 'off' ? false : !(l.now || {})[p.dp] });
  },
  async level(id, _, v) {
    const { l, p } = target(id);
    if (!p.level) throw new Error(tr('Tego urządzenia nie da się ściemniać'));
    if (v <= 0) return l.set({ [p.dp]: false });
    const dps = { [p.level]: unpct(p, v) };
    if (!(l.now || {})[p.dp]) dps[p.dp] = true;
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
    if (step === 'logout') {
      if (!account) throw new Error(tr('Panel nie jest połączony z kontem'));
      await logout(); connect(); publish();
      return { message: tr('Odłączono konto. Urządzenia w sieci domowej działają dalej.') };
    }
    const id = String(input.id || '').trim();
    if (!id) throw new Error(tr('Wpisz ID urządzenia'));
    if (step === 'forget') {
      if (!known[id]) throw new Error(tr('Nie mam takiego urządzenia'));
      delete known[id]; save(); connect();
      return { message: tr('Usunięto.') };
    }
    const key = String(input.key || '').trim();
    if (bytes.from(key).length !== 16) throw new Error(tr('Klucz lokalny powinien mieć 16 znaków'));
    if (links[id]) { links[id].stop(); delete links[id]; }
    known[id] = Object.assign({}, known[id], seen[id], { name: String(input.name || '').trim() || 'Tuya ' + id.slice(-5), key });
    if (input.ip) known[id].ip = String(input.ip).trim();
    save(); connect();
    return { message: known[id].ip ? tr('Dodano. Łączę się z urządzeniem.') : tr('Dodano. Czekam, aż urządzenie odezwie się w sieci.') };
  }
};
