// Trzy rodzaje urządzeń: Shelly pierwszej generacji, nowsze Shelly (RPC) i Tasmota. Wszystkie mówią po HTTP.
const user = settings.user || 'admin', pass = settings.password || '';
const devs = {}; // ip → {ip, id, type, name, parts, ok, fails}
const round = n => Math.round(n * 10) / 10, comma = n => num(round(n)).replace('-', '−');
const params = o => Object.keys(o).map(k => `${k}=${encodeURIComponent(o[k])}`).join('&');

async function get(ip, path, timeout) {
  const url = `http://${ip}${path}`, o = { url, timeout: timeout || 4000 };
  let r = await http(o);
  if (r.status === 401 && pass) {
    const w = r.headers['www-authenticate'] || '';
    o.headers = { Authorization: /^digest/i.test(w) ? digest(w, path) : 'Basic ' + bytes.b64(bytes.from(`${user}:${pass}`)) };
    r = await http(o);
  }
  if (r.status === 401) throw new Error(pass ? tr('Hasło jest nieprawidłowe') : tr('Urządzenie wymaga hasła'));
  if (r.status !== 200) throw new Error(tr('Urządzenie odpowiedziało błędem ') + r.status);
  return JSON.parse(r.body);
}
function digest(w, uri) {
  const v = k => (new RegExp(`${k}="?([^",]+)`, 'i').exec(w) || [])[1] || '', h = s => bytes.hex(crypto.sha256(bytes.from(s)));
  const cnonce = bytes.hex(crypto.random(8)), a = h(`admin:${v('realm')}:${pass}`), b = h('GET:' + uri);
  return `Digest username="admin", realm="${v('realm')}", nonce="${v('nonce')}", uri="${uri}", algorithm=SHA-256, qop=auth, nc=00000001, cnonce="${cnonce}", response="${h(`${a}:${v('nonce')}:00000001:${cnonce}:auth:${b}`)}"`;
}
const tasmota = (ip, cmd, timeout) => get(ip, '/cm?' + params(Object.assign(pass ? { user, password: pass } : {}, { cmnd: cmd })), timeout);

async function identify(ip) {
  let s = null;
  try { s = await get(ip, '/shelly'); } catch (e) { if (/brak odpowiedzi|odrzuciło|hasł|no response|refused|password/i.test(e.message)) throw e; }
  if (s && s.mac && s.gen) return { type: 'rpc', id: s.mac, name: s.name || s.id };
  if (s && s.mac && s.type) return { type: 'gen1', id: s.mac, name: '' };
  const t = await tasmota(ip, 'Status 0');
  if (t && t.WARNING) throw new Error(tr('Hasło jest nieprawidłowe'));
  if (!t || !t.StatusNET) throw new Error(tr('To nie jest Shelly ani Tasmota'));
  return { type: 'tasmota', id: t.StatusNET.Mac.replace(/:/g, ''), name: (t.Status || {}).DeviceName || '' };
}

// Część urządzenia: {ch, kind: switch|light|cover|value, name, on, level, pos, power, big, text, icon}
const READ = {
  async gen1(d) {
    if (!d.conf || d.n % 100 === 0) d.conf = await get(d.ip, '/settings');
    const c = d.conf, s = await get(d.ip, '/status'), out = [], meters = s.meters || s.emeters || [], name = c.name || d.id;
    const many = (s.rollers || s.lights || s.relays || []).length > 1, nm = (x, i) => (x && x.name) || (many ? `${name} ${i + 1}` : name);
    if (c.mode === 'roller' && s.rollers) s.rollers.forEach((r, i) => out.push({ ch: 'r' + i, kind: 'cover', name: nm((c.rollers || [])[i], i), pos: r.positioning ? r.current_pos : undefined, moving: r.state !== 'stop' }));
    else (s.relays || []).forEach((r, i) => out.push({ ch: 's' + i, kind: 'switch', name: nm((c.relays || [])[i], i), on: r.ison, power: (meters[i] || {}).power }));
    (s.lights || []).forEach((l, i) => out.push({ ch: 'l' + i, kind: 'light', name: nm((c.lights || [])[i], i), on: l.ison, level: l.mode === 'color' ? l.gain : l.brightness, power: (meters[i] || {}).power, gain: l.mode === 'color', path: c.mode === 'color' || c.mode === 'white' ? c.mode : 'light' }));
    const t = s.ext_temperature || {};
    Object.keys(t).forEach(k => out.push({ ch: 't' + k, kind: 'value', name: name + tr(': temperatura'), icon: 'thermometer', big: comma(t[k].tC) + '°' }));
    return out;
  },
  async rpc(d) {
    if (!d.conf || d.n % 100 === 0) d.conf = await get(d.ip, '/rpc/Shelly.GetConfig');
    const s = await get(d.ip, '/rpc/Shelly.GetStatus'), out = [], c = d.conf, name = ((c.sys || {}).device || {}).name || d.name;
    const keys = Object.keys(s), many = keys.filter(k => /^(switch|light|cover|rgb|rgbw|cct|rgbcct):/.test(k)).length > 1;
    for (const k of keys) {
      const [t, i] = k.split(':'), x = s[k];
      if (i === undefined || !x) continue;
      const nm = (c[k] || {}).name || (many ? `${name} ${+i + 1}` : name);
      if (t === 'switch') out.push({ ch: k, kind: 'switch', name: nm, on: x.output, power: x.apower });
      else if (t === 'cover') out.push({ ch: k, kind: 'cover', name: nm, pos: x.pos_control ? x.current_pos : undefined, moving: /ing$/.test(x.state) });
      else if (/^(light|rgb|rgbw|cct|rgbcct)$/.test(t)) out.push({ ch: k, kind: 'light', name: nm, on: x.output, level: x.brightness, power: x.apower });
      else if (t === 'temperature' && x.tC != null) out.push({ ch: k, kind: 'value', name: (c[k] || {}).name || name + tr(': temperatura'), icon: 'thermometer', big: comma(x.tC) + '°' });
      else if (t === 'humidity' && x.rh != null) out.push({ ch: k, kind: 'value', name: (c[k] || {}).name || name + tr(': wilgotność'), icon: 'drop', big: Math.round(x.rh) + '%' });
      else if (t === 'pm1' || t === 'em' || t === 'em1') { const w = x.apower !== undefined ? x.apower : x.total_act_power !== undefined ? x.total_act_power : x.act_power; if (w != null) out.push({ ch: k, kind: 'value', name: (c[k] || {}).name || name + tr(': pobór mocy'), icon: 'plug', big: Math.round(w) + ' W' }); }
    }
    return out;
  },
  async tasmota(d) {
    if (!d.conf || d.n % 100 === 0) d.conf = (await tasmota(d.ip, 'Status 0')).Status;
    const s = await tasmota(d.ip, 'Status 11'), sts = s.StatusSTS || {}, sns = (await tasmota(d.ip, 'Status 10')).StatusSNS || {}, out = [];
    const keys = Object.keys(sts).filter(k => /^POWER\d*$/.test(k)), names = d.conf.FriendlyName || [], name = d.conf.DeviceName || names[0] || d.id;
    keys.forEach((k, i) => {
      const light = sts.Dimmer !== undefined && i === keys.length - 1;
      out.push({ ch: k, kind: light ? 'light' : 'switch', name: keys.length > 1 ? names[i] || `${name} ${i + 1}` : name, on: sts[k] === 'ON', level: light ? sts.Dimmer : undefined, power: keys.length === 1 && sns.ENERGY ? [].concat(sns.ENERGY.Power).reduce((a, b) => a + b, 0) : undefined });
    });
    for (const k in sns) if (sns[k] && typeof sns[k] === 'object') {
      if (typeof sns[k].Temperature === 'number' && k !== 'ESP32') out.push({ ch: k + '.t', kind: 'value', name: name + tr(': temperatura'), icon: 'thermometer', big: comma(sns[k].Temperature) + '°' });
      if (typeof sns[k].Humidity === 'number') out.push({ ch: k + '.h', kind: 'value', name: name + tr(': wilgotność'), icon: 'drop', big: Math.round(sns[k].Humidity) + '%' });
    }
    return out;
  }
};
const RPC = { switch: 'Switch', light: 'Light', rgb: 'RGB', rgbw: 'RGBW', cct: 'CCT', rgbcct: 'RGBCCT', cover: 'Cover' };
const SEND = {
  gen1(d, p, what, v) {
    const i = p.ch.slice(1);
    if (p.kind === 'cover') return get(d.ip, `/roller/${i}?go=` + (what === 'pos' ? `to_pos&roller_pos=${v}` : what));
    const path = p.kind === 'light' ? `/${p.path}/${i}` : `/relay/${i}`;
    return get(d.ip, `${path}?turn=${what === 'off' ? 'off' : 'on'}` + (what === 'level' ? `&${p.gain ? 'gain' : 'brightness'}=${v}` : ''));
  },
  rpc(d, p, what, v) {
    const [t, id] = p.ch.split(':'), m = '/rpc/' + RPC[t];
    if (t === 'cover') return get(d.ip, m + (what === 'pos' ? `.GoToPosition?id=${id}&pos=${v}` : `.${what[0].toUpperCase() + what.slice(1)}?id=${id}`));
    return get(d.ip, `${m}.Set?id=${id}&on=${what !== 'off'}` + (what === 'level' ? '&brightness=' + v : ''));
  },
  tasmota: (d, p, what, v) => tasmota(d.ip, what === 'level' ? 'Dimmer ' + v : `${p.ch} ${what.toUpperCase()}`)
};

let timer = null;
const publish = () => { if (!timer) timer = setTimeout(() => { timer = null; publishNow(); }, 50); };
function publishNow() {
  const out = [], seen = {}, all = Object.values(devs).filter(d => d.id);
  for (const d of all) for (const p of d.parts || []) {
    const id = d.id + '.' + p.ch, gone = !d.ok, on = p.kind === 'cover' ? !(p.pos === 0) : p.on;
    if (seen[id]) continue;
    seen[id] = true;
    const w = p.power > 0 && p.on ? `, ${Math.round(p.power)} W` : '';
    const e = { id, name: p.name, icon: p.icon || { light: 'lamp', cover: 'gate' }[p.kind] || 'plug', link: gone ? tr('Brak połączenia') : tr('Lokalnie'), kind: p.kind === 'cover' ? 'switch' : p.kind, detail: { switch: tr('gniazdko lub przekaźnik'), light: tr('lampa'), cover: tr('roleta'), value: tr('czujnik') }[p.kind], levels: [],
      state: gone ? 'offline' : p.kind === 'value' ? 'info' : on ? 'on' : 'off' };
    if (p.kind === 'value') {
      e.big = p.big; e.status = gone ? d.why : p.big;
      const other = p.ch.replace(/^(temperature|humidity):|\.[th]$/, x => ({ 'temperature:': 'humidity:', 'humidity:': 'temperature:', '.t': '.h', '.h': '.t' })[x]); // drugi odczyt tego samego czujnika
      if (other !== p.ch && d.parts.some(x => x.ch === other)) e.swap = d.id + '.' + other;
    }
    else if (p.kind === 'cover') {
      e.status = gone ? d.why : p.moving ? tr('W ruchu') : p.pos === undefined ? tr('Zatrzymana') : p.pos === 0 ? tr('Zamknięta') : p.pos === 100 ? tr('Otwarta') : tr`Otwarta na ${p.pos}%`;
      e.actions = [{ id: 'toggle', label: tr('Otwórz, zatrzymaj lub zamknij') }, { id: 'open', label: tr('Otwórz') }, { id: 'close', label: tr('Zamknij') }, { id: 'stop', label: tr('Zatrzymaj') }];
      if (p.pos !== undefined) e.levels.push({ id: 'position', label: tr('Otwarcie'), value: Math.max(0, p.pos) });
    } else {
      e.status = gone ? d.why : p.on ? `${p.kind === 'light' ? tr('Świeci') : tr('Włączone')}${p.level !== undefined ? ` ${p.level}%` : ''}${w}` : tr('Wyłączone');
      e.actions = [{ id: 'toggle', label: tr('Przełącz') }, { id: 'on', label: tr('Włącz') }, { id: 'off', label: tr('Wyłącz') }];
      if (p.level !== undefined) { e.big = p.level + '%'; e.levels.push({ id: 'brightness', label: tr('Jasność'), value: p.on ? p.level : 0 }); }
    }
    out.push(e);
  }
  entities.set(out);
  const ok = all.filter(d => d.ok).length, bad = Object.values(devs).find(d => !d.ok && d.why && /hasł|password/i.test(d.why));
  status(bad ? `${bad.ip}: ${bad.why}` : all.length ? tr`Połączone urządzenia: ${ok} z ${all.length}` : tr('Nie widzę urządzeń. Użyj przycisku „Szukaj w sieci”'), !bad && ok > 0);
}

async function read(d) {
  const parts = await READ[d.type](d);
  d.n++;
  // Krótko po poleceniu urządzenie może jeszcze podać stary stan.
  d.parts = parts.map(p => (d.hold > Date.now() && (d.parts || []).find(x => x.ch === p.ch)) || p);
}
function add(ip) {
  if (!/^\d+\.\d+\.\d+\.\d+$/.test(ip) || devs[ip]) return;
  const d = devs[ip] = { ip, n: 0, fails: 0, why: tr('Łączę') };
  (async () => {
    while (devs[ip] === d) {
      try {
        if (!d.id) {
          Object.assign(d, await identify(ip));
          for (const o of Object.values(devs)) if (o !== d && o.id === d.id) { if (o.ok) { delete devs[ip]; return; } delete devs[o.ip]; } // router przydzielił nowy adres
        }
        await read(d);
        d.ok = true; d.fails = 0;
      } catch (e) {
        d.why = String(e.message || e);
        if (++d.fails > 2 || !d.id) { d.ok = false; d.conf = null; }
      }
      publish();
      await sleep(d.ok ? 3000 : Math.min(60, 5 * d.fails) * 1000);
    }
  })();
}

module.exports = {
  start() {
    status(tr('Szukam urządzeń'), 'busy');
    String(settings.ips || '').split(/[\s,;]+/).filter(Boolean).forEach(add);
    (store.get('found') || []).forEach(add);
    net.mdns('_shelly._tcp', s => add(s.ip));
    net.mdns('_http._tcp', s => { if (/^shelly/i.test(s.name)) add(s.ip); });
    setTimeout(publish, 5000);
  },
  async setup() {
    const ips = await net.scan(80), hits = [];
    await Promise.all(ips.map(async ip => {
      try {
        const s = await http({ url: `http://${ip}/shelly`, timeout: 3000 });
        if (/^\s*\{/.test(s.body) && JSON.parse(s.body).mac) return void hits.push(ip);
      } catch (e) { /* sprawdzamy jeszcze Tasmotę */ }
      try {
        const t = await http({ url: `http://${ip}/cm?cmnd=Status`, timeout: 3000 });
        if (/"Status"|"WARNING"/.test(t.body)) hits.push(ip);
      } catch (e) { /* inne urządzenie */ }
    }));
    store.set('found', [...new Set((store.get('found') || []).concat(hits))]);
    hits.forEach(add);
    return { message: hits.length ? tr`Znalezione urządzenia: ${hits.length}` : tr('Nie znalazłem żadnego urządzenia Shelly ani Tasmota') };
  },
  async action(id, what) {
    const [d, p] = find(id);
    if (p.kind === 'cover' && what === 'toggle') what = p.moving ? 'stop' : p.pos === undefined ? ((d.last || {})[p.ch] === 'open' ? 'close' : 'open') : p.pos > 0 ? 'close' : 'open';
    else if (what === 'toggle') what = p.on ? 'off' : 'on';
    await SEND[d.type](d, p, what);
    if (p.kind === 'cover') d.last = Object.assign({}, d.last, { [p.ch]: what }); // części powstają od nowa przy każdym odczycie
    if (p.kind !== 'cover') { p.on = what === 'on'; d.hold = Date.now() + 800; }
    publish(); setTimeout(() => read(d).then(publish, () => {}), 1000);
  },
  async level(id, what, v) {
    const [d, p] = find(id);
    v = Math.round(v);
    if (what === 'position') { await SEND[d.type](d, p, 'pos', v); return; }
    await SEND[d.type](d, p, v > 0 ? 'level' : 'off', v);
    p.on = v > 0; if (v > 0) p.level = v; d.hold = Date.now() + 1500;
    publish();
  }
};
function find(id) {
  for (const d of Object.values(devs)) if (d.id && id.startsWith(d.id + '.')) {
    const p = (d.parts || []).find(x => d.id + '.' + x.ch === id);
    if (p && d.ok) return [d, p];
  }
  throw new Error(tr('Urządzenie jest niedostępne'));
}
