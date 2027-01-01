// Protokół Gree: JSON po UDP na porcie 7000. Sinclair sprzedaje klimatyzatory z modułem Wi-Fi Gree.
// Starsze urządzenia szyfrują AES-ECB, nowsze AES-GCM ze stałym wektorem.
const PORT = 7000, NONCE = bytes.fromHex('5440784449675a516c5e6313'), AAD = 'qualcomm-test';
const COMMON = { 1: 'a3K8Bx%2r8Y7#xDh', 2: '{yxAHAY_Lm6pbC/<' };
const COLS = ['Pow', 'Mod', 'SetTem', 'TemUn', 'TemSen', 'WdSpd', 'Quiet', 'Tur', 'Lig', 'SwUpDn', 'SwhSlp', 'Blo', 'SvSt', 'Health'];
const MODES = [tr('Automatycznie'), tr('Chłodzi'), tr('Osusza'), tr('Wentyluje'), tr('Grzeje')], MODE_IDS = ['auto', 'cool', 'dry', 'fan', 'heat'];
const FANS = ['auto', '1', '2', '3', '4', '5'];
const saved = store.get('devices') || {}; // mac → {key, v, name}
const devs = {};                          // mac → {ip, port, st, seen, wait, off}
const manual = String(settings.ip || '').split(/[,\s]+/).filter(Boolean);
const names = {};
for (const l of String(settings.names || '').split('\n')) { const [k, v] = l.split('=').map(x => x.trim()); if (k && v) names[k.toLowerCase().replace(/:/g, '')] = v; }
let sock;

const seal = (v, key, o) => {
  const text = JSON.stringify(o);
  if (v === 1) return { pack: bytes.b64(crypto.ecbEncrypt(key, text)) };
  const b = crypto.gcmEncrypt(key, NONCE, text, AAD);
  return { pack: bytes.b64(b.slice(0, -16)), tag: bytes.b64(b.slice(-16)) };
};
function open(v, key, m) {
  const b = bytes.fromB64(m.pack);
  const t = bytes.text(v === 1 ? crypto.ecbDecrypt(key, b, false) : crypto.gcmDecrypt(key, NONCE, bytes.concat(b, bytes.fromB64(m.tag)), AAD));
  return JSON.parse(t.slice(0, t.lastIndexOf('}') + 1));
}
function post(mac, v, key, inner, i) {
  const d = devs[mac];
  sock.send(JSON.stringify(Object.assign({ cid: 'app', i, t: 'pack', uid: 0, tcid: mac }, seal(v, key, inner))), d.ip, d.port);
}
const scan = () => { for (const ip of ['255.255.255.255'].concat(manual)) sock.send('{"t":"scan"}', ip, PORT); };
// Nie każde urządzenie mówi, którego szyfru używa, więc pytamy oboma naraz.
const bind = mac => { for (const v of [1, 2]) post(mac, v, COMMON[v], { mac, t: 'bind', uid: 0 }, 1); };
function ask(mac) {
  const s = saved[mac];
  if (s && s.key) post(mac, s.v, s.key, { cols: COLS, mac, t: 'status' }, 0); else bind(mac);
}

function onPacket(b, ip, port) {
  let m; try { m = JSON.parse(bytes.text(b)); } catch (e) { return; }
  if (!m || !m.pack) return;
  const v = m.tag ? 2 : 1;
  let p = null, mac = Object.keys(devs).find(x => devs[x].ip === ip && devs[x].port === port);
  const keys = [COMMON[v]].concat(mac && saved[mac] && saved[mac].key ? [saved[mac].key] : []);
  for (const k of m.i === 1 ? keys : keys.reverse()) { try { p = open(v, k, m); break; } catch (e) { /* inny klucz */ } }
  if (!p) return;
  if (p.t === 'dev') {
    mac = String(p.mac || p.cid || m.cid || '').toLowerCase();
    if (!/^[0-9a-f]{8,16}$/.test(mac)) return;
    devs[mac] = Object.assign(devs[mac] || { st: {}, seen: 0, hold: {} }, { ip, port });
    const s = saved[mac] = saved[mac] || {};
    // Odpowiada na szukanie, ale nie na pytania: po resecie Wi-Fi ma nowy klucz.
    if (s.key && devs[mac].miss > 2) bind(mac);
    if (p.name && s.name !== p.name) { s.name = p.name; store.set('devices', saved); }
    return ask(mac);
  }
  if (p.t === 'bindok') {
    mac = String(p.mac || mac || '').toLowerCase();
    if (!devs[mac] || !p.key) return;
    saved[mac] = Object.assign(saved[mac] || {}, { key: p.key, v }); store.set('devices', saved);
    return ask(mac);
  }
  if (!mac) return;
  const d = devs[mac], cols = p.t === 'dat' ? p.cols : p.t === 'res' ? p.opt : null, vals = p.t === 'dat' ? p.dat : p.val || p.p;
  if (!Array.isArray(cols) || !Array.isArray(vals)) return;
  cols.forEach((c, i) => { if (p.t === 'res' || !(d.hold[c] > Date.now())) d.st[c] = vals[i]; });
  d.seen = Date.now(); d.miss = 0;
  if (p.t === 'res' && d.wait) { d.wait(); d.wait = null; }
  publish();
}

// Czujnik podaje temperaturę powiększoną o 40, ale niektóre wersje podają ją wprost.
const room = st => st.TemSen > 0 ? st.TemSen >= 40 ? st.TemSen - 40 : st.TemSen : null;
const online = d => d.seen > 0 && (d.miss || 0) < 3;
const born = time.mono(), early = () => time.mono() - born < 12000; // tuż po starcie urządzenia dopiero się zgłaszają
function publish() {
  const out = [];
  for (const mac in devs) {
    const d = devs[mac], st = d.st, on = !!st.Pow, up = online(d), t = room(st);
    const name = names[mac.slice(-4)] || (saved[mac] || {}).name || tr('Klimatyzator ') + mac.slice(-4);
    const deg = st.TemUn ? '°F' : '°', heat = st.Mod !== 3 && st.Mod !== 2;
    out.push({
      id: mac, name, kind: 'climate', detail: tr('klimatyzator'), icon: 'ac', link: up ? tr('Lokalnie') : tr('Brak połączenia'), state: up ? on ? 'on' : 'off' : 'offline',
      big: up && on && heat ? st.SetTem + '°' : '',
      status: !up ? saved[mac] && saved[mac].key ? tr('Brak odpowiedzi') : tr('Odmawia sparowania') : [on ? MODES[st.Mod] + (heat ? tr` do ${st.SetTem}${deg}` : '') : tr('Wyłączony'), t !== null ? tr`w pokoju ${t}°` : ''].filter(Boolean).join(', '),
      actions: [{ id: 'toggle', label: tr('Przełącz') }, { id: 'on', label: tr('Włącz') }, { id: 'off', label: tr('Wyłącz') }, { id: 'warmer', label: tr('Cieplej o 1°') }, { id: 'cooler', label: tr('Chłodniej o 1°') },
        { id: 'mode:cool', label: tr('Chłodzenie') }, { id: 'mode:heat', label: tr('Grzanie') }, { id: 'mode:dry', label: tr('Osuszanie') }, { id: 'mode:fan', label: tr('Tylko nawiew') }, { id: 'mode:auto', label: tr('Tryb automatyczny') }, { id: 'mode:next', label: tr('Następny tryb') },
        { id: 'fan:next', label: tr('Siła nawiewu: następna') }, { id: 'fan:auto', label: tr('Nawiew automatyczny') }, { id: 'quiet', label: tr('Tryb cichy'), on: !!st.Quiet }, { id: 'turbo', label: tr('Turbo'), on: !!st.Tur }, { id: 'swing', label: tr('Ruch żaluzji'), on: st.SwUpDn === 1 }, { id: 'sleep', label: tr('Tryb nocny'), on: !!st.SwhSlp }, { id: 'light', label: tr('Wyświetlacz'), on: !!st.Lig }].map(a => a.id === 'mode:' + MODE_IDS[st.Mod] ? Object.assign(a, { on: true }) : a),
      levels: st.TemUn ? [] : [{ id: 'temp', label: tr('Temperatura'), value: st.SetTem || 22, min: 16, max: 30, unit: '°' }, { id: 'fan', label: tr('Nawiew'), value: (st.WdSpd || 0) * 20 }]
    });
    if (t !== null) out.push({ id: mac + '.room', name: name + tr(': temperatura'), kind: 'value', icon: 'thermometer', state: up ? 'info' : 'offline', big: t + '°', label: name, status: `${t}° w pokoju`, detail: tr('odczyt') });
  }
  entities.set(out);
  const all = Object.values(devs), ok = all.filter(online).length;
  if (ok < (all.length || 1) && early()) return status(tr('Szukam klimatyzatora'), 'busy');
  status(all.length ? tr`Połączone klimatyzatory: ${ok} z ${all.length}` : tr('Nie widzę klimatyzatora w sieci'), all.length > 0 && ok === all.length);
}

async function send(mac, o) {
  const d = devs[mac], s = saved[mac];
  if (!d) throw new Error(tr('Klimatyzator jest niedostępny'));
  if (!s || !s.key) throw new Error(tr('Klimatyzator nie dał się jeszcze sparować'));
  const opt = Object.keys(o);
  for (let n = 0; n < 3; n++) {
    const got = new Promise(ok => { d.wait = () => ok(true); setTimeout(() => ok(false), 1200); });
    post(mac, s.v, s.key, { mac, opt, p: opt.map(k => o[k]), t: 'cmd' }, 0);
    if (await got) { for (const k of opt) { d.st[k] = o[k]; d.hold[k] = Date.now() + 3000; } return publish(); }
  }
  throw new Error(tr('Klimatyzator nie odpowiada'));
}
const setTemp = (mac, t) => send(mac, { TemUn: 0, SetTem: Math.min(Math.max(Math.round(t), 16), 30) });

module.exports = {
  start() {
    sock = net.udp(0, onPacket);
    publish(); scan();
    let n = 0;
    setInterval(() => {
      if (++n % 12 === 0 || !Object.keys(devs).length || Object.values(devs).some(d => !online(d))) scan();
      for (const mac in devs) { devs[mac].miss = (devs[mac].miss || 0) + 1; ask(mac); }
      publish();
    }, 5000);
  },
  async action(mac, what) {
    const st = (devs[mac] || {}).st || {}, [a, v] = what.split(':');
    if (a === 'toggle') return send(mac, { Pow: st.Pow ? 0 : 1 });
    if (a === 'on' || a === 'off') return send(mac, { Pow: a === 'on' ? 1 : 0 });
    if (a === 'warmer' || a === 'cooler') {
      if (st.TemUn) return send(mac, { SetTem: st.SetTem + (a === 'warmer' ? 1 : -1) });
      return setTemp(mac, (st.SetTem || 22) + (a === 'warmer' ? 1 : -1));
    }
    if (a === 'mode') { const m = v === 'next' ? ((st.Mod || 0) + 1) % 5 : MODE_IDS.indexOf(v); if (m >= 0) return send(mac, { Pow: 1, Mod: m }); }
    if (a === 'fan') { const f = v === 'next' ? ((st.WdSpd || 0) + 1) % 6 : FANS.indexOf(v); if (f >= 0) return send(mac, { WdSpd: f, Quiet: 0, Tur: 0 }); }
    if (a === 'quiet') return send(mac, { Quiet: st.Quiet ? 0 : 2, Tur: 0 });
    if (a === 'turbo') return send(mac, { Tur: st.Tur ? 0 : 1, Quiet: 0 });
    if (a === 'swing') return send(mac, { SwUpDn: st.SwUpDn === 1 ? 0 : 1 });
    if (a === 'sleep') return send(mac, { SwhSlp: st.SwhSlp ? 0 : 1, SlpMod: st.SwhSlp ? 0 : 1 });
    if (a === 'light') return send(mac, { Lig: st.Lig ? 0 : 1 });
    throw new Error(tr('Nieznane polecenie ') + what);
  },
  level(mac, id, v) { return id === 'temp' ? setTemp(mac, v) : send(mac, { WdSpd: Math.round(v / 20), Quiet: 0, Tur: 0 }); }
};
