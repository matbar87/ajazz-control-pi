// Tryb LAN i DIY urządzeń eWeLink. Stany ogłaszają same przez mDNS (_ewelink._tcp).
const saved = store.get('devices') || {}; // id → {name, key}
const devs = {};                          // id → {ip, port, encrypted, multi, sw: {0: true}, why, seen}
const aesKey = k => crypto.md5(k);

function onService(s) {
  const t = s.txt, id = t.id || (/^eWeLink_(\w+)\./i.exec(s.name) || [])[1];
  if (!id) return;
  const d = devs[id] = devs[id] || { sw: {} };
  d.last = s;
  d.ip = s.ip; d.port = s.port || 8081; d.seen = Date.now(); d.encrypted = !!t.encrypt && t.encrypt !== 'false'; d.type = t.type;
  let raw = (t.data1 || '') + (t.data2 || '') + (t.data3 || '') + (t.data4 || '');
  d.why = '';
  try {
    if (d.encrypted) {
      const k = (saved[id] || {}).key;
      if (!k) { d.why = 'Czeka na klucz'; return publish(); }
      raw = bytes.text(crypto.cbcDecrypt(aesKey(k), bytes.fromB64(t.iv), bytes.fromB64(raw)));
    }
    const j = JSON.parse(raw);
    if (Array.isArray(j.switches)) { d.multi = true; d.sw = {}; for (const x of j.switches) d.sw[x.outlet] = x.switch === 'on'; }
    else if (j.switch) d.sw = { 0: j.switch === 'on' };
  } catch (e) { d.why = 'Klucz jest nieprawidłowy'; }
  publish();
}

function publish() {
  const out = [];
  let ok = 0;
  for (const id in devs) {
    const d = devs[id], base = (saved[id] || {}).name || 'Sonoff ' + id.slice(-4);
    const outlets = Object.keys(d.sw), online = !d.why && Date.now() - d.seen < 300000 && outlets.length > 0;
    if (online) ok++;
    for (const o of outlets.length ? outlets : ['0']) {
      const on = !!d.sw[o];
      out.push({
        id: o === '0' ? id : id + '.' + o, name: outlets.length > 1 ? base + ' ' + (+o + 1) : base, kind: 'switch', detail: 'gniazdko',
        icon: d.why === 'Czeka na klucz' ? 'key' : 'plug', link: online ? 'Lokalnie' : 'Brak połączenia',
        state: online ? on ? 'on' : 'off' : 'offline', status: online ? on ? 'Włączone' : 'Wyłączone' : d.why || 'Brak odpowiedzi',
        actions: [{ id: 'toggle', label: 'Przełącz' }, { id: 'on', label: 'Włącz' }, { id: 'off', label: 'Wyłącz' }]
      });
    }
  }
  entities.set(out);
  const n = Object.keys(devs).length;
  status(n ? `Połączone urządzenia: ${ok} z ${n}` : 'Nie widzę urządzeń Sonoff w sieci', n > 0 && ok === n);
}

module.exports = {
  start() { publish(); net.mdns('_ewelink._tcp', onService); setInterval(publish, 60000); },
  async action(eid, what) {
    const [id, o] = [eid.split('.')[0], +(eid.split('.')[1] || 0)], d = devs[id];
    if (!d) throw new Error('Urządzenie jest niedostępne');
    if (d.why) throw new Error(d.why);
    const on = what === 'toggle' ? !d.sw[o] : what === 'on';
    const data = d.multi ? { switches: [{ switch: on ? 'on' : 'off', outlet: o }] } : { switch: on ? 'on' : 'off' };
    const msg = { sequence: String(Date.now()), deviceid: id, selfApikey: '123', data };
    if (d.encrypted) {
      const iv = crypto.random(16);
      Object.assign(msg, { encrypt: true, iv: bytes.b64(iv), data: bytes.b64(crypto.cbcEncrypt(aesKey(saved[id].key), iv, JSON.stringify(data))) });
    }
    const r = await http({ method: 'POST', url: `http://${d.ip}:${d.port}/zeroconf/${d.multi ? 'switches' : 'switch'}`, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(msg), timeout: 5000 });
    const j = JSON.parse(r.body || '{}');
    if (r.status !== 200 || j.error) throw new Error('Urządzenie odmówiło, błąd ' + (j.error || r.status));
    d.sw[o] = on; d.seen = Date.now(); publish();
  },
  setup(step, input) {
    const id = String(input.id || '').trim(), key = String(input.key || '').trim();
    if (!/^[0-9a-f]{10}$/i.test(id)) throw new Error('ID urządzenia ma 10 znaków');
    saved[id] = { name: String(input.name || '').trim() || (saved[id] || {}).name || 'Sonoff ' + id.slice(-4), key: key || (saved[id] || {}).key };
    store.set('devices', saved);
    if (!devs[id]) return { message: 'Zapisano. Czekam, aż urządzenie odezwie się w sieci.' };
    onService(devs[id].last);
    if (devs[id].why) throw new Error(devs[id].why);
    return { message: 'Zapisano. Urządzenie działa.' };
  }
};
