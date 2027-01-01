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
    this.far = null; // to, co o urządzeniu wie konto: { on, at, dps, codes, all }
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
        if (this.online && f.cmd === CMD.STATUS) gain(this, dps);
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
  const all = {};
  for (const { code, value } of list) all[code] = value;
  return { dps, codes, all };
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

let pollAt = 0, refused = 0, trouble = '', round = 0;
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
  const whole = round++ % 10 === 0; // to, czego nie widać w sieci domowej, panel sprawdza też u urządzeń, które tam są
  const ids = Object.keys(links).filter(id => (whole || !links[id].online) && known[id].home); // tylko urządzenia z tego konta
  let n = 0;
  try { for (let i = 0; i < ids.length; i += 20) for (const d of await details(ids.slice(i, i + 20))) { heard(d); n++; } } catch (e) { if (!e.api) throw e; log(tr('konto Tuya:'), e.message); }
  if (!n && ids.length) for (const d of await homes(ask)) heard(d); // tą drogą przyszła lista przy logowaniu
  refused = 0; trouble = ''; study();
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

// ---- wszystko, co urządzenie podaje ----

// Konto zna spis odczytów i ustawień każdego urządzenia. Raz pobrany spis zostaje na panelu, więc potem
// te same wartości panel czyta i zmienia w sieci domowej, a przez konto tylko to, czego tam nie ma.
const specs = store.get('specs') || {}; // id → { v, at, codes: kod → { t, w, u, s, a, b, d, r, dp, k, sum, seen }, sum }
const SPEC = 1, DAY = 86400000;
const TYPES = { boolean: 'B', bool: 'B', integer: 'I', value: 'I', enum: 'E', bitmap: 'M', fault: 'M', string: 'S', raw: 'S', json: 'S' };
const HIDE = /^(factory_reset|device_restart|reset_.*|.*_reset|test_bit|.*_coe|temp_unit_convert|c_f|scene_data.*|control_data.*|music_data.*)$/;
// Gniazdka z pomiarem mają te punkty zawsze pod tymi samymi numerami, więc działają też bez konta.
const METER = { countdown_1: { t: 'I', w: 1, u: 's', s: 0, a: 0, b: 86400, dp: '9' }, cur_power: { t: 'I', u: 'W', s: 1, dp: '19' }, cur_voltage: { t: 'I', u: 'V', s: 1, dp: '20' }, cur_current: { t: 'I', u: 'mA', s: 0, dp: '18' } };

const loose = s => { try { return typeof s === 'string' ? JSON.parse(s) || {} : s || {}; } catch (e) { return {}; } };
async function learn(id) {
  const s = await ask('GET', `/v1.1/m/life/${id}/specifications`) || {}, codes = {};
  for (const [list, w] of [[s.status, 0], [s.functions, 1]]) for (const f of list || []) {
    const t = TYPES[String(f.type).toLowerCase()], v = loose(f.values);
    if (!t || HIDE.test(f.code) || t === 'S' && !/^(phase_[abc]|colour_data.*)$/.test(f.code)) continue;
    const c = codes[f.code] = Object.assign(codes[f.code] || {}, { t });
    if (w) c.w = 1;
    if (t === 'I') Object.assign(c, { u: String(v.unit || ''), s: +v.scale || 0, a: +v.min || 0, b: +v.max || 0, d: +v.step || 1 });
    if (t === 'E' && Array.isArray(v.range)) c.r = v.range.map(String);
    if (t === 'M' && Array.isArray(v.label)) c.r = v.label.map(String);
  }
  const mild = e => { if (!e.api) throw e; return null; };
  const q = await ask('GET', `/v1.0/m/life/devices/${id}/status`).catch(mild);
  for (const r of q && q.dpStatusRelationDTOS || []) {
    const c = codes[r.statusCode];
    if (!c || r.supportLocal === false) continue;
    if (r.valueConvert === 'enum') { c.k = {}; const m = loose(r.enumMappingMap); for (const x in m) if (m[x] && m[x].value !== undefined) c.k[x] = m[x].value; }
    else if (r.valueConvert !== 'default' && !/^dj_v[12]_(color|hsv)_alg$/.test(r.valueConvert)) continue;
    c.dp = String(r.dpId);
  }
  const g = await ask('GET', `/v1.0/m/life/ha/${id}/dp-report-types`).catch(mild);
  for (const r of Array.isArray(g) ? g : []) if (r.report_type === 'sum' && codes[r.dp_code]) codes[r.dp_code].sum = 1;
  return codes;
}
let studying = false;
async function study() {
  if (studying || !account) return;
  studying = true;
  try {
    for (const id of Object.keys(links)) {
      const old = specs[id], now = Date.now();
      if (!known[id] || !known[id].home || old && old.v === SPEC && (old.codes || now - old.at < DAY)) continue;
      const next = { v: SPEC, at: now };
      try { next.codes = await learn(id); } catch (e) { if (!e.api) throw e; log(tr('spis odczytów Tuya:'), known[id] && known[id].name, e.message); }
      if (!known[id]) continue;
      if (old && old.sum) next.sum = old.sum;
      specs[id] = next; saveSpecs(); publish();
      await sleep(200);
    }
  } catch (e) { log(tr('spis odczytów Tuya:'), e.message || e); } finally { studying = false; }
}
let specsAt = 0;
function saveSpecs() { specsAt = Date.now(); store.set('specs', specs); }

const codesOf = (id, dps) => {
  const s = specs[id];
  if (s && s.codes) return s.codes;
  return dps && typeof dps[20] === 'number' && typeof dps[19] === 'number' ? METER : {};
};
const hex = (s, a, b) => parseInt(s.slice(a, b), 16) || 0;
// Wartość odczytu tak, jak nazywa ją konto.
function val(l, code, c) {
  if (l.online && c.dp && c.dp in l.dps) {
    const v = l.dps[c.dp];
    if (code.startsWith('colour_data')) { // w sieci domowej barwa to liczby szesnastkowe w jednym napisie
      const s = String(v);
      return s.length === 12 ? { h: hex(s, 0, 4), s: hex(s, 4, 8), v: hex(s, 8, 12) } : { h: hex(s, 6, 10), s: hex(s, 10, 12), v: hex(s, 12, 14) };
    }
    return c.k && String(v) in c.k ? c.k[v] : v;
  }
  const v = l.far && l.far.all ? l.far.all[code] : undefined;
  return code.startsWith('colour_data') && v !== undefined ? loose(v) : v;
}
// Zmienia odczyty nazwane tak jak na koncie: w sieci domowej, gdy się da, a inaczej przez internet.
async function tune(l, want) {
  const cs = codesOf(l.id, l.dps), dps = {};
  if (l.online && Object.keys(want).every(k => cs[k] && cs[k].dp && !k.startsWith('colour_data'))) {
    for (const k in want) {
      const c = cs[k], raw = c.k ? Object.keys(c.k).find(x => c.k[x] === want[k]) : undefined, was = l.dps[c.dp];
      dps[c.dp] = raw === undefined ? want[k] : typeof was === 'boolean' ? raw === 'true' : typeof was === 'number' ? +raw : raw;
    }
    return l.set(dps);
  }
  if (!l.now) throw new Error(l.why || tr('Urządzenie jest niedostępne'));
  if (!account || !l.dev.home) throw new Error(tr('To ustawienie działa tylko przez konto Smart Life. Zaloguj się nim w ustawieniach modułu'));
  const commands = Object.keys(want).map(code => ({ code, value: want[code] }));
  await ask('POST', `/v1.1/m/thing/${l.id}/commands`, null, { commands });
  if (l.far && l.far.all) Object.assign(l.far.all, want);
  publish(); pollSoon(3000);
}
// Licznik takiego gniazdka podaje tylko to, co przybyło od ostatniej wiadomości, więc sumuje to panel.
function gain(l, dps) {
  const s = specs[l.id], cs = s && s.codes || {};
  for (const code in cs) {
    const c = cs[code];
    if (!c.sum || !(c.dp in dps) || !(dps[c.dp] > 0)) continue;
    const day = today(), m = (s.sum = s.sum || {})[code] = s.sum[code] || { day, now: 0, all: 0 };
    if (m.day !== day) { m.day = day; m.now = 0; }
    m.now += dps[c.dp]; m.all += dps[c.dp];
    if (Date.now() - specsAt > 1800000) saveSpecs(); // karta pamięci nie lubi zapisu co chwilę
  }
}
const today = () => { const d = new Date(); return d.getFullYear() + '-' + (d.getMonth() + 1) + '-' + d.getDate(); };

const NAMES = {
  temp_current: tr('Temperatura'), va_temperature: tr('Temperatura'), temp_indoor: tr('Temperatura'), sensor_temperature: tr('Temperatura'), temp_outdoor: tr('Temperatura na dworze'), temp_current_external: tr('Temperatura sondy'), ext_temp: tr('Temperatura sondy'), temp_set: tr('Ustawiona temperatura'),
  va_humidity: tr('Wilgotność'), humidity_value: tr('Wilgotność'), humidity_current: tr('Wilgotność'), humidity_indoor: tr('Wilgotność'), sensor_humidity: tr('Wilgotność'), humidity: tr('Wilgotność'), humidity_outdoor: tr('Wilgotność na dworze'), humidity_set: tr('Ustawiona wilgotność'), dehumidify_set_value: tr('Ustawiona wilgotność'), dehumidify_set_enum: tr('Ustawiona wilgotność'),
  cur_power: tr('Pobór mocy'), power_total: tr('Pobór mocy'), cur_voltage: tr('Napięcie'), cur_current: tr('Natężenie'), add_ele: tr('Zużycie energii'), total_forward_energy: tr('Zużycie energii'), forward_energy_total: tr('Zużycie energii'), reverse_energy_total: tr('Energia oddana'), power_factor: tr('Współczynnik mocy'), supply_frequency: tr('Częstotliwość sieci'), leakage_current: tr('Prąd upływu'), balance_energy: tr('Pozostała energia'), charge_energy_once: tr('Energia z ładowania'), charge_cur_set: tr('Prąd ładowania'), phase_a: tr('Faza 1'), phase_b: tr('Faza 2'), phase_c: tr('Faza 3'),
  countdown: tr('Wyłącznik czasowy'), countdown_set: tr('Wyłącznik czasowy'), countdown_left: tr('Pozostały czas'), remain_time: tr('Pozostały czas'), relay_status: tr('Stan po zaniku prądu'), light_mode: tr('Kontrolka'), switch_backlight: tr('Podświetlenie'), child_lock: tr('Blokada przed dziećmi'), lock: tr('Blokada przed dziećmi'), overcharge_switch: tr('Ochrona przed przeładowaniem'), switch_usb: tr('USB'), switch: tr('Włącznik'), start: tr('Start'), pause: tr('Pauza'),
  doorcontact_state: tr('Otwarcie'), pir: tr('Ruch'), pir_state: tr('Ruch'), presence_state: tr('Obecność'), watersensor_state: tr('Zalanie'), smoke_sensor_status: tr('Dym'), smoke_sensor_state: tr('Dym'), smoke_sensor_value: tr('Ilość dymu'), gas_sensor_status: tr('Gaz'), gas_sensor_state: tr('Gaz'), gas_sensor_value: tr('Ilość gazu'), co_status: tr('Tlenek węgla'), co_state: tr('Tlenek węgla'), co_value: tr('Ilość tlenku węgla'), ch4_sensor_state: tr('Metan'), ch4_sensor_value: tr('Ilość metanu'), shock_state: tr('Wstrząs'), temper_alarm: tr('Próba zdjęcia'), bright_value: tr('Jasność'), bright_state: tr('Oświetlenie'), sos: tr('Przycisk alarmowy'),
  battery_percentage: tr('Bateria'), va_battery: tr('Bateria'), battery_value: tr('Bateria'), battery: tr('Bateria'), residual_electricity: tr('Bateria'), electricity_left: tr('Bateria'), wireless_electricity: tr('Bateria'), battery_state: tr('Stan baterii'),
  co2_value: tr('Dwutlenek węgla'), co2_state: tr('Dwutlenek węgla'), voc_value: tr('Lotne związki'), voc_state: tr('Lotne związki'), tvoc: tr('Lotne związki'), ch2o_value: tr('Formaldehyd'), ch2o_state: tr('Formaldehyd'), pm25: tr('Pył PM2,5'), pm25_value: tr('Pył PM2,5'), pm25_state: tr('Pył PM2,5'), pm1: tr('Pył PM1'), pm10: tr('Pył PM10'), air_quality: tr('Jakość powietrza'), air_quality_index: tr('Jakość powietrza'), atmospheric_pressture: tr('Ciśnienie'), windspeed: tr('Wiatr'), windspeed_avg: tr('Wiatr'), uv_index: tr('Indeks UV'), rain_rate: tr('Deszcz'), rain_24h: tr('Deszcz dziś'), dew_point_temp: tr('Punkt rosy'), feellike_temp: tr('Temperatura odczuwalna'),
  mode: tr('Tryb'), work_mode: tr('Tryb'), work_state: tr('Stan pracy'), work_state_e: tr('Stan pracy'), status: tr('Stan pracy'), work_power: tr('Moc pracy'), level: tr('Moc'), eco: tr('Tryb Eco'), mode_eco: tr('Tryb Eco'), sleep: tr('Tryb nocny'), anion: tr('Jonizator'), fan_speed: tr('Nawiew'), fan_speed_enum: tr('Nawiew'), fan_speed_percent: tr('Nawiew'), windspeed_set: tr('Nawiew'), fan_direction: tr('Kierunek nawiewu'), fan_mode: tr('Tryb nawiewu'), switch_horizontal: tr('Ruch na boki'), switch_vertical: tr('Ruch góra–dół'), fan_horizontal: tr('Ruch na boki'), fan_vertical: tr('Ruch góra–dół'), swing: tr('Ruch nawiewu'), valve_state: tr('Zawór'), window_check: tr('Wykrywanie otwartego okna'), window_state: tr('Okno'), frost: tr('Ochrona przed mrozem'), temp_correction: tr('Poprawka temperatury'), upper_temp: tr('Najwyższa temperatura'), lower_temp: tr('Najniższa temperatura'), filter: tr('Zużycie filtra'), filter_life: tr('Filtr'), water_level: tr('Poziom wody'), level_current: tr('Poziom wody'), spray_mode: tr('Tryb pary'), switch_spray: tr('Para'), switch_sound: tr('Dźwięk'), fan_beep: tr('Dźwięk'), muffling: tr('Wyciszenie'), uv: tr('Lampa UV'),
  control_back: tr('Odwrócony kierunek'), control_back_mode: tr('Kierunek silnika'), percent_control: tr('Położenie'), percent_state: tr('Położenie'), colour_data: tr('Kolor'), bright_min: tr('Najmniejsza jasność'), brightness_min: tr('Najmniejsza jasność'), brightness_max: tr('Największa jasność'), led_type: tr('Rodzaj żarówki'), scene: tr('Scena'), scene_num: tr('Scena'), switch_night_light: tr('Lampka nocna'), switch_music: tr('Muzyka'),
  power_go: tr('Sprzątanie'), suction: tr('Siła ssania'), cistern: tr('Ilość wody'), edge_brush: tr('Szczotka boczna'), roll_brush: tr('Szczotka główna'), duster_cloth: tr('Mop'), clean_area: tr('Sprzątnięta powierzchnia'), clean_time: tr('Czas sprzątania'), total_clean_area: tr('Powierzchnia łącznie'), total_clean_time: tr('Czas łącznie'), total_clean_count: tr('Liczba sprzątań'), seek: tr('Gdzie jesteś'), switch_disturb: tr('Nie przeszkadzać'), do_not_disturb: tr('Nie przeszkadzać'), volume_set: tr('Głośność'), basic_device_volume: tr('Głośność'), alarm_volume: tr('Głośność alarmu'), alarm_time: tr('Czas alarmu'), alarm_switch: tr('Syrena'), siren_switch: tr('Syrena'), alarm_state: tr('Alarm'), master_mode: tr('Uzbrojenie'), master_state: tr('Stan alarmu'),
  basic_private: tr('Tryb prywatny'), basic_indicator: tr('Kontrolka'), basic_flip: tr('Obraz do góry nogami'), basic_osd: tr('Data na obrazie'), basic_wdr: tr('Szeroki zakres światła'), basic_nightvision: tr('Widzenie w nocy'), motion_switch: tr('Wykrywanie ruchu'), motion_sensitivity: tr('Czułość na ruch'), motion_tracking: tr('Śledzenie ruchu'), decibel_switch: tr('Wykrywanie dźwięku'), decibel_sensitivity: tr('Czułość na dźwięk'), cry_detection_switch: tr('Wykrywanie płaczu'), record_switch: tr('Nagrywanie'), record_mode: tr('Tryb nagrywania'), floodlight_switch: tr('Reflektor'), floodlight_lightness: tr('Jasność reflektora'), sensitivity: tr('Czułość'), near_detection: tr('Najbliższy zasięg'), far_detection: tr('Najdalszy zasięg'),
  manual_feed: tr('Nakarm'), feed_report: tr('Ostatnia porcja'), slow_feed: tr('Wolne podawanie'), water_once: tr('Zużycie wody'), water_total: tr('Zużycie wody łącznie'), time_use: tr('Czas podlewania'), warm: tr('Podtrzymanie ciepła'), fault: tr('Usterka')
};
const WORDS = { // wartości, które powtarzają się w wielu urządzeniach
  auto: tr('Automatycznie'), manual: tr('Ręcznie'), low: tr('Niski'), middle: tr('Średni'), mid: tr('Średni'), medium: tr('Średni'), high: tr('Wysoki'), strong: tr('Mocny'), normal: tr('Zwykły'), gentle: tr('Delikatny'), quiet: tr('Cichy'), closed: tr('Zamknięte'), close: tr('Zamknięte'), open: tr('Otwarte'), stop: tr('Stop'), on: tr('Włączone'), off: tr('Wyłączone'),
  cold: tr('Chłodzenie'), cool: tr('Chłodzenie'), hot: tr('Grzanie'), heat: tr('Grzanie'), heating: tr('Grzanie'), cooling: tr('Chłodzenie'), warming: tr('Podgrzewanie'), wet: tr('Osuszanie'), dry: tr('Osuszanie'), wind: tr('Nawiew'), fan: tr('Nawiew'), fan_only: tr('Nawiew'), eco: tr('Eco'), sleep: tr('Noc'), night: tr('Noc'), nature: tr('Naturalny'), home: tr('W domu'), holiday: tr('Wakacje'), comfort: tr('Komfort'), smart: tr('Inteligentny'), baby: tr('Dziecko'),
  white: tr('Biały'), colour: tr('Kolor'), scene: tr('Scena'), music: tr('Muzyka'), standby: tr('Czeka'), idle: tr('Czeka'), working: tr('Pracuje'), charging: tr('Ładuje'), charge_done: tr('Naładowany'), charger_charging: tr('Ładuje'), charger_free: tr('Wolna'), charger_insert: tr('Podłączona'), charger_pause: tr('Pauza'), charger_wait: tr('Czeka'), charger_end: tr('Koniec'), chargego: tr('Powrót do bazy'), goto_charge: tr('Wraca do bazy'), paused: tr('Pauza'), pause: tr('Pauza'), cleaning: tr('Sprząta'), cleaning_done: tr('Posprzątane'), completed: tr('Koniec'), cancel: tr('Wyłączony'), led: 'LED', incandescent: tr('Zwykła żarówka'), halogen: tr('Halogen'), fault: tr('Usterka'), great: tr('Bardzo dobra'), good: tr('Dobra'), mild: tr('Średnia'), severe: tr('Zła'),
  arm: tr('Uzbrojony'), disarmed: tr('Rozbrojony'), sos: 'SOS', alarm: tr('Alarm'), pir: tr('Ruch'), presence: tr('Ktoś jest'), none: tr('Nikogo nie ma'), forward: tr('Zwykły'), back: tr('Odwrócony')
};
const YES = { // odczyty, przy których liczy się, czy coś się dzieje: [gdy tak, gdy nie]
  doorcontact_state: [tr('Otwarte'), tr('Zamknięte')], window_state: [tr('Otwarte'), tr('Zamknięte')], pir: [tr('Ruch'), tr('Bez ruchu')], pir_state: [tr('Ruch'), tr('Bez ruchu')], presence_state: [tr('Ktoś jest'), tr('Nikogo nie ma')],
  watersensor_state: [tr('Zalanie!'), tr('Sucho')], smoke_sensor_status: [tr('Dym!'), tr('Bez dymu')], smoke_sensor_state: [tr('Dym!'), tr('Bez dymu')], gas_sensor_status: [tr('Gaz!'), tr('Bez gazu')], gas_sensor_state: [tr('Gaz!'), tr('Bez gazu')], co_status: [tr('Czad!'), tr('Bez czadu')], co_state: [tr('Czad!'), tr('Bez czadu')], ch4_sensor_state: [tr('Metan!'), tr('Bez metanu')], temper_alarm: [tr('Ktoś go zdjął'), tr('Na miejscu')], shock_state: [tr('Wstrząs'), tr('Spokój')]
};
const ONES = ['1', 'true', 'alarm', 'pir', 'presence', 'yes', 'vibration', 'drop', 'tilt', 'opened', 'open'];
const OWN = {
  relay_status: { 0: tr('Wyłączone'), 1: tr('Włączone'), 2: tr('Jak przedtem'), off: tr('Wyłączone'), on: tr('Włączone'), power_off: tr('Wyłączone'), power_on: tr('Włączone'), last: tr('Jak przedtem'), memory: tr('Jak przedtem') },
  light_mode: { none: tr('Zawsze zgaszona'), on: tr('Zawsze świeci'), relay: tr('Świeci, gdy włączone'), pos: tr('Świeci, gdy wyłączone') }, basic_nightvision: { 0: tr('Automatycznie'), 1: tr('Wyłączone'), 2: tr('Włączone') },
  motion_sensitivity: { 0: tr('Niski'), 1: tr('Średni'), 2: tr('Wysoki') }, decibel_sensitivity: { 0: tr('Niski'), 1: tr('Wysoki') }, record_mode: { 1: tr('Gdy coś się dzieje'), 2: tr('Cały czas') }, battery_state: { low: tr('Słaba'), middle: tr('Średnia'), high: tr('Dobra') },
  master_mode: { arm: tr('Pełne'), home: tr('Gdy ktoś jest'), disarmed: tr('Rozbrojony'), sos: 'SOS' }
};
const RANK = Object.keys(NAMES);
const PRIMARY = ['switch', 'power_go', 'start', 'doorcontact_state', 'pir', 'pir_state', 'presence_state', 'watersensor_state', 'smoke_sensor_status', 'smoke_sensor_state', 'gas_sensor_status', 'gas_sensor_state', 'co_status', 'co_state', 'ch4_sensor_state', 'va_temperature', 'temp_current', 'temp_indoor', 'temp_set', 'va_humidity', 'humidity_value', 'co2_value', 'pm25_value', 'air_quality_index', 'total_forward_energy', 'forward_energy_total', 'work_state', 'status', 'master_mode', 'basic_private', 'motion_switch'];
const LOOKS = [[/^(temp|va_temp|ext_temp|dew|feel|upper_temp|lower_temp)/, 'thermometer'], [/humid|water|liquid|rain|spray/, 'drop'], [/pir|presence|motion|temper_alarm|shock|record|private/, 'shield'], [/door|window/, 'gate'], [/smoke|gas|co_|ch4|fault|alarm|sos|siren/, 'alert'], [/countdown|time/, 'timer'], [/lock/, 'lock'], [/volume|sound|beep/, 'volume'], [/pm\d|co2|voc|ch2o|air|filter/, 'leaf'], [/fan|wind|swing|horizontal|vertical/, 'fan'], [/light|bright|colour|led|scene/, 'lamp'], [/battery|electricity|power|volt|current|energy|ele$|phase|relay/, 'power']];

const baseOf = code => { const m = /^(.*?)_?(\d+)$/.exec(code); return NAMES[code] || !m || !NAMES[m[1]] ? [code.replace(/^colour_data.*/, 'colour_data'), 0] : [m[1], +m[2]]; };
function nameOf(code) {
  const [b, n] = baseOf(code), s = NAMES[b] || b.replace(/_/g, ' ').replace(/^./, x => x.toUpperCase());
  return n ? s + ' ' + n : s;
}
const soft = s => /^.[a-ząćęłńóśźż]/.test(s) ? s[0].toLowerCase() + s.slice(1) : s; // „USB” zostaje wielkie
const word = (code, v) => { const b = baseOf(code)[0]; const o = OWN[b]; v = String(v); return o && o[v] || WORDS[v] || (/^\d+$/.test(v) ? v : v.replace(/_/g, ' ').replace(/^./, x => x.toUpperCase())); };
const UNITS = { '℃': '°', '°C': '°', C: '°', '℉': '°F', F: '°F', 'kW·h': 'kWh', 'kW.h': 'kWh', KWH: 'kWh', kwh: 'kWh', '度': 'kWh', '秒': 's', S: 's', '分钟': 'min', minute: 'min', minutes: 'min', '小时': 'h', '㎡': 'm²', 'ug/m3': 'µg/m³', '' : '' };
// Jak pokazać liczbę: [przez ile podzielić, miejsca po przecinku, jednostka].
function scaleOf(code, c) {
  const u = c.u in UNITS ? UNITS[c.u] : c.u, s = Math.min(c.s || 0, 4), k = Math.pow(10, s);
  if (u === 'mA') return [k * 1000, 2, 'A'];
  if (u === 's' && /countdown/.test(code)) return [k * 60, 0, 'min'];
  return [k, Math.min(s, 2), u];
}
// Jasność i barwa bez jednostki to dla człowieka procenty.
const isShare = (code, c) => !c.u && c.b > 100 && /^(bright|temp_value|floodlight_light|fan_speed)/.test(code);
const unit = (n, u) => u === '' || u === '°' || u === '°F' || u === '%' ? n + u : n + ' ' + u;
function show(code, c, v) {
  if (isShare(code, c)) return Math.round((v - c.a) / (c.b - c.a) * 100) + '%';
  const [k, d, u] = scaleOf(code, c), x = v / k;
  return unit(num(Math.abs(x) >= 100 ? String(Math.round(x)) : String(+x.toFixed(d))), u);
}

// Jeden odczyt albo ustawienie. base to to, co wspólne dla całego urządzenia.
function piece(l, code, c, base, main) {
  const v = val(l, code, c), what = nameOf(code);
  if (v === undefined || v === null || v === '') { if (!c.seen) return []; } else if (!c.seen && c !== METER[code]) { c.seen = 1; seenNew = true; }
  const e = Object.assign({}, base, { icon: main ? base.icon : (LOOKS.find(x => x[0].test(code)) || [0, base.icon])[1], levels: [], actions: [] });
  if (!main) Object.assign(e, { id: base.id + '.' + code, name: base.name + ': ' + soft(what), part: what, label: what, of: ofWhich(l, base.id, code) });
  const live = !!l.now, off = () => Object.assign(e, { state: 'offline', big: '', status: live ? tr('Brak danych') : l.why || tr('Brak połączenia') });
  const none = v === undefined || v === null || v === '';
  e.detail = c.w ? tr('ustawienie') : tr('odczyt');
  // Zużycie sumuje panel z meldunków w sieci domowej. Bez nich zero wyglądałoby jak prawdziwy odczyt.
  if (c.sum) return !(specs[l.id].sum || {})[code] && !(l.online && c.dp) ? [] : tally(l, code, c, e, what, live, off);
  const word1 = s => { e.status = s; if (!main) { if (s.length < 6) e.big = s; else e.label = s; } };
  if (c.t === 'B' && c.w) {
    Object.assign(e, { kind: 'switch', detail: main ? tr('włącznik') : tr('ustawienie'), actions: TOGGLE, state: v ? 'on' : 'off', status: v ? tr('Włączone') : tr('Wyłączone') });
  } else if (c.t === 'I') {
    const pct = isShare(code, c), [k, , u] = scaleOf(code, c), g = pct ? (c.b - c.a) / 100 : k, z = pct ? c.a : 0;
    Object.assign(e, { kind: c.w ? 'number' : 'value', state: 'info' });
    if (!none) { e.big = e.status = show(code, c, v); if (/countdown/.test(code) && !(v > 0)) { e.big = ''; e.state = 'off'; e.status = tr('Nieustawiony'); } else if (/countdown/.test(code)) e.state = 'on'; }
    if (c.w && c.b > c.a) {
      const min = (c.a - z) / g, max = (c.b - z) / g;
      e.levels = [{ id: 'set', label: what, value: none ? min : +((v - z) / g).toFixed(4), min, max: u === 'min' ? Math.min(max, 1439) : max, unit: pct ? '%' : u === '' ? ' ' : u, step: pct ? 5 : /countdown/.test(code) ? 5 : stepOf(c.d / g, min, max) }];
    }
  } else if (c.t === 'M') {
    const bad = (c.r || []).filter((_, i) => v >> i & 1);
    Object.assign(e, { kind: 'value', state: v ? 'on' : 'off' }); word1(v ? bad.join(', ') || tr('Jest usterka') : tr('Brak'));
  } else if (c.t === 'S') {
    if (code.startsWith('phase_')) return none ? [] : phase(code, e, v, what);
    if (!c.w || none) return [];
    Object.assign(e, { kind: 'number', state: 'info', big: Math.round(v.h || 0) + '°', status: Math.round(v.h || 0) + '°', levels: [{ id: 'set', label: what, value: v.h || 0, min: 0, max: 360, unit: '°', step: 15 }] });
  } else {
    const b = baseOf(code)[0], y = YES[b], yes = b === 'presence_state' ? String(v) !== 'none' : ONES.includes(String(v).toLowerCase()), many = c.w && (c.r || []).length > 1;
    Object.assign(e, { kind: many ? 'choice' : 'value', state: y || c.t === 'B' ? yes ? 'on' : 'off' : 'info' });
    if (!none) word1(y ? y[yes ? 0 : 1] : c.t === 'B' ? yes ? tr('Tak') : tr('Nie') : word(code, v));
    if (many) e.actions = [{ id: 'next', label: tr('Następny') }].concat(c.r.map(x => ({ id: '=' + x, label: word(code, x), on: String(v) === x })));
  }
  return [!live || none ? off() : e];
}
const TOGGLE = [{ id: 'toggle', label: tr('Przełącz') }, { id: 'on', label: tr('Włącz') }, { id: 'off', label: tr('Wyłącz') }];
// Ząbek pokrętła ma być odczuwalny: dla szerokich zakresów setna część, ale zawsze wielokrotność kroku urządzenia.
const stepOf = (d, min, max) => d * Math.max(1, Math.round((max - min) / 100 / d));
function tally(l, code, c, e, what, live, off) {
  const m = (specs[l.id].sum || {})[code] || { day: '', now: 0, all: 0 }, out = [];
  for (const [id, label, v] of [[e.id, tr('Energia dziś'), m.day === today() ? m.now : 0], [e.id + '-all', tr('Energia łącznie'), m.all]])
    out.push(Object.assign({}, e, { id, name: e.part ? known[l.id].name + ': ' + soft(label) : e.name, part: e.part && label, label: e.part && label, kind: 'value', detail: tr('odczyt'), state: 'info', big: show(code, c, v), status: show(code, c, v) }, live ? {} : { state: 'offline', big: '', status: off().status }));
  return out;
}
function phase(code, e, v, what) { // napięcie, natężenie i moc jednej fazy w ośmiu bajtach
  let b; try { b = bytes.fromB64(String(v)); } catch (x) { return []; }
  const at = b.length >= 17 && b[1] === 15 ? 2 : 0, n = (i, k) => { let x = 0; while (k--) x = x * 256 + b[at + i++]; return x; };
  if (b.length < 8) return [];
  return [['v', tr('napięcie'), num((n(0, 2) / 10).toFixed(0)) + ' V'], ['a', tr('natężenie'), num((n(2, 3) / 1000).toFixed(1)) + ' A'], ['w', tr('moc'), n(5, 3) + ' W']]
    .map(([k, s, t]) => Object.assign({}, e, { id: e.id + '-' + k, name: e.name + ', ' + s, part: what + ': ' + s, label: what, kind: 'value', state: 'info', big: t, status: t }));
}
// Wyłącznik czasowy drugiego gniazda listwy należy do drugiego gniazda.
function ofWhich(l, id, code) {
  const m = /^(?:countdown|cur_power|cur_current|switch_inching)_?([2-8])$/.exec(code);
  return m && l.sockets && l.sockets.includes(m[1]) ? id + '.' + m[1] : id;
}

let seenNew = false;
const LEGACY = /^(switch|switch_[1-8]|switch_led|switch_led_1|bright_value|bright_value_v2|bright_value_1)$/;
// Co jest samym urządzeniem, a co jego odczytem: { list: włączniki i lampy, main: kod, gdy ich nie ma, rest: kody odczytów }
function shape(l, d, dps) {
  const cs = codesOf(l.id, dps), list = parts(d, dps);
  let rest = Object.keys(cs), main = null, blind = null;
  const pick = cs.control && (cs.control.r || []).includes('open') && cs.control.w;
  if (pick) {
    blind = ['percent_state', 'percent_control', 'position'].filter(k => cs[k]);
    rest = rest.filter(k => k !== 'control' && !blind.includes(k));
  } else if (!list.length) main = PRIMARY.find(k => cs[k]) || rest.find(k => cs[k].t !== 'S' && cs[k].t !== 'M') || null;
  if (list.length && !blind) rest = rest.filter(k => !LEGACY.test(k) && !(list[0].light && /^temp_value/.test(k)));
  if (main) rest = rest.filter(k => k !== main);
  const r = k => { const i = RANK.indexOf(baseOf(k)[0]); return (cs[k].w ? 1000 : 0) + (i < 0 ? 900 : i); };
  return { cs, list: blind ? [] : list, main, blind, rest: rest.sort((a, b) => r(a) - r(b)).slice(0, 60) };
}
// Tuya liczy, ile rolety zasłania, a panel, ile jest otwarte; odwrócony silnik liczy tak samo jak panel.
const opened = (l, cs, v) => (cs.control_back_mode && val(l, 'control_back_mode', cs.control_back_mode) === 'back') ? v : 100 - v;
function cover(l, s, base) {
  const pos = s.blind.filter(k => val(l, k, s.cs[k]) !== undefined)[0], v = pos && Math.round(opened(l, s.cs, show1(s.cs[pos], val(l, pos, s.cs[pos])))), go = val(l, 'control', s.cs.control);
  const open = pos ? v > 0 : go !== 'close';
  const e = Object.assign({}, base, { kind: 'switch', detail: tr('roleta'), icon: 'gate', state: open ? 'on' : 'off', status: pos ? v <= 0 ? tr('Zamknięte') : v >= 100 ? tr('Otwarte') : tr`Otwarte w ${v}%` : open ? tr('Otwarte') : tr('Zamknięte'),
    actions: [{ id: 'toggle', label: tr('Otwórz lub zamknij') }, { id: 'open', label: tr('Otwórz') }, { id: 'close', label: tr('Zamknij') }, { id: 'stop', label: tr('Zatrzymaj') }], levels: [] });
  if (pos && ['percent_control', 'position'].some(k => s.cs[k] && s.cs[k].w)) e.levels = [{ id: 'position', label: tr('Otwarcie'), value: v }];
  return l.now ? e : Object.assign(e, { state: 'offline', status: l.why || tr('Brak połączenia') });
}
const show1 = (c, v) => c.b > c.a ? (v - c.a) / (c.b - c.a) * 100 : v;

// ---- co widać na klawiszach ----

const ICONS = { dj: 'lamp', dd: 'strip', xdd: 'lamp', fwd: 'lamp', dc: 'strip', pc: 'plug', cz: 'plug', kg: 'power', tdq: 'power', fs: 'fan', qn: 'heater', wk: 'heater', wkf: 'heater', rs: 'heater', kt: 'ac', ktkzq: 'ac', cs: 'drop', jsq: 'drop', kj: 'leaf', cl: 'gate', clkg: 'gate', ckmkzq: 'gate', mcs: 'gate', pir: 'shield', hps: 'shield', sj: 'drop', wsdcg: 'thermometer', qxj: 'thermometer', ywbj: 'alert', rqbj: 'alert', cobj: 'alert', co2bj: 'leaf', hjjcy: 'leaf', pm25: 'leaf', sp: 'camera', sd: 'vacuum', bh: 'kettle', kfj: 'coffee', ms: 'lock', zndb: 'power', dlq: 'power', mal: 'shield', sgbj: 'alert', sos: 'alert', sfkzq: 'drop', ggq: 'drop' };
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

// Mierniki przysyłają odczyty co sekundę, a opisanie kilkudziesięciu urządzeń trwa na Raspberry Pi Zero do pół sekundy.
// Im dłużej trwa, tym rzadziej to robimy. Zaraz po poleceniu z klawisza nie czekamy.
let timer = null, due = 0, slow = 0, hot = 0;
function publish() {
  const t = time.mono(), wait = t < hot ? 30 : Math.min(3000, Math.max(30, slow - t));
  if (timer && due <= t + wait) return;
  clearTimeout(timer); due = t + wait;
  timer = setTimeout(() => { timer = null; const t = time.mono(); publishNow(); const end = time.mono(); slow = end + (end - t) * 7; }, wait);
}
function publishNow() {
  const out = [];
  let on = 0, all = 0;
  for (const id in known) {
    const d = known[id], l = links[id];
    if (!l) continue;
    const live = l.now;
    const spec = specs[id] && specs[id].codes;
    if (d.sub && !(l.far && Object.keys(l.far.dps).length) && !(spec && Object.keys(spec).length)) continue; // jeszcze nie wiadomo, co to jest
    all++;
    if (live) on++;
    // Gdy urządzenie zniknie z sieci, lista gniazd zostaje taka, jaka była.
    if (live && Object.keys(live).some(k => !(k in (d.last || {})))) { d.last = Object.assign({}, d.last, live); save(); }
    const dps = live || d.last || (l.far || {}).dps || {};
    const s = shape(l, d, dps), cs = s.cs, base = { id, name: d.name, icon: d.icon || ICONS[d.category] || 'plug', link: l.online ? tr('Lokalnie') : live ? tr('Przez internet') : tr('Brak połączenia') };
    l.sockets = s.list.length > 1 ? s.list.map(p => p.dp) : null;
    const first = out.length;
    if (s.blind) out.push(cover(l, s, base));
    else if (s.main) out.push(...piece(l, s.main, cs[s.main], base, true));
    for (const p of s.list.length ? s.list : s.blind || out.length > first ? [] : [{ dp: '1' }]) {
      const v = !!live && dps[p.dp] === true;
      const e = {
        id: p.dp === '1' || p.dp === '20' ? id : id + '.' + p.dp,
        name: p.many ? d.name + ' ' + p.dp : d.name, kind: p.light ? 'light' : 'switch', detail: p.light ? tr('lampa') : tr('gniazdko'),
        icon: d.icon || ICONS[d.category] || (p.light ? 'lamp' : 'plug'),
        link: base.link,
        state: !live ? 'offline' : v ? 'on' : 'off', status: !live ? l.why || tr('Szukam w sieci') : v ? tr('Włączone') : tr('Wyłączone'),
        actions: [{ id: 'toggle', label: tr('Przełącz') }, { id: 'on', label: tr('Włącz') }, { id: 'off', label: tr('Wyłącz') }], levels: []
      };
      if (p.level) {
        const n = pct(p, dps[p.level]);
        e.levels.push({ id: 'brightness', label: tr('Jasność'), value: v ? n : 0 });
        if (v) { e.big = n + '%'; e.status = tr('Włączone, ') + n + '%'; }
      } else if (!p.light && p.dp === '1' && cs.temp_set && cs.temp_set.w && val(l, 'temp_set', cs.temp_set) !== undefined) {
        const c = cs.temp_set, set = val(l, 'temp_set', c), k = scaleOf('temp_set', c)[0], room = cs.temp_current && val(l, 'temp_current', cs.temp_current);
        Object.assign(e, { kind: 'climate', detail: tr('ogrzewanie i chłodzenie') });
        e.levels.push({ id: 'temp', label: tr('Temperatura'), value: set / k, min: c.a / k, max: c.b / k, unit: '°', step: c.d / k });
        if (v) { e.big = show('temp_set', c, set); e.status = tr('Włączone') + tr(' do ') + e.big; }
        if (live && room !== undefined) e.status += tr(', w pokoju ') + show('temp_current', cs.temp_current, room);
      } else if (v && typeof dps[19] === 'number' && !p.many) {
        const w = dps[19] / 10;
        e.status = tr('Włączone, ') + (w < 10 ? num(w.toFixed(1)) : Math.round(w)) + ' W';
      }
      const warm = p.light && p.dp !== '2' && Object.keys(cs).find(k => /^temp_value/.test(k) && cs[k].w && cs[k].b > cs[k].a);
      if (warm && val(l, warm, cs[warm]) !== undefined) e.levels.push({ id: 'warmth', label: tr('Ciepło światła'), value: 100 - Math.round((val(l, warm, cs[warm]) - cs[warm].a) / (cs[warm].b - cs[warm].a) * 100) });
      out.push(e);
    }
    const whole = out[first];
    if (!whole) continue;
    for (const k of s.rest) out.push(...piece(l, k, cs[k], Object.assign({}, base, { id: whole.id, icon: whole.icon }), false));
    // Naciśnięcie klawisza z temperaturą pokazuje na zmianę wilgotność.
    const wet = /temp/.test(s.main) && out.slice(first).find(e => e.of && e.kind === 'value' && /humidity/.test(e.id));
    if (wet) { whole.swap = wet.id; wet.swap = whole.id; }
  }
  if (seenNew) { seenNew = false; saveSpecs(); }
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
  const sub = list.filter(d => d.sub && home).length;
  study();
  hurry(); publish();
  return tr`Znalezione urządzenia: ${n + sub}. Łączę się z nimi i sprawdzam, co potrafią.`;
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
// Odczyt albo ustawienie, którego dotyczy polecenie; null, gdy to zwykły włącznik albo lampa.
function spot(id) {
  const [dev, sub] = id.split('.'), l = links[dev];
  if (!l) return null;
  const s = shape(l, l.dev, l.now || l.dev.last || {});
  if (sub && !/^\d+$/.test(sub)) return s.cs[sub] ? { l, s, code: sub, c: s.cs[sub] } : null;
  return s.blind ? { l, s } : s.main ? { l, s, code: s.main, c: s.cs[s.main] } : { l, s, plain: true };
}
async function change({ l, s, code, c }, what) {
  if (!code) {
    const pos = s.blind.find(k => val(l, k, s.cs[k]) !== undefined), now = val(l, 'control', s.cs.control);
    const open = pos ? opened(l, s.cs, show1(s.cs[pos], val(l, pos, s.cs[pos]))) > 0 : now !== 'close';
    return tune(l, { control: what === 'toggle' ? open ? 'close' : 'open' : what });
  }
  const v = val(l, code, c);
  if (c.t === 'B') return tune(l, { [code]: what === 'toggle' ? !v : what === 'on' });
  if (c.t !== 'E' || !c.r) throw new Error(tr('Tego się nie da przełączyć'));
  return tune(l, { [code]: what === 'next' ? c.r[(c.r.indexOf(String(v)) + 1) % c.r.length] : what.slice(1) });
}
async function dial({ l, s, code, c }, v) {
  if (!code) {
    const k = ['percent_control', 'position'].find(k => s.cs[k] && s.cs[k].w);
    return tune(l, { [k]: Math.round(s.cs[k].a + opened(l, s.cs, v) / 100 * ((s.cs[k].b || 100) - s.cs[k].a)) });
  }
  if (c.t === 'S') {
    const was = val(l, code, c) || {}, top = /v2|hsv/.test(code) ? 1000 : 255, want = { [code]: { h: Math.round(v) % 360, s: was.s > 0 ? was.s : top, v: was.v > 0 ? was.v : top } };
    const m = s.cs.work_mode;
    return tune(l, m && m.w && (m.r || []).includes('colour') && val(l, 'work_mode', m) !== 'colour' ? Object.assign({ work_mode: 'colour' }, want) : want);
  }
  const share = isShare(code, c), raw = share ? c.a + v / 100 * (c.b - c.a) : v * scaleOf(code, c)[0], d = c.d || 1;
  await tune(l, { [code]: Math.max(c.a, Math.min(c.b, Math.round(raw / d) * d)) });
}

module.exports = {
  async start() {
    for (const port of [6666, 6667, 7000]) {
      try { const u = net.udp(port, (b, ip) => { try { found(b, ip); } catch (e) { log(tr('wykrywanie:'), e.message || e); } }); if (port === 7000) caller = u; }
      catch (e) { log('port', port, e.message || e); }
    }
    connect(); hurry(); search(); watchAccount();
  },
  async action(id, what) {
    hot = time.mono() + 2000;
    const x = spot(id);
    if (x && !x.plain) return change(x, what);
    const { l, p } = target(id);
    await l.set({ [p.dp]: what === 'on' ? true : what === 'off' ? false : !(l.now || {})[p.dp] });
  },
  async level(id, kind, v) {
    hot = time.mono() + 2000;
    const x = spot(id);
    if (x && !x.plain) return dial(x, v);
    if (x && kind === 'temp') return dial({ l: x.l, s: x.s, code: 'temp_set', c: x.s.cs.temp_set }, v);
    if (x && kind === 'warmth') { const k = Object.keys(x.s.cs).find(k => /^temp_value/.test(k)); return dial({ l: x.l, s: x.s, code: k, c: x.s.cs[k] }, 100 - v); }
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
      delete known[id]; delete specs[id]; save(); saveSpecs(); connect();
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
