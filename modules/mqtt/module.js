// Klient MQTT 3.1.1 z potwierdzeniem QoS 0; na nim opis urządzeń z Zigbee2MQTT.
const [, host, port] = /^\s*(?:mqtts?:\/\/)?([\d.]*)(?::(\d+))?\s*$/.exec(settings.host || '') || [null, '', ''];
const base = String(settings.base || '').trim().replace(/\/+$/, '');
const own = String(settings.own || '').split('\n').map(l => l.split('|').map(x => x.trim())).filter(l => l[0] && l[1]).map(l => {
  const [topic, ...field] = l[1].split('#');
  return { name: l[0], topic, field: field.join('#'), cmd: l[2] || '', on: l[3] || 'ON', off: l[4] || 'OFF', value: undefined };
});
let conn = null, devices = [], groups = [], z2m = '', online = false;
const states = {}, avail = {}, subs = new Set();

// ---- protokół ----
const str = s => { const b = bytes.from(s); return bytes.concat([b.length >> 8, b.length & 255], b); };
function packet(type, ...parts) {
  const b = bytes.concat(...parts), len = [];
  let n = b.length;
  do { len.push(n > 127 ? n & 127 | 128 : n); n >>= 7; } while (n);
  return bytes.concat([type], len, b);
}
let pid = 1;
function subscribe(topics) {
  const fresh = topics.filter(t => t && !subs.has(t));
  fresh.forEach(t => subs.add(t));
  for (let i = 0; i < fresh.length; i += 50) { pid = pid % 65000 + 1; conn.write(packet(0x82, [pid >> 8, pid & 255], ...fresh.slice(i, i + 50).map(t => bytes.concat(str(t), [0])))); }
}
function publishTo(topic, text) {
  if (!online) throw new Error(tr('Brak połączenia z serwerem MQTT'));
  conn.write(packet(0x30, str(topic), bytes.from(text)));
}
async function session() {
  const c = conn = await net.tcp({ host, port: +port || (settings.tls ? 8883 : 1883), tls: !!settings.tls });
  let buf = new Uint8Array(0), last = Date.now(), done;
  const gone = new Promise(r => done = r);
  const hello = new Promise((ok, no) => {
    c.onClose = () => { no(new Error(tr('Serwer MQTT zerwał połączenie'))); done('gone'); };
    c.onData = d => {
      buf = buf.length ? bytes.concat(buf, d) : d; last = Date.now();
      while (buf.length >= 2) {
        let n = 0, i = 1, shift = 0;
        do { if (i >= buf.length) return; n |= (buf[i] & 127) << shift; shift += 7; } while (buf[i++] & 128 && i < 5);
        if (n > 8388608) return c.close();
        if (buf.length < i + n) return;
        const type = buf[0], body = buf.slice(i, i + n);
        buf = buf.slice(i + n);
        if (type >> 4 === 2) { if (body[1] === 0) ok(); else { no(new Error([4, 5].includes(body[1]) ? tr('Zła nazwa użytkownika albo hasło MQTT') : tr('Serwer MQTT odmówił połączenia, kod ') + body[1])); c.close(); } }
        if (type >> 4 === 3) {
          const t = body[0] << 8 | body[1], skip = type & 6 ? 2 : 0;
          got(bytes.text(body.slice(2, 2 + t)), bytes.text(body.slice(2 + t + skip)));
        }
      }
    };
  });
  try {
    const flags = 2 | (settings.user ? 128 : 0) | (settings.user && settings.password ? 64 : 0);
    c.write(packet(0x10, str('MQTT'), [4, flags, 0, 60], str('ajazz-' + bytes.hex(crypto.random(5))), settings.user ? str(settings.user) : [], settings.user && settings.password ? str(settings.password) : []));
    if (await Promise.race([hello, sleep(8000).then(() => 'late')]) === 'late') throw new Error(tr('Serwer MQTT nie odpowiada'));
    online = true; subs.clear();
    subscribe(own.map(o => o.topic).concat(base ? [`${base}/bridge/devices`, `${base}/bridge/groups`, `${base}/bridge/state`] : []));
    watch(); show();
    for (;;) {
      if (await Promise.race([gone, sleep(20000)]) === 'gone') return;
      if (Date.now() - last > 70000) throw new Error(tr('Serwer MQTT przestał odpowiadać'));
      c.write([0xC0, 0]);
    }
  } finally { online = false; c.close(); }
}
const json = s => { try { return JSON.parse(s); } catch (e) { return null; } };

function got(topic, text) {
  for (const o of own) if (o.topic === topic) {
    let v = text;
    if (o.field) { v = json(text); for (const k of o.field.split('.')) v = v == null ? v : v[k]; }
    o.value = v == null ? undefined : String(v);
  }
  if (base && topic.startsWith(base + '/')) {
    const t = topic.slice(base.length + 1);
    if (t === 'bridge/state') { const j = json(text); z2m = (j && j.state) || text; }
    else if (t === 'bridge/devices') { devices = (json(text) || []).filter(d => d.definition && d.type !== 'Coordinator' && !d.disabled).map(describe); watch(true); }
    else if (t === 'bridge/groups') { groups = json(text) || []; watch(true); }
    else if (t.endsWith('/availability')) { const j = json(text); avail[t.slice(0, -13)] = (j && j.state) || text; }
    else { const j = json(text); if (j && typeof j === 'object') states[t] = Object.assign(states[t] || {}, j); }
  }
  show();
}
function watch(ask) {
  if (!online) return;
  subscribe(devices.concat(groups.map(g => ({ name: g.friendly_name }))).flatMap(d => [`${base}/${d.name}`, `${base}/${d.name}/availability`]));
  if (ask) for (const d of devices) if (!states[d.name] && d.get) publishTo(`${base}/${d.name}/get`, JSON.stringify({ [d.get]: '' }));
}

// ---- Zigbee2MQTT ----
const VALUES = { temperature: [tr('temperatura'), 'thermometer', '°'], humidity: [tr('wilgotność'), 'drop', '%'], soil_moisture: [tr('wilgotność gleby'), 'drop', '%'], power: [tr('pobór mocy'), 'plug', ' W'], co2: ['CO₂', 'cloud', ''], pm25: [tr('pył PM2,5'), 'leaf', ''], illuminance: [tr('jasność'), 'sun', ' lx'], battery: [tr('bateria'), 'power', '%'] };
const BITS = { contact: [tr('Zamknięte'), tr('Otwarte'), 'home', true], occupancy: [tr('Ruch'), tr('Spokój'), 'alert'], presence: [tr('Ktoś jest'), tr('Pusto'), 'home'], water_leak: [tr('Woda!'), tr('Sucho'), 'drop'], smoke: [tr('Dym!'), tr('Czysto'), 'alert'], gas: [tr('Gaz!'), tr('Czysto'), 'alert'] };
function describe(d) { // „exposes” → części, które umiemy pokazać
  const parts = [], out = { id: d.ieee_address, name: d.friendly_name, parts, get: '' };
  for (const x of d.definition.exposes || []) {
    const f = {}; (x.features || []).forEach(y => f[y.name] = y);
    if (['switch', 'light', 'lock', 'cover'].includes(x.type) && f.state) {
      parts.push({ kind: x.type, prop: f.state.property, on: f.state.value_on, off: f.state.value_off, end: x.endpoint, bri: f.brightness && f.brightness.property, max: f.brightness && f.brightness.value_max || 254, ct: f.color_temp && f.color_temp.property, lo: f.color_temp && f.color_temp.value_min || 153, hi: f.color_temp && f.color_temp.value_max || 500, pos: f.position && f.position.property });
      if (!out.get && f.state.access & 4) out.get = f.state.property;
    } else if (x.type === 'cover' && f.position) parts.push({ kind: 'cover', prop: '', pos: f.position.property, end: x.endpoint });
    else if (x.type === 'numeric' && VALUES[x.name]) parts.push({ kind: 'value', prop: x.property, what: x.name, end: x.endpoint });
    else if (x.type === 'binary' && BITS[x.name]) parts.push({ kind: 'bit', prop: x.property, what: x.name, on: x.value_on });
  }
  return out;
}
const lit = (id, name, p, s, gone, more) => {
  const on = s[p.prop] === (p.on === undefined ? 'ON' : p.on), known = s[p.prop] !== undefined, v = p.bri && s[p.bri] !== undefined ? Math.max(1, Math.round(s[p.bri] / p.max * 100)) : 0, levels = [];
  if (p.bri) levels.push({ id: 'brightness', label: tr('Jasność'), value: on ? v : 0 });
  if (p.ct) levels.push({ id: 'warmth', label: tr('Ciepło światła'), value: Math.max(0, Math.min(100, Math.round(((s[p.ct] || p.lo) - p.lo) / (p.hi - p.lo) * 100))) });
  return Object.assign({ id, name, kind: p.kind === 'light' ? 'light' : 'switch', icon: p.kind === 'light' ? 'lamp' : p.kind === 'lock' ? 'key' : 'plug', detail: { light: tr('lampa'), lock: tr('zamek') }[p.kind] || tr('gniazdko'), link: 'MQTT', state: gone ? 'offline' : on ? 'on' : 'off', big: v ? v + '%' : '',
    status: gone ? tr('Brak odpowiedzi') : !known ? tr('Stan nieznany') : on ? (p.kind === 'lock' ? tr('Zamknięty') : tr('Włączone')) + (v ? ` ${v}%` : '') : p.kind === 'lock' ? tr('Otwarty') : tr('Wyłączone'),
    actions: p.kind === 'lock' ? [{ id: 'on', label: tr('Zamknij') }, { id: 'off', label: tr('Otwórz') }] : [{ id: 'toggle', label: tr('Przełącz') }, { id: 'on', label: tr('Włącz') }, { id: 'off', label: tr('Wyłącz') }], levels }, more);
};
let timer = null;
const show = () => { if (!timer) timer = setTimeout(() => { timer = null; showNow(); }, 60); };
function showNow() {
  const out = [];
  for (const d of devices) {
    const s = states[d.name] || {}, gone = !online || z2m === 'offline' || avail[d.name] === 'offline', main = d.parts.filter(p => ['switch', 'light', 'lock', 'cover'].includes(p.kind)).length;
    for (const p of d.parts) {
      const id = `${d.id}.${p.prop || p.pos}`, name = p.end && main > 1 ? `${d.name} ${p.end}` : d.name;
      if (p.kind === 'cover') {
        const v = p.pos && s[p.pos];
        out.push({ id, name, kind: 'switch', icon: 'gate', detail: tr('roleta'), link: 'MQTT', state: gone ? 'offline' : (v === undefined ? s[p.prop] === 'CLOSE' : v === 0) ? 'off' : 'on', status: gone ? tr('Brak odpowiedzi') : v === undefined ? tr('Stan nieznany') : v === 0 ? tr('Zamknięta') : tr`Otwarta na ${v}%`,
          actions: [{ id: 'toggle', label: tr('Otwórz lub zamknij') }, { id: 'open', label: tr('Otwórz') }, { id: 'close', label: tr('Zamknij') }, { id: 'stop', label: tr('Zatrzymaj') }], levels: p.pos ? [{ id: 'position', label: tr('Otwarcie'), value: v || 0 }] : [] });
      } else if (p.kind === 'value') {
        const [label, icon, unit] = VALUES[p.what], v = s[p.prop], other = { temperature: 'humidity', humidity: 'temperature' }[p.what], q = other && d.parts.find(x => x.what === other && x.end === p.end && s[x.prop] != null);
        if (v == null) continue;
        const text = (Math.abs(v) < 100 && p.what !== 'humidity' && p.what !== 'battery' && p.what !== 'power' ? num(Math.round(v * 10) / 10) : String(Math.round(v))).replace('-', '−') + unit;
        out.push({ id, name: `${d.name}: ${label}`, label: d.name, kind: 'value', icon, detail: label, link: 'MQTT', state: gone ? 'offline' : 'info', big: text, status: text, swap: q ? `${d.id}.${q.prop}` : '' });
      } else if (p.kind === 'bit') {
        const [yes, no, icon, flip] = BITS[p.what], v = s[p.prop];
        if (v === undefined) continue;
        const is = v === p.on; // w czujniku otwarcia „włączony” znaczy: zamknięte
        out.push({ id, name: d.name, kind: 'value', icon, detail: tr('czujnik'), link: 'MQTT', state: gone ? 'offline' : is !== !!flip ? 'on' : 'off', status: is ? yes : no });
      } else out.push(lit(id, name, p, s, gone));
    }
  }
  for (const g of groups) if ((g.members || []).length) {
    const s = states[g.friendly_name] || {};
    out.push(lit('g' + g.id, g.friendly_name, GROUP, s, !online || z2m === 'offline', { detail: tr('grupa'), kind: 'switch' }));
    for (const c of g.scenes || []) out.push({ id: `g${g.id}.s${c.id}`, name: `${c.name}, ${g.friendly_name}`, label: c.name, kind: 'button', icon: 'scene', detail: tr('scena'), link: 'MQTT', state: online ? 'info' : 'offline', status: tr('Scena'), actions: [{ id: 'run', label: tr('Włącz scenę') }] });
  }
  for (const o of own) {
    const e = { id: 'own.' + o.name, name: o.name, link: 'MQTT', detail: tr('własny temat'), status: !online ? tr('Brak połączenia') : o.value === undefined ? tr('Stan nieznany') : o.value };
    if (o.cmd) Object.assign(e, { kind: 'switch', icon: 'plug', state: !online ? 'offline' : o.value === o.on ? 'on' : 'off', actions: [{ id: 'toggle', label: tr('Przełącz') }, { id: 'on', label: tr('Włącz') }, { id: 'off', label: tr('Wyłącz') }] });
    else Object.assign(e, { kind: 'value', icon: 'wifi', state: !online ? 'offline' : 'info', big: (o.value || '–').slice(0, 6) });
    out.push(e);
  }
  entities.set(out);
  if (online) status(base && !z2m && own.length === 0 ? tr('Połączono, ale Zigbee2MQTT się nie odzywa') : z2m === 'offline' ? tr('Zigbee2MQTT jest wyłączony') : tr`Połączono, urządzenia: ${devices.length + own.length}`, z2m !== 'offline' && !(base && !z2m && !own.length));
}
const GROUP = { kind: 'light', prop: 'state', bri: 'brightness', max: 254 };
function find(id) {
  if (/^g\d+$/.test(id)) { const g = groups.find(x => 'g' + x.id === id); if (g) return [g.friendly_name, GROUP]; }
  for (const d of devices) for (const p of d.parts) if (`${d.id}.${p.prop || p.pos}` === id) return [d.name, p];
  throw new Error(tr('Urządzenie jest niedostępne'));
}
const send = (name, body) => publishTo(`${base}/${name}/set`, JSON.stringify(body));

module.exports = {
  async start() {
    if (!host) return status(tr('Wpisz adres IP serwera MQTT'), false);
    for (let n = 1; ; n++) {
      const at = Date.now();
      if (n === 1) status(tr('Łączę z serwerem MQTT'), 'busy');
      try { await session(); } catch (e) { status(String(e.message || e), false); }
      if (Date.now() - at > 60000) n = 1;
      show();
      await sleep(Math.min(n * 3, 30) * 1000);
    }
  },
  action(id, what) {
    if (id.startsWith('own.')) {
      const o = own.find(x => 'own.' + x.name === id);
      if (!o || !o.cmd) throw new Error(tr('Nie ma już tego tematu'));
      const v = what === 'toggle' ? (o.value === o.on ? o.off : o.on) : what === 'on' ? o.on : o.off;
      return publishTo(o.cmd, v);
    }
    const sc = /^g(\d+)\.s(\d+)$/.exec(id);
    if (sc) { const g = groups.find(x => x.id === +sc[1]); if (!g) throw new Error(tr('Nie ma już tej sceny')); return send(g.friendly_name, { scene_recall: +sc[2] }); }
    const [name, p] = find(id), s = states[name] || {};
    if (p.kind === 'cover') {
      const v = p.pos && s[p.pos], open = v === undefined ? s[p.prop] === 'OPEN' : v > 0;
      if (what === 'toggle') what = open ? 'close' : 'open';
      return p.prop ? send(name, { [p.prop]: what.toUpperCase() }) : send(name, { [p.pos]: what === 'open' ? 100 : 0 });
    }
    const on = p.on === undefined ? 'ON' : p.on, off = p.off === undefined ? 'OFF' : p.off;
    send(name, { [p.prop]: what === 'toggle' ? (s[p.prop] === on ? off : on) : what === 'on' ? on : off });
  },
  level(id, what, v) {
    const [name, p] = find(id), on = p.on === undefined ? 'ON' : p.on, off = p.off === undefined ? 'OFF' : p.off;
    if (what === 'position') return send(name, { [p.pos]: Math.round(v) });
    if (what === 'warmth') return send(name, { [p.ct]: Math.round(p.lo + v / 100 * (p.hi - p.lo)) });
    send(name, v > 0 ? { [p.prop]: on, [p.bri]: Math.max(1, Math.round(v / 100 * p.max)) } : { [p.prop]: off });
  }
};
