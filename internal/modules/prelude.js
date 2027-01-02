'use strict';
// Funkcje pomocnicze dostępne w każdym module. Opis: docs/MODULES.md
var module = { exports: {} };
// tr tłumaczy tekst słownikiem en.json modułu: tr('tekst') albo tr`tekst ${wartość}`, gdzie w słowniku jest „tekst {1}”.
var tr = (s, ...v) => typeof s === 'string' ? __words(s) :
  __words(s.reduce((a, x, i) => a + '{' + i + '}' + x)).replace(/\{(\d)\}/g, (m, i) => v[i - 1] === undefined && i > v.length ? m : String(v[i - 1]));
var num = s => lang === 'pl' ? String(s).replace('.', ',') : String(s); // znak dziesiętny
// dayMonth zapisuje krótką datę: 5.01 albo 5 Jan.
var dayMonth = (d, m) => lang === 'pl' ? d + '.' + String(m).padStart(2, '0') : d + ' ' + 'JanFebMarAprMayJunJulAugSepOctNovDec'.slice(m * 3 - 3, m * 3);
var sleep = ms => new Promise(r => setTimeout(r, ms));
var bytes = {
  from: x => x instanceof Uint8Array ? x : typeof x === 'string' ? __host.utf8(x) : new Uint8Array(x),
  text: b => __host.fromUtf8(b),
  hex: b => Array.from(b, x => x.toString(16).padStart(2, '0')).join(''),
  fromHex: s => new Uint8Array((s.match(/../g) || []).map(x => parseInt(x, 16))),
  b64: b => __host.b64(b),
  fromB64: s => __host.fromB64(s),
  concat: (...a) => {
    a = a.map(bytes.from);
    const out = new Uint8Array(a.reduce((n, x) => n + x.length, 0));
    let i = 0;
    for (const x of a) { out.set(x, i); i += x.length; }
    return out;
  },
  u32: n => new Uint8Array([n >>> 24, n >>> 16 & 255, n >>> 8 & 255, n & 255]),
  readU32: (b, i) => (b[i] << 24 | b[i + 1] << 16 | b[i + 2] << 8 | b[i + 3]) >>> 0,
  equal: (a, b) => a.length === b.length && a.every((x, i) => x === b[i])
};
var xml = {
  decode: s => s.replace(/&(lt|gt|quot|apos|amp|#\d+);/g, (m, k) =>
    ({ lt: '<', gt: '>', quot: '"', apos: "'", amp: '&' })[k] || String.fromCodePoint(+k.slice(1))),
  encode: s => String(s).replace(/[<>&"']/g, c => ({ '<': '&lt;', '>': '&gt;', '&': '&amp;', '"': '&quot;', "'": '&apos;' })[c]),
  tag: (s, name) => { const m = new RegExp('<(?:\\w+:)?' + name + '(?:\\s[^>]*)?>([\\s\\S]*?)</(?:\\w+:)?' + name + '>').exec(s); return m ? xml.decode(m[1]) : ''; },
  attr: (s, name) => { const m = new RegExp('\\s' + name + '="([^"]*)"').exec(s); return m ? xml.decode(m[1]) : ''; }
};
var __invoke = (name, args, ok, fail) => {
  Promise.resolve().then(() => {
    const f = module.exports[name];
    if (typeof f !== 'function') throw new Error(__sys('moduł nie obsługuje tego polecenia'));
    return f.apply(module.exports, args);
  }).then(v => ok(v === undefined ? null : v), e => fail(String(e && e.message || e)));
};
// ws otwiera WebSocket w sieci domowej. Wiadomości to teksty.
var ws = async o => {
  const c = await net.tcp({ host: o.host, port: o.port, tls: o.tls, timeout: o.timeout });
  let hear = null;
  const early = []; // urządzenie może odezwać się, zanim moduł zacznie słuchać
  const it = { onClose: null, localIP: c.localIP, close: () => c.close(), set onMessage(f) { hear = f; early.splice(0).forEach(f); } };
  const frame = (op, data) => {
    const b = bytes.from(data), n = b.length, mask = crypto.random(4), out = new Uint8Array(n);
    for (let i = 0; i < n; i++) out[i] = b[i] ^ mask[i & 3];
    c.write(bytes.concat([128 | op], n < 126 ? [128 | n] : n < 65536 ? [254, n >> 8, n & 255] : bytes.concat([255, 0, 0, 0, 0], bytes.u32(n)), mask, out));
  };
  it.send = s => frame(1, s);
  let buf = new Uint8Array(0), open = null, parts = [], failed = null;
  const ready = new Promise((ok, no) => { open = ok; failed = no; });
  c.onClose = () => { failed(new Error(__sys('Urządzenie zerwało połączenie'))); if (it.onClose) it.onClose(); };
  c.onData = d => {
    buf = buf.length ? bytes.concat(buf, d) : d;
    if (open) {
      const end = buf.findIndex((x, i) => x === 13 && buf[i + 1] === 10 && buf[i + 2] === 13 && buf[i + 3] === 10);
      if (end < 0) { if (buf.length > 16384) c.close(); return; }
      const status = / (\d+)/.exec(bytes.text(buf.slice(0, 40)));
      buf = buf.slice(end + 4);
      if (!status || status[1] !== '101') { failed(new Error(__sys('Urządzenie odmówiło połączenia') + (status ? __sys(', kod ') + status[1] : ''))); return c.close(); }
      open(); open = null;
    }
    while (buf.length >= 2) {
      let n = buf[1] & 127, at = 2;
      if (n === 126) { at = 4; if (buf.length < at) return; n = buf[2] << 8 | buf[3]; }
      if (n === 127) { at = 10; if (buf.length < at) return; n = bytes.readU32(buf, 6); }
      if (n > 4194304) return c.close();
      if (buf.length < at + n) return;
      const op = buf[0] & 15, fin = buf[0] & 128, data = buf.slice(at, at + n);
      buf = buf.slice(at + n);
      if (op === 8) return c.close();
      if (op === 9) { frame(10, data); continue; }
      if (op > 2) continue;
      parts.push(data);
      if (fin) { const all = parts.length > 1 ? bytes.concat(...parts) : data; parts = []; if (hear) hear(bytes.text(all)); else early.push(bytes.text(all)); }
    }
  };
  c.write(bytes.from(`GET ${o.path || '/'} HTTP/1.1\r\nHost: ${o.host}:${o.port}\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: ${bytes.b64(crypto.random(16))}\r\n${Object.keys(o.headers || {}).map(k => k + ': ' + o.headers[k] + '\r\n').join('')}\r\n`));
  setTimeout(() => { if (open) { failed(new Error('Brak odpowiedzi')); c.close(); } }, o.timeout || 5000);
  await ready;
  return it;
};
