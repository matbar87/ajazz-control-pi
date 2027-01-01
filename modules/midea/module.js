// Protokół Midea w sieci domowej. Wykrywanie: UDP 6445, polecenia: TCP 6444.
// Polecenie (ramka 0xAA) jest zaszyfrowane AES-ECB w pakiecie 5A5A. Nowsze urządzenia (wersja 3) wkładają go
// jeszcze w pakiet 8370 z AES-CBC, a klucz do niego zna chmura producenta. Ta od połowy 2026 r. przestała wydawać
// klucze kontom NetHome Plus, ale nadal przekazuje same polecenia, tak jak aplikacja w telefonie. Dlatego urządzenie
// bez klucza (cloud) obsługujemy tą drogą: ramka jest ta sama, zmienia się tylko opakowanie.
const SIGN = 'xhdiwjnchekd4d512chdjx5d8e4c394D2D7S', ENC = crypto.md5(SIGN), ZERO = new Uint8Array(16);
const HELLO = bytes.fromHex('5a5a01114800920000000000000000000000000000000000000000000000000000000000000000007f75bd6b3e4f8b762e849c6e578d6590036e9d4342a50f1f569eb8ec918e92e5');
const MODES = { 1: tr('Automatycznie'), 2: tr('Chłodzi'), 3: tr('Osusza'), 4: tr('Grzeje'), 5: tr('Wentyluje'), 6: tr('Osusza') }, MODE_IDS = { auto: 1, cool: 2, dry: 3, heat: 4, fan: 5 };
const FANS = [102, 20, 40, 60, 80, 100];
const saved = store.get('devices') || {}; // id → {token, key, name, v, ip, port, cloud}
const devs = {};                          // id → {link, st, seen, busy, bad, why, caps, more, props, quiet, next}
const manual = String(settings.ip || '').split(/[,\s]+/).filter(Boolean);
let sock, seq = 0;

const pause = ms => new Promise(ok => setTimeout(ok, ms));
const locked = (s, d) => s.v === 3 && !s.cloud && (!s.key || d.bad); // locked: czeka na klucz albo konto
const u16 = (b, i) => b[i] | b[i + 1] << 8, sum = b => -b.reduce((a, x) => a + x, 0) & 255;
const xor = (a, b) => a.map((x, i) => x ^ b[i % b.length]);
// Dane w CBC mają tu zawsze pełne bloki i nie są dopełniane.
const cbcOpen = (key, d) => crypto.ecbDecrypt(key, d, false).map((x, i) => x ^ (i < 16 ? 0 : d[i - 16]));
const cbcSeal = (key, d) => crypto.cbcEncrypt(key, ZERO, d).slice(0, d.length);
const crc8 = d => { let c = 0; for (const x of d) { c ^= x; for (let i = 0; i < 8; i++) c = c & 1 ? c >> 1 ^ 0x8C : c >> 1; } return c; };

function frame(type, body) {
  body = bytes.concat(body, [seq = seq + 1 & 255]);
  const f = bytes.concat([0xAA, body.length + 11, 0xAC, 0, 0, 0, 0, 0, 0, type], body, [crc8(body)]);
  return bytes.concat(f, [sum(f.slice(1))]);
}
function packet(id, f) {
  const body = crypto.ecbEncrypt(ENC, f), n = body.length + 56, t = new Date();
  const p = bytes.concat([0x5A, 0x5A, 1, 0x11, n & 255, n >> 8, 0x20, 0, 0, 0, 0, 0],
    [t.getUTCMilliseconds() / 10 | 0, t.getUTCSeconds(), t.getUTCMinutes(), t.getUTCHours(), t.getUTCDate(), t.getUTCMonth() + 1, t.getUTCFullYear() % 100, 20],
    bytes.fromHex(id), new Uint8Array(14), body);
  return bytes.concat(p, crypto.md5(bytes.concat(p, SIGN)));
}
function unpack(p) {
  if (p.length < 72 || p[0] !== 0x5A || !bytes.equal(crypto.md5(bytes.concat(p.slice(0, -16), SIGN)), p.slice(-16))) return null;
  return crypto.ecbDecrypt(ENC, p.slice(40, -16));
}

// Połączenie z jednym urządzeniem: open() loguje się, ask(ramka) czeka na odpowiedź ze stanem.
async function connect(id, s) {
  const c = await net.tcp({ host: s.ip, port: s.port, timeout: 4000 });
  let buf = new Uint8Array(0), secret = null, count = 0, hear = null;
  const it = { dead: false, since: Date.now(), close: () => { it.dead = true; c.close(); } };
  const wait = (ms, want) => new Promise((ok, no) => { const t = setTimeout(() => { hear = null; no(new Error(tr('Klimatyzator nie odpowiada'))); }, ms); hear = (e, v) => { hear = null; clearTimeout(t); e ? no(e) : ok(v); }; hear.want = want; });
  const wrap = (type, d) => {
    const pad = type === 6 ? -(d.length + 2) & 15 : 0, n = d.length + pad + (type === 6 ? 32 : 0);
    const head = [0x83, 0x70, n >> 8, n & 255, 0x20, pad << 4 | type], body = bytes.concat([count >> 8, count & 255], d, crypto.random(pad));
    count = count + 1 & 0xFFF;
    return type === 6 ? bytes.concat(head, cbcSeal(secret, body), crypto.sha256(bytes.concat(head, body))) : bytes.concat(head, body);
  };
  const got = p => { // pakiet 5A5A
    const f = unpack(p);
    if (f && f[0] === 0xAA && f[2] === 0xAC && f.length > 14 && hear && hear.want && hear.want(f.slice(10, -2))) hear(null, f.slice(10, -2));
  };
  c.onClose = () => { it.dead = true; if (hear) hear(new Error(tr('Klimatyzator zerwał połączenie'))); };
  c.onData = d => {
    buf = buf.length ? bytes.concat(buf, d) : d;
    for (;;) {
      if (buf.length < 6) return;
      const v3 = buf[0] === 0x83 && buf[1] === 0x70;
      if (!v3 && !(buf[0] === 0x5A && buf[1] === 0x5A)) return it.close();
      const n = v3 ? (buf[2] << 8 | buf[3]) + 8 : u16(buf, 4);
      if (n < 8 || n > 4096) return it.close();
      if (buf.length < n) return;
      const p = buf.slice(0, n); buf = buf.slice(n);
      if (!v3) { got(p); continue; }
      const type = p[5] & 15;
      if (type === 1 && hear) hear(null, p.slice(8));
      else if (type === 15 && hear) hear(Object.assign(new Error(tr('Klucz jest nieważny')), { bad: !secret }));
      else if (type === 3 && secret) {
        const body = cbcOpen(secret, p.slice(6, -32));
        if (bytes.equal(crypto.sha256(bytes.concat(p.slice(0, 6), body)), p.slice(-32))) got(body.slice(2, body.length - (p[5] >> 4)));
      }
    }
  };
  if (s.v === 3) {
    try {
      const key = bytes.fromHex(s.key), answer = wait(4000);
      c.write(wrap(0, bytes.fromHex(s.token)));
      const a = await answer, plain = a.length === 64 && cbcOpen(key, a.slice(0, 32));
      if (!plain || !bytes.equal(crypto.sha256(plain), a.slice(32))) throw Object.assign(new Error(tr('Klucz jest nieważny')), { bad: true });
      secret = xor(plain, key);
    } catch (e) { it.close(); throw e; }
    await pause(1000); // zaraz po zalogowaniu urządzenie gubi polecenia
  }
  it.tell = f => c.write(s.v === 3 ? wrap(6, packet(id, f)) : packet(id, f));
  it.ask = async f => {
    for (let n = 0; ; n++) {
      const answer = wait(2500, STATE);
      it.tell(f);
      try { return await answer; } catch (e) { if (n || it.dead) { it.close(); throw e; } }
    }
  };
  // O dodatki pytamy raz. Brak odpowiedzi znaczy, że ten model ich nie ma, więc połączenie zostaje.
  it.peek = (f, want) => { const answer = wait(2500, want); it.tell(f); return answer.catch(e => { if (it.dead) throw e; return null; }); };
  return it;
}

const STATE = b => b[0] === 0xC0 && b.length > 16;
function read(b) {
  const temp = (x, tenth) => { if (x === 255) return null; const t = (x - 50) / 2; return tenth ? Math.trunc(t) + (t < 0 ? -tenth : tenth) / 10 : t; };
  const alt = b[13] & 31, dec = b[10] & 4 ? 0 : b[15];
  return { on: !!(b[1] & 1), set: (alt ? alt + 12 : (b[2] & 15) + 16) + (b[2] & 16 ? .5 : 0), mode: b[2] >> 5, fan: b[3] & 127, swing: b[7] & 15,
    turbo: !!(b[8] & 32 || b[10] & 2), follow: b[8] & 128, auxOnly: b[8] & 64, eco: !!(b[9] & 16), clean: b[9] & 32, aux: b[9] & 8, filter: !!(b[13] & 32), sleep: !!(b[10] & 1), fahr: b[10] & 4,
    room: temp(b[11], dec & 15), out: temp(b[12], dec >> 4), display: b[14] !== 0x70, error: b[16], hum: b.length > 19 ? b[19] & 127 : 40, frost: b.length > 21 ? b[21] & 128 : 0 };
}
const QUERY = [0x41, 0x81, 0, 0xFF, 3, 0xFF, 0, 2, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 3];
const LIGHT = [0x41, 0x42, 0, 0xFF, 2, 0, 2, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0];
// Polecenie niesie wszystkie ustawienia naraz, dlatego to, czego nie zmieniamy, odsyłamy takie, jakie było.
function command(s) {
  const whole = Math.floor(s.set), near = whole >= 17 && whole <= 30;
  return [0x40, 0x42 | (s.on ? 1 : 0), (near ? whole - 16 : 0) | (s.set % 1 ? 16 : 0) | s.mode << 5, s.fan, 0x7F, 0x7F, 0, 0x30 | s.swing, s.follow | (s.turbo ? 32 : 0),
    (s.eco ? 128 : 0) | s.clean | s.aux, (s.sleep ? 1 : 0) | (s.turbo ? 2 : 0) | s.fahr, 0, 0, 0, 0, 0, 0, 0, near ? 0 : whole - 12 & 31, s.hum, 0, s.frost, s.auxOnly ? 8 : 0, 0];
}

// ---- dodatki: zużycie prądu, wilgotność i funkcje, które ma tylko część modeli ----
// Numery funkcji i postać odpowiedzi według biblioteki msmart-ng (licencja MIT).
const le = b => b.reduceRight((n, x) => n * 256 + x, 0);
const CAPS = b => b[0] === 0xB5, PROPS = b => b[0] === 0xB1 || b[0] === 0xB0;
// Lista „numer funkcji, długość, wartość”; w odpowiedzi o ustawieniach przed długością stoi jeszcze wynik.
function pairs(b, gap) {
  const o = {};
  let i = 2;
  for (let n = b[1]; n > 0 && i + 3 + gap <= b.length; n--) {
    const size = b[i + 2 + gap];
    if (size && !(gap && b[i + 2] & 16)) o[b[i] | b[i + 1] << 8] = Array.from(b.slice(i + 3 + gap, i + 3 + gap + size));
    i += 3 + gap + size;
  }
  return { o, more: !gap && b.length - i > 1 && !!b[b.length - 2] };
}
const ANGLE = [[0, tr('Ruchome')], [1, tr('Położenie 1')], [25, tr('Położenie 2')], [50, tr('Położenie 3')], [75, tr('Położenie 4')], [100, tr('Położenie 5')]];
const LIMIT = l => [[100, tr('Bez ograniczenia')]].concat(l.map(x => [x, x + '%']));
// Ustawienia, o które pyta się osobno: [numer, nazwa, ikona, kiedy model je ma, odczyt, zapis, wartości do wyboru].
const EXTRA = [
  [0x09, tr('Żaluzje w pionie'), 'fan', v => v[0] === 1, v => v[0], v => [v], () => ANGLE],
  [0x0A, tr('Żaluzje w poziomie'), 'fan', v => v[0] === 1, v => v[0], v => [v], () => ANGLE],
  [0x43, tr('Łagodny nawiew'), 'fan', v => v[0] === 1, v => v[0], v => [v], () => [[1, tr('Wyłączony')], [2, tr('Omija ludzi')], [3, tr('Łagodny')], [4, tr('Bez podmuchu')]]],
  [0x42, tr('Nawiew omija ludzi'), 'fan', v => v[0] === 1, v => v[0] === 2, v => [v ? 2 : 1]],
  [0x18, tr('Bez podmuchu'), 'fan', v => v[0] === 1, v => !!v[0], v => [v ? 1 : 0]],
  [0x59, tr('Nawiew dookoła'), 'fan', v => v[0] === 1, v => v[0] ? v[1] : 0, v => [v ? 1 : 0, v], () => [[0, tr('Wyłączony')], [1, tr('Do góry')], [2, tr('W dół')]]],
  [0x48, tr('Ograniczenie mocy'), 'bolt', v => v[0] >= 1 && v[0] <= 3, v => v[0], v => [v], v => LIMIT(v[0] === 1 ? [75, 50] : [80, 60, 40, 20, 1])],
  [0x67, tr('Szybkie chłodzenie'), 'ac', v => v[0] >= 1 && v[0] <= 4, v => !!v[0], v => [v ? 1 : 0]],
  [0xE3, 'iECO', 'leaf', v => v[0] > 0, v => !!v[1], v => [0, 1, v ? 1 : 0].concat(Array(10).fill(0))],
  [0xCD, tr('Cicha praca na zewnątrz'), 'mute', v => v[0] === 1 || v[0] === 3, v => v[0] === 3, v => [v ? 3 : 0]],
  [0x39, tr('Samoczyszczenie'), 'drop', v => v[0] === 1, v => !!v[0], v => [v ? 1 : 0]],
  [0x4B, tr('Świeże powietrze'), 'wind', v => v[0] === 1, v => v[0] ? v[1] : 0, v => [v ? 1 : 0, v, 255]],
  [0x22C, tr('Dźwięki'), 'volume', v => v[0] === 1, v => !!v[0], v => [v ? 1 : 0]]
];
// Te ustawienia niesie zwykłe polecenie ze stanem.
const PLAIN = {
  ion: [tr('Jonizator'), 'wind', c => (c[0x21E] || [])[0] === 1, 'clean', 32],
  frost: [tr('Ochrona przed zamarzaniem'), 'snow', c => (c[0x213] || [])[0] === 1, 'frost', 128],
  aux: [tr('Dogrzewanie elektryczne'), 'heater', c => (c[0x219] || [])[0] === 1, 'aux', 8]
};
const owned = d => EXTRA.filter(x => d.caps && d.caps[x[0]] && x[3](d.caps[x[0]]));
const side = c => { const v = (c && c[0x215] || [])[0]; return v === 1 || v === 3; };
// Polecenie nie pomieści mniej niż 13 stopni.
const range = d => { const t = d.caps && d.caps[0x225]; return t && t.length >= 6 && Math.min(t[0], t[2], t[4]) >= 20 ? [Math.max(13, Math.min(t[0], t[2], t[4]) / 2), Math.max(t[1], t[3], t[5]) / 2] : [16, 30]; };

// Liczniki prądu są zapisane dziesiętnie (po dwie cyfry w bajcie) albo dwójkowo, zależnie od modelu.
const bcd = b => b.every(x => x >> 4 < 10 && (x & 15) < 10) ? b.reduce((n, x) => n * 100 + (x >> 4) * 10 + (x & 15), 0) : null;
function energy(d, s, b) {
  const kind = (d.caps && d.caps[0x216] || [])[0], total = b.slice(4, 8), now = b.slice(12, 16), watts = b.slice(16, 19);
  const sure = kind === 2 || kind === 3; // model sam mówi, że liczy dziesiętnie
  if (!sure && (bcd(total) === null || bcd(now) === null)) s.bin = true;
  const plain = !sure && (kind === 4 || kind === 5 || s.bin), be = x => x.reduce((n, y) => n * 256 + y, 0);
  const kwh = x => plain || bcd(x) === null ? be(x) / 10 : bcd(x) / 100, w = plain || bcd(watts) === null ? be(watts) / 10 : bcd(watts) / 10;
  return total.concat(now, watts).some(x => x) ? { total: kwh(total), run: kwh(now), watts: w < 15000 ? w : null } : {};
}
const GROUPS = {
  4: (b, d, s) => energy(d, s, Array.from(b)),
  5: b => ({ hum: b[4] > 0 && b[4] <= 100 ? b[4] : null, defrost: !!b[10] }),
  7: b => ({ outer: le(b.slice(10, 12)) }),
  1: b => ({ hz: b[4] })
};
// Dzienne zużycie liczy się od ostatniego wskazania z poprzedniego dnia.
function daily(s, total) {
  const t = time.parts(Date.now()), day = `${t.year}-${t.month}-${t.day}`, was = s.meter || {};
  if (was.day !== day || total < was.base) s.meter = { day, base: was.last !== undefined && was.last <= total && Date.now() - (was.at || 0) < 86400000 ? was.last : total };
  s.meter.last = total; s.meter.at = Date.now();
  if (s.meter.day !== was.day || !(Date.now() - s.meter.kept < 1800000)) { s.meter.kept = Date.now(); store.set('devices', saved); } // częsty zapis zużywa kartę
  return Math.round((total - s.meter.base) * 100) / 100;
}
async function learn(id, l, d, s) {
  const caps = {};
  for (let n = 0; n < 2; n++) {
    const b = await l.peek(frame(3, n ? [0xB5, 1, 1, 1] : [0xB5, 1, 0]), CAPS);
    if (!b) { if (!n) return; break; } // starsze modele nie znają tego pytania
    const r = pairs(b, 0);
    Object.assign(caps, r.o);
    if (!r.more) break;
  }
  d.caps = s.caps = caps; store.set('devices', saved);
}
async function ask1(l, d) {
  const list = owned(d).map(x => x[0]);
  if (!list.length) return;
  const b = await l.peek(frame(3, [0xB1, list.length].concat(...list.map(x => [x & 255, x >> 8]))), PROPS);
  if (b) d.props = Object.assign(d.props || {}, pairs(b, 1).o);
}
// Każde pytanie to osobne zadanie w kolejce, żeby naciśnięcie klawisza nie czekało na wszystkie.
async function deepen(id) {
  const d = devs[id], s = saved[id], step = work => run(id, async l => { await work(l); });
  d.next = time.mono() + (s.cloud ? 300000 : 60000);
  if (!(time.mono() < d.again)) { d.again = time.mono() + 21600000; d.quiet = {}; d.asked = false; } // brak odpowiedzi mógł być przypadkiem
  if (!d.caps && !d.asked) { await step(l => learn(id, l, d, s)); d.asked = true; }
  d.quiet = d.quiet || {}; d.more = d.more || {};
  for (const g of [4, 5, 7, 1]) {
    if ((d.quiet[g] || 0) > 1) continue;
    await step(async l => {
      const b = await l.peek(frame(3, [0x41, 0x21, 1, 0x40 | g].concat(Array(16).fill(0))), x => x[0] === 0xC1 && (x[3] & 15) === g && x.length > 14);
      if (!b) { d.quiet[g] = (d.quiet[g] || 0) + 1; return; }
      d.quiet[g] = 0; Object.assign(d.more, GROUPS[g](b, d, s));
      if (g === 4 && d.more.total) d.more.day = daily(s, d.more.total);
    });
  }
  await step(l => ask1(l, d));
}

// Polecenia do jednego urządzenia idą po kolei, przez jedno połączenie.
function run(id, work) {
  const d = devs[id];
  if (!d) return Promise.reject(new Error(tr('Klimatyzator jest niedostępny')));
  const next = (d.busy || Promise.resolve()).catch(() => 0).then(async () => {
    const s = saved[id];
    if (locked(s, {})) throw new Error(tr('Zaloguj się najpierw do NetHome Plus'));
    if (d.link && !d.link.dead && Date.now() - d.link.since > 6 * 3600000) d.link.close();
    try {
      if (!d.link || d.link.dead) d.link = s.cloud ? relay(id) : await connect(id, s);
      const st = await work(d.link, d);
      d.bad = false; d.why = ''; d.seen = Date.now(); d.miss = 0; if (st) d.st = read(st);
    } catch (e) { if (e.bad) d.bad = true; d.why = e.message; throw e; }
    publish();
  });
  d.busy = next;
  return next;
}
const ask = id => { const d = devs[id]; return run(id, l => l.ask(frame(3, QUERY))).then(() => { if (!(time.mono() < d.next)) return deepen(id); }).catch(() => { d.miss = (d.miss || 0) + 1; publish(); }); };
const send = (id, o) => run(id, async (l, d) => {
  if (!d.st || Date.now() - d.seen > 45000) d.st = read(await l.ask(frame(3, QUERY)));
  return l.ask(frame(2, command(Object.assign({}, d.st, typeof o === 'function' ? o(d.st) : o))));
});

function onPacket(b, ip) {
  const v = b[0] === 0x83 && b[1] === 0x70 ? 3 : b[0] === 0x5A && b[1] === 0x5A ? 2 : 0;
  if (!v) return;
  if (v === 3) b = b.slice(8, -16);
  if (b.length < 104) return;
  let p; try { p = crypto.ecbDecrypt(ENC, b.slice(40, -16)); } catch (e) { return; }
  const id = bytes.hex(b.slice(20, 26)), ssid = bytes.text(p.slice(41, 41 + p[40])), port = u16(p, 4);
  if (!/^\w+_ac_/i.test(ssid) || !port) return; // tylko klimatyzatory pokojowe
  const s = saved[id] || {};
  if (s.ip !== ip || s.port !== port || s.v !== v) {
    saved[id] = Object.assign(s, { ip, port, v, cloud: v === 3 && !!s.cloud, name: s.name || tr('Klimatyzator ') + ssid.split('_')[2] }); store.set('devices', saved);
    if (devs[id] && devs[id].link) devs[id].link.close();
  }
  if (!devs[id]) { devs[id] = {}; ask(id); publish(); }
}
const scan = () => { for (const ip of ['255.255.255.255'].concat(manual)) for (const port of [6445, 20086]) sock.send(HELLO, ip, port); };

const online = d => !!d.st && (d.miss || 0) < 3, setTemp = (id, t) => { const [min, max] = range(devs[id] || {}); return { set: Math.min(Math.max(Math.round(t * 2) / 2, min), max), fahr: 0 }; };
const soft = s => /^.[a-ząćęłńóśźż]/.test(s) ? s[0].toLowerCase() + s.slice(1) : s;
const deg = t => num(t).replace('-', '−') + '°';
const born = time.mono(), early = () => time.mono() - born < 12000; // tuż po starcie urządzenia dopiero się zgłaszają
function publish() {
  const out = [], ids = Object.keys(devs);
  for (const id of ids) {
    const d = devs[id], s = saved[id], st = d.st || {}, up = online(d), heat = st.mode !== 5, name = s.name, needs = locked(s, d);
    out.push({
      id, name, kind: 'climate', detail: tr('klimatyzator'), icon: 'ac', link: up ? s.cloud ? tr('Przez internet') : tr('Lokalnie') : tr('Brak połączenia'), state: up ? st.on ? 'on' : 'off' : 'offline',
      big: up && st.on && heat ? deg(st.set) : '',
      status: needs ? tr('Czeka na logowanie') : !up ? tr('Brak odpowiedzi') : [st.on ? (MODES[st.mode] || tr('Włączony')) + (heat ? tr(' do ') + deg(st.set) : '') : tr('Wyłączony'), st.room !== null ? tr('w pokoju ') + deg(st.room) : '', st.error ? tr('błąd ') + st.error : ''].filter(Boolean).join(', '),
      actions: [{ id: 'toggle', label: tr('Przełącz') }, { id: 'on', label: tr('Włącz') }, { id: 'off', label: tr('Wyłącz') }, { id: 'warmer', label: tr('Cieplej o 1°') }, { id: 'cooler', label: tr('Chłodniej o 1°') },
        { id: 'mode:cool', label: tr('Chłodzenie') }, { id: 'mode:heat', label: tr('Grzanie') }, { id: 'mode:dry', label: tr('Osuszanie') }, { id: 'mode:fan', label: tr('Tylko nawiew') }, { id: 'mode:auto', label: tr('Tryb automatyczny') }, { id: 'mode:next', label: tr('Następny tryb') },
        { id: 'fan:next', label: tr('Siła nawiewu: następna') }, { id: 'fan:auto', label: tr('Nawiew automatyczny') }, { id: 'quiet', label: tr('Tryb cichy'), on: st.fan === 20 }, { id: 'turbo', label: tr('Turbo'), on: st.turbo }, { id: 'eco', label: tr('Tryb Eco'), on: st.eco }, { id: 'swing', label: tr('Ruch żaluzji'), on: !!(st.swing & 12) }].concat(side(d.caps) ? [{ id: 'side', label: tr('Ruch żaluzji na boki'), on: !!(st.swing & 3) }] : [], [ { id: 'sleep', label: tr('Tryb nocny'), on: st.sleep }, { id: 'light', label: tr('Wyświetlacz') }]).map(a => a.id.startsWith('mode:') && MODE_IDS[a.id.slice(5)] === st.mode ? Object.assign(a, { on: true }) : a),
      levels: [{ id: 'temp', label: tr('Temperatura'), value: st.set || 22, min: range(d)[0], max: range(d)[1], unit: '°' }, { id: 'fan', label: tr('Nawiew'), value: st.fan > 100 ? 0 : st.fan || 0 }]
    });
    const m = d.more || {}, c = d.caps || {}, p = d.props || {}, number = n => num(Math.round(n * 10) / 10);
    const piece = (k, part, icon, o) => out.push(Object.assign({ id: id + '.' + k, of: id, part, name: name + ': ' + soft(part), kind: 'value', icon, state: up ? 'info' : 'offline', label: part, detail: tr('odczyt') }, typeof o === 'string' ? { big: o, status: o } : o));
    for (const [k, part, t, label] of [['room', tr('Temperatura'), st.room, name], ['out', tr('Na zewnątrz'), st.out, tr('Na dworze')]])
      if (t !== null && t !== undefined) piece(k, part, 'thermometer', { big: deg(t), label, status: deg(t) });
    if (!d.st) continue;
    if (m.hum) piece('hum', tr('Wilgotność'), 'drop', m.hum + '%');
    const watts = m.watts || m.outer;
    if (m.watts || m.total || m.outer) piece('watts', m.watts || !m.outer ? tr('Pobór mocy') : tr('Pobór mocy jednostki zewnętrznej'), 'bolt', number(watts || 0) + ' W');
    if (m.total) for (const [k, part, n] of [['day', tr('Energia dziś'), m.day], ['total', tr('Energia łącznie'), m.total]]) piece(k, part, 'bolt', num(Math.round(n * 100) / 100) + ' kWh');
    if (m.hz !== undefined) piece('hz', tr('Sprężarka'), 'ac', m.hz ? m.hz + ' Hz' : { label: tr('Nie pracuje'), status: tr('Nie pracuje') });
    if (m.defrost !== undefined) piece('defrost', tr('Odszranianie'), 'snow', { label: m.defrost ? tr('Trwa odszranianie') : tr('Nie'), status: m.defrost ? tr('Trwa odszranianie') : tr('Nie') });
    if (c[0x217] && c[0x217][0] || st.filter) piece('filter', tr('Filtr'), 'wind', { label: st.filter ? tr('Filtr do czyszczenia') : tr('Filtr czysty'), status: st.filter ? tr('Do czyszczenia') : tr('Czysty'), color: st.filter ? '#A3211B' : undefined });
    piece('error', tr('Błąd'), 'alert', st.error ? { big: 'E' + st.error, status: tr('Kod ') + st.error, color: '#A3211B' } : { label: tr('Brak błędów'), status: tr('Brak') });
    const flip = (k, part, icon, on) => piece(k, part, icon, { kind: 'switch', state: !up ? 'offline' : on ? 'on' : 'off', detail: '', status: on ? tr('Włączone') : tr('Wyłączone'), actions: [{ id: 'toggle', label: tr('Przełącz') }, { id: 'on', label: tr('Włącz') }, { id: 'off', label: tr('Wyłącz') }] });
    const dial = (k, part, icon, v, min, max, step) => piece(k, part, icon, { kind: 'number', detail: '', big: v + '%', status: v + '%', levels: [{ id: 'set', label: part, value: v, min, max, unit: '%', step }] });
    for (const k in PLAIN) { const [part, icon, has, field] = PLAIN[k]; if (has(c)) flip(k, part, icon, !!st[field]); }
    if (c[0x21F] && (c[0x21F][0] === 2 || c[0x21F][0] === 3)) dial('dry', tr('Wilgotność docelowa'), 'drop', st.hum || 40, 35, 85, 5);
    for (const [no, part, icon, , get, , list] of owned(d)) {
      if (!p[no]) continue;
      const k = 'p' + no, v = get(p[no]);
      if (no === 0x4B) { dial(k, part, icon, v, 0, 100, 10); continue; }
      if (!list) { flip(k, part, icon, v); continue; }
      const all = list(c[no]), cur = all.find(x => x[0] === v), text = cur ? cur[1] : String(v);
      piece(k, part, icon, { kind: 'choice', detail: '', [text.length < 6 ? 'big' : 'label']: text, status: text, actions: [{ id: 'next', label: tr('Następny') }].concat(all.map(x => ({ id: '=' + x[0], label: x[1], on: x[0] === v }))) });
    }
  }
  entities.set(out);
  const ok = ids.filter(id => online(devs[id])).length, needs = ids.some(id => locked(saved[id], devs[id])), lost = ids.find(id => saved[id].cloud && devs[id].why && !online(devs[id]));
  if (ids.length && !needs && !lost && ok < ids.length && early()) return status(tr('Łączę się z klimatyzatorem'), 'busy');
  if (lost && refused && refused.until === Infinity) return status(`${saved[lost].name}: ${devs[lost].why}`, 'stop');
  status(!ids.length || needs ? tr('Zaloguj się do NetHome Plus') : lost ? `${saved[lost].name}: ${devs[lost].why}` : tr`Połączone klimatyzatory: ${ok} z ${ids.length}`, ids.length > 0 && ok === ids.length);
}

// ---- chmura ----
// Dla chmury panel jest jednym telefonem. Stały numer nie mnoży sesji na koncie, a ich liczba jest ograniczona.
const DEVICE = store.get('device') || bytes.hex(crypto.random(8));
const BUSY = 9999, EXPIRED = [3106, 3144], REFUSED = [3101, 3102], SILENT = [1306, 3176], WHY = {
  3101: tr('zły e-mail albo hasło'), 3102: tr('zły e-mail albo hasło'), 7610: tr('za dużo nieudanych logowań, spróbuj za kilka minut'),
  65027: tr('za dużo zalogowanych urządzeń'), 1306: tr('klimatyzator nie odpowiada'), 3176: tr('klimatyzator nie odpowiada'), 9999: tr('serwer chwilowo nie działa') };
const hash = s => bytes.hex(crypto.sha256(s)), rnd = n => bytes.hex(crypto.random(n));
const general = app => ({ appId: app, src: app, format: 2, clientType: 1, language: 'en_US', deviceId: DEVICE, stamp: new Date().toISOString().replace(/\D/g, '').slice(0, 14) });
async function post(name, url, type, headers, body) {
  for (let n = 0; ; n++) {
    const r = await http({ method: 'POST', url, headers: Object.assign({ 'Content-Type': type }, headers), body });
    let j; try { j = JSON.parse(r.body); } catch (e) { throw new Error(tr`Serwer ${name} odpowiada błędem ${r.status}`); }
    const code = +(j.errorCode !== undefined ? j.errorCode : j.code);
    if (code === 0) return j.result || j.data || {};
    if (code !== BUSY || n) throw Object.assign(new Error(`${name}: ${WHY[code] || j.msg || tr('błąd')} (${code})`), { code });
    await pause(1000); // czasem mija samo
  }
}
const NETHOME = {
  name: 'NetHome Plus', app: '1017', secret: '3742e9e5842d4ad59c2db887e12449f9',
  call(path, session, data) {
    const o = Object.assign(general(this.app), { sessionId: session }, data), keys = Object.keys(o).sort();
    o.sign = hash(path + keys.map(k => k + '=' + o[k]).join('&') + this.secret);
    return post(this.name, 'https://mapp.appsmb.com' + path, 'application/x-www-form-urlencoded', {}, keys.concat('sign').map(k => k + '=' + encodeURIComponent(o[k])).join('&'));
  },
  async login({ email, pass }) {
    const { loginId } = await this.call('/v1/user/login/id/get', '', { loginAccount: email });
    const r = await this.call('/v1/user/login', '', { loginAccount: email, password: hash(loginId + pass + this.secret) });
    return { id: r.sessionId, key: crypto.ecbDecrypt(bytes.hex(crypto.md5(this.secret)).slice(0, 16), bytes.fromHex(r.accessToken)) }; // key szyfruje polecenia
  }
};

// Jedna sesja na całe konto i jedno zapytanie naraz: druga sesja unieważnia pierwszą.
let account = store.get('account'), session = null, refused = null, line = Promise.resolve();
async function enter() {
  if (session) return session;
  if (!account) throw new Error(tr('Zaloguj się do NetHome Plus'));
  if (refused && Date.now() < refused.until) throw refused.e;
  try { session = await NETHOME.login(account); refused = null; return session; } catch (e) {
    if (e.code) refused = { e, until: REFUSED.includes(e.code) ? Infinity : Date.now() + (e.code === BUSY ? 60000 : 300000) }; // powtarzanie złego hasła blokuje konto
    throw e;
  }
}
const number = id => String(Array.from(bytes.fromHex(id)).reduceRight((n, x) => n * 256 + x, 0));
const identify = n => bytes.hex(Array.from({ length: 6 }, () => { const x = n % 256; n = Math.floor(n / 256); return x; }));
const HEAD = bytes.fromHex('5a5a01005900200001000000272411090d0a1214da49000000100000000000000000000000000000');
// Chmura chce pakietu bez szyfrowania, zapisanego jako liczby ze znakiem po przecinku, a dopiero ten tekst jest zaszyfrowany.
async function relayed(id, f, want) {
  const p = bytes.concat(HEAD, f, ZERO); p[4] = p.length;
  const order = Array.from(p, x => x > 127 ? x - 256 : x).join(',');
  for (let n = 0; ; n++) {
    const s = await enter();
    try {
      const { reply } = await NETHOME.call('/v1/appliance/transparent/send', s.id, { order: bytes.hex(crypto.ecbEncrypt(s.key, order)), funId: '0000', applianceId: number(id) });
      const a = reply ? bytes.text(crypto.ecbDecrypt(s.key, bytes.fromHex(reply))).split(',').slice(40).map(x => x & 255) : [];
      const b = a[0] === 0xAA && a[2] === 0xAC && a[1] > 12 && a.length > a[1] ? a.slice(10, a[1] - 1) : [];
      return want(b) ? b : null;
    } catch (e) {
      if (!EXPIRED.includes(e.code)) throw e;
      session = null;
      if (n) throw e;
    }
  }
}
const through = (id, f, want = STATE) => { const next = line.then(() => relayed(id, f, want)); line = next.catch(() => 0); return next; };
// Ta sama postać co połączenie z connect(), tylko przez internet.
const relay = id => ({
  dead: false, since: Date.now(), close() { this.dead = true; },
  tell: (f, want) => through(id, f, want).catch(e => { if (!SILENT.includes(e.code)) throw e; return null; }), // polecenie mogło dojść, zabrakło potwierdzenia
  peek(f, want) { return this.tell(f, want); },
  async ask(f) {
    let a = await this.tell(f);
    if (!a) { await pause(1500); a = await through(id, frame(3, QUERY)); }
    if (!a) throw new Error(tr('NetHome Plus: niezrozumiała odpowiedź klimatyzatora'));
    return a;
  }
});

// Druga chmura tego samego producenta: SmartHome (dawniej MSmartHome). Nadal wydaje klucze, ale tylko do urządzeń dodanych w tamtej aplikacji.
const SMART = {
  name: 'SmartHome', app: '1010', secret: 'ac21b9f9cbfe4ca5a88562ef25e2b768',
  call(path, token, data) {
    const body = JSON.stringify(path === '/mj/user/login' ? data : Object.assign(general(this.app), { reqId: rnd(16) }, data)), random = rnd(16);
    return post(this.name, 'https://mp-prod.appsmb.com/mas/v5/app/proxy?alias=' + path, 'application/json',
      { secretVersion: '1', sign: bytes.hex(crypto.hmac('PROD_VnoClJI9aikS8dyy', 'meicloud' + body + random)), random, accessToken: token }, body);
  },
  async login(email, password) {
    const { loginId } = await this.call('/v1/user/login/id/get', '', { loginAccount: email }), g = general(this.app), md5 = s => bytes.hex(crypto.md5(s));
    const r = await this.call('/mj/user/login', '', {
      data: { platform: 2, deviceId: DEVICE },
      iotData: { appId: g.appId, src: g.src, clientType: 1, loginAccount: email, iampwd: hash(loginId + md5(md5(password)) + this.secret), password: hash(loginId + hash(password) + this.secret), pushToken: rnd(60), stamp: g.stamp, reqId: rnd(16) }
    });
    return r.mdata.accessToken;
  }
};
// Klucz, który biblioteka midea-local próbuje na końcu: przyjmuje go część urządzeń.
const COMMON = {
  token: 'ee755a84a115703768bcc7c6c13d3d629aa416f1e2fd798beb9f78cbb1381d091cc245d7b063aad2a900e5b498fbd936c811f5d504b2e656d4f33b3bbc6d1da3',
  key: 'ed37bd31558a4b039aaf4e7a7a59aa7a75fd9101682045f69baf45d28380ae5c'
};

// Chmura potrafi wydać klucz, który nie pasuje, więc zapisujemy dopiero taki, z którym klimatyzator odpowie.
async function fits(id, t) {
  const old = { token: saved[id].token, key: saved[id].key, cloud: saved[id].cloud };
  if (devs[id].link) devs[id].link.close();
  Object.assign(saved[id], { token: t.token.toLowerCase(), key: t.key.toLowerCase(), cloud: false });
  let ok = true;
  try { await run(id, l => l.ask(frame(3, QUERY))); } catch (e) { ok = false; Object.assign(saved[id], old); }
  if (devs[id].link && !ok) devs[id].link.close();
  store.set('devices', saved);
  return ok;
}
async function fromCloud(c, session, id) {
  const raw = bytes.fromHex(id); let got = false, error = null;
  for (const x of [raw, raw.slice().reverse(), bytes.concat(raw, [0, 0])]) { // zależnie od urządzenia skrót liczy się na jeden z trzech sposobów
    const h = crypto.sha256(x), udpid = bytes.hex(xor(h.slice(0, 16), h.slice(16)));
    let list;
    try { list = (await c.call('/v1/iot/secure/getToken', session, { udpid, applianceCodes: number(id) })).tokenlist || []; } catch (e) { error = e; if (!e.code || e.code === BUSY) break; continue; }
    const t = list.find(x => x.udpId === udpid && x.token && x.key);
    if (!t) continue;
    got = true;
    if (await fits(id, t)) return true;
  }
  if (got) throw new Error(tr('Klimatyzator nie przyjął klucza z chmury. Wyłącz go na chwilę z prądu i spróbuj ponownie'));
  if (error) throw error;
  return false;
}
async function pair(email, password) {
  if (!email || !password) throw new Error(tr('Wpisz e-mail i hasło'));
  const near = [], far = [], errors = {}, mine = { email, pass: hash(password) }; let list = null;
  const here = id => saved[id].ip, waiting = () => Object.keys(devs).filter(id => saved[id].v === 3 && !near.includes(id) && !far.includes(id) && (saved[id].cloud || !online(devs[id])));
  const keys = async (c, s) => {
    for (const id of waiting().filter(here)) try { if (await fromCloud(c, s, id)) near.push(id); } catch (e) { errors[c.name] = e; if (e.code === BUSY) return; }
  };
  store.set('device', DEVICE);
  try {
    const s = await NETHOME.login(mine);
    list = ((await NETHOME.call('/v1/appliance/user/list/get', s.id, {})).list || []).filter(x => /^0xac$/i.test(x.type)).map(x => ({ id: identify(+x.id), name: String(x.name || '').trim() }));
    await keys(NETHOME, s.id);
    for (const id of waiting().filter(here)) if (await fits(id, COMMON)) near.push(id);
    const was = [account, session, refused];
    [account, session, refused] = [mine, s, null];
    // Bez klucza zostaje sterowanie przez chmurę. Dotyczy to też klimatyzatora z konta, którego panel nie widzi w sieci.
    for (const { id, name } of list) {
      if (near.includes(id) || devs[id] && !waiting().includes(id)) continue;
      const old = saved[id], had = devs[id];
      if (had && had.link) had.link.close();
      saved[id] = Object.assign({ v: 3, name: name || tr('Klimatyzator ') + id.slice(0, 4).toUpperCase() }, old, { cloud: true }); devs[id] = had || {};
      try { await run(id, l => l.ask(frame(3, QUERY))); far.push(id); if (name) saved[id].name = name; } catch (e) {
        errors.relay = e;
        if (old) saved[id] = old; else { delete saved[id]; delete devs[id]; }
        if (had && had.link) had.link.close();
      }
    }
    if (far.length || list.some(x => saved[x.id] && saved[x.id].cloud)) { store.set('account', mine); store.set('devices', saved); } else [account, session, refused] = was;
  } catch (e) { errors[NETHOME.name] = e; }
  if (!list || waiting().some(id => !list.some(x => x.id === id))) try { await keys(SMART, await SMART.login(email, password)); } catch (e) { errors[SMART.name] = errors[SMART.name] || e; }
  publish();
  const names = l => l.map(id => saved[id].name).join(', '), a = errors[NETHOME.name], b = errors[SMART.name], left = waiting();
  if (near.length || far.length) return { message: [near.length && tr('Połączono w sieci domowej: ') + names(near), far.length && tr('Połączono przez internet: ') + names(far), left.length && tr('Bez połączenia: ') + names(left)].filter(Boolean).join('. ') };
  if (errors.relay) throw new Error(tr`Konto jest dobre, ale klimatyzator się nie odezwał. Sprawdź, czy działa w aplikacji NetHome Plus, i spróbuj ponownie. ${errors.relay.message}`);
  for (const e of [b, a]) if (e && !e.code) throw e; // sieć albo sam klimatyzator
  if (list && list.length) return { message: tr('Klimatyzatory z tego konta są już połączone') };
  if (list) throw new Error(tr('Na tym koncie NetHome Plus nie ma klimatyzatora. Zaloguj się kontem, na którym działa w aplikacji'));
  throw new Error(tr`Logowanie się nie udało. ${a.message}`);
}
function leave() {
  account = session = refused = null;
  for (const id in saved) if (saved[id].cloud) {
    if (devs[id] && devs[id].link) devs[id].link.close();
    if (saved[id].ip) { delete saved[id].cloud; devs[id] = {}; } else { delete saved[id]; delete devs[id]; }
  }
  store.set('account', null); store.set('devices', saved); publish();
  return { message: tr('Wylogowano. Dane konta zostały usunięte z panelu.') };
}

// Zmiana jednego z dodatkowych ustawień: what to polecenie z klawisza albo liczba z pokrętła.
function adjust(id, k, what) {
  const d = devs[id];
  if (!d || !d.st) return Promise.reject(new Error(tr('Klimatyzator jest niedostępny')));
  const bool = on => what === 'toggle' ? !on : what === 'on' ? true : what === 'off' ? false : null, bad = () => Promise.reject(new Error(tr('Nieznane polecenie ') + what));
  if (k === 'dry') return typeof what === 'number' ? send(id, { hum: Math.min(Math.max(Math.round(what), 35), 85) }) : bad();
  if (PLAIN[k]) { const [, , , field, bit] = PLAIN[k]; return bool(true) === null ? bad() : send(id, st => ({ [field]: bool(!!st[field]) ? bit : 0 })); }
  const x = owned(d).find(x => 'p' + x[0] === k);
  if (!x) return Promise.reject(new Error(tr('To tylko odczyt')));
  const [no, , , , get, put, list] = x, was = d.props && d.props[no] ? get(d.props[no]) : 0;
  let v;
  if (no === 0x4B) v = typeof what === 'number' ? Math.min(Math.max(Math.round(what), 0), 100) : null;
  else if (!list) v = bool(was);
  else { const all = list(d.caps[no]).map(x => x[0]); v = what === 'next' ? all[(all.indexOf(was) + 1) % all.length] : all.find(x => '=' + x === what); }
  if (v === null || v === undefined) return bad();
  const raw = put(v);
  return run(id, async l => {
    const b = await l.peek(frame(2, [0xB0, 1, no & 255, no >> 8, raw.length].concat(raw)), PROPS), r = b && pairs(b, 1).o[no];
    if (b && !r) throw new Error(tr('Klimatyzator nie przyjął tego ustawienia'));
    d.props = Object.assign(d.props || {}, { [no]: r || (no === 0xE3 ? raw.slice(1, 3) : raw) });
  });
}

module.exports = {
  start() {
    sock = net.udp(0, onPacket);
    for (const id in saved) if (saved[id].ip || saved[id].cloud) { devs[id] = { caps: saved[id].caps }; ask(id); }
    publish(); scan(); setTimeout(scan, 2000); setTimeout(publish, 12500);
    let n = 0;
    setInterval(() => {
      if (++n % 30 === 0 || !Object.keys(devs).length || Object.keys(devs).some(id => !saved[id].cloud && !online(devs[id]))) scan();
      for (const id in devs) { // przez chmurę co 30 s, a z odrzuconym kluczem co minutę
        const s = saved[id];
        if (s.cloud ? n % 3 === 0 : s.v !== 3 || s.key && !(devs[id].bad && n % 6)) ask(id);
      }
    }, 10000);
  },
  setup(step, v) { return step === 'logout' ? leave() : pair(String(v.email || '').trim(), String(v.password || '')); },
  action(id, what) {
    const [a, v] = what.split(':'), [dev, k] = id.split('.');
    if (k) return adjust(dev, k, what);
    if (a === 'toggle') return send(id, st => ({ on: !st.on }));
    if (a === 'on' || a === 'off') return send(id, { on: a === 'on' });
    if (a === 'warmer' || a === 'cooler') return send(id, st => setTemp(id, st.set + (a === 'warmer' ? 1 : -1)));
    if (a === 'mode' && v === 'next') return send(id, st => ({ on: true, mode: st.mode % 5 + 1 }));
    if (a === 'mode' && MODE_IDS[v]) return send(id, { on: true, mode: MODE_IDS[v] });
    if (a === 'fan') return send(id, st => ({ fan: v === 'auto' ? 102 : FANS[(FANS.findIndex(x => x >= st.fan && x <= 100) + 1 || 1) % 6], turbo: false }));
    if (a === 'quiet') return send(id, st => ({ fan: st.fan === 20 ? 102 : 20, turbo: false }));
    if (a === 'turbo' || a === 'eco' || a === 'sleep') return send(id, st => ({ [a]: !st[a] }));
    if (a === 'swing') return send(id, st => ({ swing: st.swing & 12 ? st.swing & 3 : st.swing | 12 }));
    if (a === 'side') return send(id, st => ({ swing: st.swing & 3 ? st.swing & 12 : st.swing | 3 }));
    if (a === 'light') return run(id, async l => { await l.tell(frame(3, LIGHT)); return l.ask(frame(3, QUERY)); }); // przełącza, więc bez powtórki
    throw new Error(tr('Nieznane polecenie ') + what);
  },
  level(id, l, v) { const [dev, k] = id.split('.'); return k ? adjust(dev, k, v) : send(id, l === 'temp' ? setTemp(id, v) : { fan: Math.min(Math.max(Math.round(v), 1), 100), turbo: false }); }
};
