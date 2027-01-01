const devs = {}; // ip → {ip, id, info, state, presets, ok}
const pct = b => Math.max(1, Math.round(b / 2.55));
async function call(ip, path, body) {
  const r = await http({ method: body ? 'POST' : 'GET', url: `http://${ip}${path}`, headers: { 'Content-Type': 'application/json' }, body: body ? JSON.stringify(body) : '', timeout: 4000 });
  if (r.status !== 200) throw new Error(tr('Taśma odpowiedziała błędem ') + r.status);
  return JSON.parse(r.body);
}
async function read(d) {
  const j = await call(d.ip, '/json/si');
  if (!j.info || !j.state) throw new Error(tr('To nie jest WLED'));
  const pmt = (j.info.fs || {}).pmt;
  if (!d.presets || pmt !== d.pmt) { // lista zmienia się rzadko, a jest duża
    const p = await call(d.ip, '/presets.json');
    d.presets = Object.keys(p).filter(k => +k > 0 && p[k].n).map(k => ({ id: +k, name: p[k].n })); d.pmt = pmt;
  }
  d.id = j.info.mac || d.ip; d.info = j.info;
  if (!(d.hold > Date.now())) d.state = j.state;
  d.ok = true; d.fails = 0;
}
async function set(d, body) {
  d.hold = Date.now() + 1500;
  const r = await call(d.ip, '/json/state', Object.assign({ v: true }, body));
  d.state = r.state || (r.bri !== undefined ? r : Object.assign({}, d.state, body));
  publish();
}
function publish() {
  const list = Object.values(devs).filter(d => d.id);
  entities.set(list.map(d => {
    const s = d.state, p = d.presets.find(x => x.id === s.ps), v = pct(s.bri);
    return {
      id: d.id, name: d.info.name || 'WLED', kind: 'light', icon: 'strip', detail: tr('taśma LED'), link: d.ok ? tr('Lokalnie') : tr('Brak połączenia'), state: !d.ok ? 'offline' : s.on ? 'on' : 'off', big: v + '%',
      status: !d.ok ? tr('Brak odpowiedzi') : s.on ? tr`Świeci ${v}%${p ? ', ' + p.name : ''}` : tr('Zgaszona'),
      actions: [{ id: 'toggle', label: tr('Przełącz') }, { id: 'on', label: tr('Włącz') }, { id: 'off', label: tr('Wyłącz') }].concat(d.presets.length ? [{ id: 'next', label: tr('Następny preset') }, { id: 'prev', label: tr('Poprzedni preset') }] : [], d.presets.map(x => ({ id: 'preset:' + x.id, label: 'Preset: ' + x.name }))),
      levels: [{ id: 'brightness', label: tr('Jasność'), value: s.on ? v : 0 }]
    };
  }));
  status(list.length ? tr`Połączone taśmy: ${list.filter(d => d.ok).length} z ${list.length}` : tr('Nie widzę taśm w sieci'), list.some(d => d.ok));
}
function add(ip) {
  if (!/^\d+\.\d+\.\d+\.\d+$/.test(ip) || devs[ip]) return;
  const d = devs[ip] = { ip, fails: 0 };
  (async () => {
    while (devs[ip] === d) {
      try {
        await read(d);
        for (const o of Object.values(devs)) if (o !== d && o.id === d.id) delete devs[o.ip];
      } catch (e) { if (++d.fails > 2) d.ok = false; }
      publish();
      await sleep(d.ok ? 3000 : Math.min(60, 5 * d.fails) * 1000);
    }
  })();
}
const find = id => { const d = Object.values(devs).find(x => x.id === id && x.ok); if (!d) throw new Error(tr('Taśma jest niedostępna')); return d; };

module.exports = {
  start() {
    status(tr('Szukam taśm'), 'busy');
    String(settings.ips || '').split(/[\s,;]+/).filter(Boolean).forEach(add);
    net.mdns('_wled._tcp', s => add(s.ip));
    setTimeout(publish, 5000);
  },
  async action(id, what) {
    const d = find(id);
    if (what === 'toggle') return set(d, { on: !d.state.on });
    if (what === 'on' || what === 'off') return set(d, { on: what === 'on' });
    let n = +what.split(':')[1];
    if (what === 'next' || what === 'prev') {
      const c = d.presets.length, at = d.presets.findIndex(x => x.id === (d.want || d.state.ps));
      if (!c) throw new Error(tr('Ta taśma nie ma presetów'));
      n = d.presets[what === 'next' ? (at + 1) % c : (Math.max(at, 0) + c - 1) % c].id;
    }
    d.want = n; setTimeout(() => { if (d.want === n) d.want = 0; }, 3000);
    await set(d, { on: true, ps: n });
    setTimeout(() => { d.hold = 0; read(d).then(publish, () => {}); }, 600); // jasność z presetu przychodzi z opóźnieniem
  },
  level: (id, what, v) => set(find(id), v > 0 ? { on: true, bri: Math.max(1, Math.round(v * 2.55)) } : { on: false })
};
