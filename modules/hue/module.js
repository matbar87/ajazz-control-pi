let ip = String(settings.ip || '').trim() || store.get('ip') || '', key = store.get('key') || '', proto = 'https';
let lights = null, groups = {}, scenes = {}, sensors = {}, fails = 0;
const hold = {}, pct = b => Math.max(1, Math.round(b / 2.54));

async function raw(method, path, body) {
  const go = () => http({ method, url: `${proto}://${ip}/api${path}`, body: body ? JSON.stringify(body) : '', timeout: 5000 });
  let r;
  try { r = await go(); } catch (e) { proto = proto === 'https' ? 'http' : 'https'; r = await go(); } // pierwszy, okrągły mostek zna tylko http
  const j = JSON.parse(r.body), err = Array.isArray(j) && j.map(x => x.error).find(Boolean);
  if (err) throw Object.assign(new Error(err.type === 1 ? tr('Mostek nie zna tego panelu. Połącz go ponownie') : err.type === 101 ? tr('Najpierw naciśnij okrągły przycisk na mostku') : err.type === 201 ? tr('Lampa jest wyłączona') : tr('Mostek odmówił: ') + err.description), { type: err.type });
  return j;
}
const call = (method, path, body) => raw(method, `/${key}${path}`, body);

let n = 0;
async function poll() {
  if (!ip) return status(tr('Szukam mostka Hue'), false);
  if (!key) return status(tr('Naciśnij przycisk na mostku, a potem „Połącz z mostkiem”'), false);
  try {
    const slow = n++ % 30 === 0;
    const [l, g] = await Promise.all([call('GET', '/lights'), call('GET', '/groups')]);
    if (slow) { scenes = await call('GET', '/scenes'); sensors = await call('GET', '/sensors'); }
    const keep = (now, old, t) => { for (const id in now) if (hold[t + id] > Date.now() && old && old[id]) now[id] = old[id]; return now; };
    lights = keep(l, lights, 'l.'); groups = keep(g, groups, 'g.');
    fails = 0; publish();
    status(tr`Połączono, lampy: ${Object.keys(lights).length}`);
  } catch (e) { status(String(e.message || e), false); if (++fails === 3) publish(); }
}
const rooms = () => Object.keys(groups).filter(id => /^(Room|Zone)$/.test(groups[id].type) && groups[id].lights.length);
function publish() {
  if (!lights) return;
  const out = [], gone = fails >= 3, inRoom = {};
  const lamp = (id, x, on, a, more) => {
    const v = a.bri ? pct(a.bri) : 0, levels = [];
    if (a.bri !== undefined) levels.push({ id: 'brightness', label: tr('Jasność'), value: on ? v : 0 });
    if (a.ct) levels.push({ id: 'warmth', label: tr('Ciepło światła'), value: Math.max(0, Math.min(100, Math.round((a.ct - 153) / 3.47))) });
    out.push(Object.assign({ id, name: x.name, icon: 'lamp', link: tr('Lokalnie'), state: gone || a.reachable === false ? 'offline' : on ? 'on' : 'off', big: v ? v + '%' : '', status: gone ? tr('Brak odpowiedzi') : a.reachable === false ? tr('Bez zasilania') : on ? tr`Świeci${v ? ` ${v}%` : ''}` : tr('Zgaszone'),
      actions: [{ id: 'toggle', label: tr('Przełącz') }, { id: 'on', label: tr('Włącz') }, { id: 'off', label: tr('Wyłącz') }], levels }, more));
  };
  for (const id of rooms()) {
    const g = groups[id];
    g.lights.forEach(l => inRoom[l] = true);
    lamp('g.' + id, g, g.state.any_on, g.action, { kind: 'light', detail: g.type === 'Room' ? tr('pokój Hue') : tr('strefa Hue') });
  }
  // „Zgaś światła” wysyła polecenie do „light”. Lampy z pokoi gasi już ich pokój, a mostek nie lubi wielu poleceń naraz.
  for (const id in lights) lamp('l.' + id, lights[id], lights[id].state.on, lights[id].state, { kind: inRoom[id] ? 'switch' : 'light', detail: tr('lampa Hue') });
  for (const id in scenes) {
    const s = scenes[id], g = groups[s.group];
    if (s.type === 'GroupScene' && g) out.push({ id: 's.' + id, name: `${s.name}, ${g.name}`, label: s.name, kind: 'button', icon: 'scene', detail: tr('scena Hue'), link: tr('Lokalnie'), state: gone ? 'offline' : 'info', status: tr('Scena'), actions: [{ id: 'run', label: tr('Włącz scenę') }] });
  }
  for (const id in sensors) {
    const s = sensors[id];
    if (s.type !== 'ZLLTemperature' || s.state.temperature == null) continue;
    const t = num(Math.round(s.state.temperature / 10) / 10).replace('-', '−') + '°';
    out.push({ id: 't.' + id, name: s.name, kind: 'value', icon: 'thermometer', detail: tr('temperatura'), link: tr('Lokalnie'), state: gone || s.config.reachable === false ? 'offline' : 'info', big: t, status: t });
  }
  entities.set(out);
}
async function set(id, body) {
  const [t, num] = id.split('.'), x = (t === 'g' ? groups : lights || {})[num];
  if (!x) throw new Error(tr('Lampa jest niedostępna'));
  await call('PUT', t === 'g' ? `/groups/${num}/action` : `/lights/${num}/state`, body);
  hold[id] = Date.now() + 2500;
  const a = t === 'g' ? x.action : x.state;
  Object.assign(a, body);
  if (t === 'g' && body.on !== undefined) x.state.any_on = body.on;
  publish();
}

module.exports = {
  async start() {
    net.mdns('_hue._tcp', s => { if (!settings.ip && s.ip !== ip && (!key || fails > 2 || !ip)) { ip = s.ip; proto = 'https'; store.set('ip', ip); poll(); } });
    for (;;) { await poll(); await sleep(fails > 2 ? 10000 : 2000); }
  },
  async setup() {
    if (!ip) throw new Error(tr('Nie widzę mostka w sieci. Wpisz jego adres IP'));
    key = (await raw('POST', '', { devicetype: 'ajazz#panel' }))[0].success.username;
    store.set('key', key); store.set('ip', ip); n = 0;
    await poll();
    return { message: tr('Połączono z mostkiem Hue') };
  },
  async action(id, what) {
    if (id.startsWith('s.')) {
      const s = scenes[id.slice(2)];
      if (!s) throw new Error(tr('Nie ma już tej sceny'));
      await call('PUT', `/groups/${s.group}/action`, { scene: id.slice(2) });
      return void setTimeout(poll, 800);
    }
    const [t, num] = id.split('.'), x = (t === 'g' ? groups : lights || {})[num] || { state: {} };
    await set(id, { on: what === 'toggle' ? !(t === 'g' ? x.state.any_on : x.state.on) : what === 'on' });
  },
  level: (id, what, v) => set(id, what === 'warmth' ? { on: true, ct: Math.round(153 + v * 3.47) } : v > 0 ? { on: true, bri: Math.max(1, Math.round(v * 2.54)) } : { on: false })
};
