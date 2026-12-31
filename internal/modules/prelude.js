'use strict';
// Funkcje pomocnicze dostępne w każdym module. Opis: docs/MODULY.md
var module = { exports: {} };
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
    if (typeof f !== 'function') throw new Error('moduł nie obsługuje tego polecenia');
    return f.apply(module.exports, args);
  }).then(v => ok(v === undefined ? null : v), e => fail(String(e && e.message || e)));
};
