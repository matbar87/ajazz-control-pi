// Telewizor udaje dla nas pilota (WebSocket), głośność podaje przez UPnP, a nazwę i stan przez HTTP.
const NAME = bytes.b64(bytes.from('Panel Ajazz')), RC = 'urn:schemas-upnp-org:service:RenderingControl:1';
const APPS = [['Netflix', '3201907018807'], ['Netflix', '11101200001'], ['YouTube', '111299001912'], ['Prime Video', '3201910019365'], ['Disney+', '3201901017640'], ['Spotify', '3201606009684'], ['Max', '3202301029760']];
const keys = String(settings.keys || '').split('\n').map(l => l.split('|').map(x => x.trim())).filter(l => l[0] && /^KEY_\w+$/.test(l[1] || ''));
const tvs = (store.get('tvs') || []).map(t => Object.assign({ wake: 0, state: '', fails: 0 }, t)), seen = {}; // {id, ip, name, mac, token, secure}
const save = () => store.set('tvs', tvs.map(t => ({ id: t.id, ip: t.ip, name: t.name, mac: t.mac, token: t.token, secure: t.secure })));
const on = t => t.state === 'on';

async function info(ip) {
  const r = await http({ url: `http://${ip}:8001/api/v2/`, timeout: 3000 }), j = JSON.parse(r.body), d = j.device || {};
  return { id: String(d.duid || d.id || j.id || ip).replace(/^uuid:/, ''), name: xml.decode(d.name || j.name || tr('Telewizor Samsung')), mac: d.wifiMac, power: d.PowerState || 'on', secure: d.TokenAuthSupport === 'true' };
}
// Otwiera kanał pilota. Bez ważnego żetonu telewizor pyta na ekranie, więc robi to tylko krok „Połącz”.
async function channel(t, limit) {
  const q = `/api/v2/channels/samsung.remote.control?name=${encodeURIComponent(NAME)}` + (t.secure && t.token ? `&token=${t.token}` : '');
  const c = await ws({ host: t.ip, port: t.secure ? 8002 : 8001, path: q, tls: t.secure, timeout: 5000 });
  try {
    await new Promise((ok, no) => {
      setTimeout(() => no(new Error(tr('Telewizor nie potwierdził połączenia'))), limit);
      c.onClose = () => no(new Error(tr('Telewizor zerwał połączenie')));
      c.onMessage = s => {
        const m = JSON.parse(s), d = m.data || {};
        if (m.event === 'ms.channel.connect') { if (d.token && String(d.token) !== t.token) { t.token = String(d.token); if (tvs.includes(t)) save(); } ok(); }
        else if (m.event === 'ms.channel.unauthorized') no(new Error(tr('Telewizor nie zezwolił. Połącz go ponownie i wybierz „Zezwól”')));
        else if (m.event === 'ms.channel.timeOut') no(new Error(tr('Nikt nie potwierdził połączenia pilotem')));
      };
    });
  } catch (e) { c.close(); throw e; }
  c.onMessage = () => {};
  c.onClose = () => { if (t.ch === c) t.ch = null; };
  return c;
}
async function press(t, ...codes) {
  if (!t.ch) { t.opening = t.opening || channel(t, 6000).finally(() => { t.opening = null; }); t.ch = await t.opening; }
  clearTimeout(t.idle);
  t.idle = setTimeout(() => { if (t.ch) t.ch.close(); }, 60000);
  for (const [i, k] of codes.entries()) {
    if (i) await sleep(200);
    t.ch.send(JSON.stringify({ method: 'ms.remote.control', params: { Cmd: 'Click', DataOfCmd: k, Option: 'false', TypeOfRemote: 'SendRemoteKey' } }));
  }
}
async function soap(t, action, args) {
  if (!t.rc) {
    const d = (await http({ url: `http://${t.ip}:9197/dmr`, timeout: 3000 })).body;
    const s = (d.match(/<service>[\s\S]*?<\/service>/g) || []).find(x => x.includes(RC));
    if (!s) throw new Error(tr('Telewizor nie podaje głośności'));
    t.rc = `http://${t.ip}:9197/` + xml.tag(s, 'controlURL').replace(/^\//, '');
  }
  const r = await http({ method: 'POST', url: t.rc, timeout: 3000, headers: { 'Content-Type': 'text/xml; charset="utf-8"', SOAPACTION: `"${RC}#${action}"` },
    body: `<?xml version="1.0" encoding="utf-8"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><u:${action} xmlns:u="${RC}"><InstanceID>0</InstanceID><Channel>Master</Channel>${args || ''}</u:${action}></s:Body></s:Envelope>` });
  if (r.status !== 200) throw new Error(tr('Telewizor odmówił, kod ') + r.status);
  return r.body;
}
async function poll(t) {
  try {
    const i = await info(t.ip);
    if (i.id !== t.id) throw new Error(tr('inny telewizor'));
    t.fails = 0;
    if (i.mac && i.mac !== t.mac) { t.mac = i.mac; save(); }
    if (!(t.hold > Date.now())) t.state = i.power === 'on' ? 'on' : 'off';
  } catch (e) { if (++t.fails > 1 || !t.state) t.state = 'off'; t.rc = null; }
  if (!on(t)) return;
  t.wake = 0;
  try {
    const v = +xml.tag(await soap(t, 'GetVolume'), 'CurrentVolume'), m = xml.tag(await soap(t, 'GetMute'), 'CurrentMute');
    if (!(t.volHold > Date.now())) { t.volume = v; t.muted = m === '1' || m === 'true'; }
  } catch (e) { t.volume = undefined; }
  if (!t.apps) {
    const got = [];
    for (const [name, id] of APPS) {
      try { const r = await http({ url: `http://${t.ip}:8001/api/v2/applications/${id}`, timeout: 3000 }); if (r.status === 200 && !got.some(a => a.name === name)) got.push({ id, name }); } catch (e) { /* tej aplikacji nie ma */ }
    }
    t.apps = got;
  }
}
function publish() {
  entities.set(tvs.map(t => {
    const waking = !on(t) && Date.now() < t.wake;
    return {
      id: t.id, name: t.name, kind: 'screen', icon: on(t) && t.muted ? 'mute' : 'tv', detail: tr('telewizor Samsung'), link: on(t) ? tr('Lokalnie') : '', state: on(t) ? 'on' : 'off', big: waking ? '…' : '',
      status: waking ? tr('Włącza się') : on(t) ? (t.muted ? tr('Włączony, wyciszony') : tr('Włączony')) : tr('Wyłączony'),
      actions: [{ id: 'power', label: tr('Włącz lub wyłącz') }, { id: 'on', label: tr('Włącz') }, { id: 'off', label: tr('Wyłącz') }, { id: 'mute', label: tr('Wycisz') }, { id: 'toggle', label: tr('Odtwarzaj lub wstrzymaj') }, { id: 'next', label: tr('Następny kanał') }, { id: 'prev', label: tr('Poprzedni kanał') }, { id: 'volup', label: tr('Głośniej') }, { id: 'voldown', label: tr('Ciszej') }]
        .concat(keys.map(k => ({ id: 'key:' + k[1], label: k[0] })), (t.apps || []).map(a => ({ id: 'app:' + a.id, label: tr('Włącz: ') + a.name }))),
      levels: on(t) && t.volume >= 0 ? [{ id: 'volume', label: tr('Głośność'), value: t.volume }] : []
    };
  }));
  status(tvs.length ? tr('Telewizory: ') + tvs.length : Object.keys(seen).length ? tr('Znaleziono telewizor. Naciśnij „Połącz telewizor”') : tr('Naciśnij „Połącz telewizor”'), tvs.length > 0);
}
function run(t) {
  if (t.running) return;
  t.running = true;
  (async () => { while (tvs.includes(t)) { await poll(t); publish(); await sleep(on(t) || Date.now() < t.wake ? 2500 : 8000); } })();
}

let udp;
const look = () => { for (let i = 0; i < 2; i++) udp.send(bytes.from('M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nMAN: "ssdp:discover"\r\nMX: 2\r\nST: urn:samsung.com:device:RemoteControlReceiver:1\r\n\r\n'), '239.255.255.250', 1900); };

const PILOT = [[tr("Źródło"), "SOURCE"], ["HDMI", "HDMI"], [tr("Ekran główny"), "HOME"], [tr("Menu"), "MENU"], [tr("Wstecz"), "RETURN"], [tr("Wyjście"), "EXIT"], ["OK", "ENTER"], [tr("W górę"), "UP"], [tr("W dół"), "DOWN"], [tr("W lewo"), "LEFT"], [tr("W prawo"), "RIGHT"], [tr("Informacje"), "INFO"], [tr("Przewodnik"), "GUIDE"], [tr("Lista kanałów"), "CH_LIST"], [tr("Poprzedni kanał"), "PRECH"], [tr("Napisy"), "CAPTION"], [tr("Format obrazu"), "ASPECT"], [tr("Telewizja"), "TV"], [tr("Odtwarzaj"), "PLAY"], [tr("Pauza"), "PAUSE"], [tr("Stop"), "STOP"], [tr("Do przodu"), "FF"], [tr("Do tyłu"), "REWIND"], [tr("Czerwony"), "RED"], [tr("Zielony"), "GREEN"], [tr("Żółty"), "YELLOW"], [tr("Niebieski"), "CYAN"]];
module.exports = {
  suggest(field, text) {
    const t = text.toLowerCase();
    return PILOT.filter(k => (k[0] + ' key_' + k[1]).toLowerCase().includes(t)).map(([name, code]) => ({ value: field === 'keys.0' ? name : 'KEY_' + code, label: name, note: 'KEY_' + code, row: [name, 'KEY_' + code] }));
  },
  start() {
    udp = net.udp(0, async (b, ip) => {
      if (!/samsung/i.test(bytes.text(b)) || seen[ip]) return;
      seen[ip] = true;
      const i = await info(ip).catch(() => null), t = i && tvs.find(x => x.id === i.id);
      if (t && t.ip !== ip) { t.ip = ip; t.rc = null; save(); } // router przydzielił nowy adres
      publish();
    });
    look(); setInterval(() => { if (!tvs.length || tvs.some(t => !on(t))) { Object.keys(seen).forEach(k => delete seen[k]); look(); } }, 60000);
    publish(); tvs.forEach(run);
  },
  async setup(step, q) {
    let ip = String(q.ip || '').trim();
    if (!ip) {
      look(); await sleep(2500);
      const free = Object.keys(seen).filter(x => !tvs.some(t => t.ip === x));
      if (!free.length) throw new Error(tr('Nie widzę telewizora. Włącz go albo wpisz jego adres IP'));
      if (free.length > 1) throw new Error(tr('Jest kilka telewizorów. Wpisz adres jednego z nich: ') + free.join(', '));
      ip = free[0];
    }
    const i = await info(ip).catch(() => { throw new Error(tr('Pod tym adresem nie odpowiada telewizor Samsung')); });
    const old = tvs.find(t => t.id === i.id), t = Object.assign({ wake: 0, state: 'on' }, old, { id: i.id, ip, name: i.name, mac: i.mac, secure: i.secure, ch: null });
    (await channel(t, 38000)).close();
    if (old) { Object.assign(old, { ip, token: t.token, secure: t.secure, mac: t.mac }); if (old.ch) old.ch.close(); } else { tvs.push(t); run(t); }
    save(); publish();
    return { message: tr('Połączono: ') + t.name };
  },
  async action(id, what) {
    const t = tvs.find(x => x.id === id);
    if (!t) throw new Error(tr('Nie ma już tego telewizora'));
    if (what === 'power') what = on(t) ? 'off' : 'on';
    if (what === 'on') {
      if (on(t)) return;
      t.wake = Date.now() + 40000; setTimeout(publish, 40500);
      publish();
      if (!t.fails) return press(t, 'KEY_POWER'); // w czuwaniu jeszcze słucha pilota
      if (!t.mac) throw new Error(tr('Nie znam jeszcze adresu MAC. Włącz telewizor raz pilotem'));
      const one = bytes.fromHex(t.mac.replace(/[^0-9a-f]/gi, ''));
      for (let i = 0; i < 3; i++) {
        for (const to of ['255.255.255.255', t.ip.replace(/\d+$/, '255'), t.ip]) udp.send(bytes.concat(bytes.fromHex('ffffffffffff'), ...Array(16).fill(one)), to, 9);
        await sleep(100);
      }
      return;
    }
    if (!on(t)) throw new Error(tr('Telewizor jest wyłączony'));
    if (what === 'off') { await press(t, 'KEY_POWER'); t.state = 'off'; t.hold = Date.now() + 8000; t.wake = 0; return publish(); }
    if (what === 'mute') { await press(t, 'KEY_MUTE'); t.muted = !t.muted; t.volHold = Date.now() + 2000; return publish(); }
    if (what === 'toggle') { t.paused = !t.paused; return press(t, t.paused ? 'KEY_PAUSE' : 'KEY_PLAY'); }
    if (what.startsWith('app:')) {
      const r = await http({ method: 'POST', url: `http://${t.ip}:8001/api/v2/applications/${what.slice(4)}` });
      if (r.status !== 200 && r.status !== 201) throw new Error(tr('Telewizor nie włączył aplikacji'));
      return;
    }
    await press(t, what.startsWith('key:') ? what.slice(4) : { next: 'KEY_CHUP', prev: 'KEY_CHDOWN', volup: 'KEY_VOLUP', voldown: 'KEY_VOLDOWN' }[what]);
  },
  async level(id, what, v) {
    const t = tvs.find(x => x.id === id);
    if (!t || !on(t)) throw new Error(tr('Telewizor jest wyłączony'));
    v = Math.round(v); t.volHold = Date.now() + 2500;
    await soap(t, 'SetVolume', `<DesiredVolume>${v}</DesiredVolume>`);
    t.volume = v; publish();
  }
};
