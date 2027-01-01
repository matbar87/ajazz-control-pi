// SSAP: polecenia JSON przez WebSocket. Telewizor wydaje klucz po potwierdzeniu pilotem.
// Podpisany opis aplikacji jest stały i wspólny dla wszystkich otwartych programów do webOS.
const MANIFEST = {"appVersion": "1.1", "manifestVersion": 1, "permissions": ["LAUNCH", "LAUNCH_WEBAPP", "APP_TO_APP", "CLOSE", "TEST_OPEN", "TEST_PROTECTED", "CONTROL_AUDIO", "CONTROL_DISPLAY", "CONTROL_INPUT_JOYSTICK", "CONTROL_INPUT_MEDIA_RECORDING", "CONTROL_INPUT_MEDIA_PLAYBACK", "CONTROL_INPUT_TV", "CONTROL_POWER", "CONTROL_TV_SCREEN", "READ_APP_STATUS", "READ_CURRENT_CHANNEL", "READ_INPUT_DEVICE_LIST", "READ_NETWORK_STATE", "READ_RUNNING_APPS", "READ_TV_CHANNEL_LIST", "WRITE_NOTIFICATION_TOAST", "READ_POWER_STATE", "READ_COUNTRY_INFO", "CONTROL_INPUT_TEXT", "CONTROL_MOUSE_AND_KEYBOARD", "READ_INSTALLED_APPS", "READ_SETTINGS"], "signatures": [{"signature": "eyJhbGdvcml0aG0iOiJSU0EtU0hBMjU2Iiwia2V5SWQiOiJ0ZXN0LXNpZ25pbmctY2VydCIsInNpZ25hdHVyZVZlcnNpb24iOjF9.hrVRgjCwXVvE2OOSpDZ58hR+59aFNwYDyjQgKk3auukd7pcegmE2CzPCa0bJ0ZsRAcKkCTJrWo5iDzNhMBWRyaMOv5zWSrthlf7G128qvIlpMT0YNY+n/FaOHE73uLrS/g7swl3/qH/BGFG2Hu4RlL48eb3lLKqTt2xKHdCs6Cd4RMfJPYnzgvI4BNrFUKsjkcu+WD4OO2A27Pq1n50cMchmcaXadJhGrOqH5YmHdOCj5NSHzJYrsW0HPlpuAx/ECMeIZYDh6RMqaFM2DXzdKX9NmmyqzJ3o/0lkk/N97gfVRLW5hA29yeAwaCViZNCP8iC9aO0q9fQojoa7NQnAtw==", "signatureVersion": 1}], "signed": {"appId": "com.lge.test", "created": "20140509", "localizedAppNames": {"": "LG Remote App", "ko-KR": "리모컨 앱", "zxx-XX": "ЛГ Rэмotэ AПП"}, "localizedVendorNames": {"": "LG Electronics"}, "permissions": ["TEST_SECURE", "CONTROL_INPUT_TEXT", "CONTROL_MOUSE_AND_KEYBOARD", "READ_INSTALLED_APPS", "READ_LGE_SDX", "READ_NOTIFICATIONS", "SEARCH", "WRITE_SETTINGS", "WRITE_NOTIFICATION_ALERT", "CONTROL_POWER", "READ_CURRENT_CHANNEL", "READ_RUNNING_APPS", "READ_UPDATE_INFO", "UPDATE_FROM_REMOTE_APP", "READ_LGE_TV_INPUT_EVENTS", "READ_TV_CURRENT_TIME"], "serial": "2f930e2d2cfe083771f68e4fe7bb07", "vendorId": "com.lge"}};
const saved = store.get('tvs') || [], tvs = []; // saved: {id, ip, name, key, macs}
const seen = {}, probing = {};
const STANDBY = ['power off', 'active standby', 'suspend'];
const save = () => store.set('tvs', tvs.map(t => ({ id: t.id, ip: t.ip, name: t.name, key: t.key, macs: t.macs })));

async function open(ip) {
  let c, plain;
  try { c = await ws({ host: ip, port: 3001, path: '/', tls: true, timeout: 4000 }); } catch (e) { plain = true; }
  if (plain) c = await ws({ host: ip, port: 3000, path: '/', timeout: 4000 });
  const wait = {}, l = { subs: {}, onClose: null, close: () => c.close() };
  let n = 0;
  c.onClose = () => { Object.values(wait).forEach(w => w(null)); if (l.onClose) l.onClose(); };
  c.onMessage = s => {
    let m; try { m = JSON.parse(s); } catch (e) { return; }
    if (l.subs[m.id] && m.type !== 'error') return l.subs[m.id](m.payload || {});
    if (wait[m.id]) wait[m.id](m);
  };
  // Wysyła wiadomość i czeka na pierwszą odpowiedź, którą przyjmie test.
  l.send = (msg, limit, test) => new Promise((ok, no) => {
    const id = msg.id = msg.id || 'a' + ++n, t = setTimeout(() => { delete wait[id]; no(new Error(tr('Telewizor nie odpowiada'))); }, limit || 5000);
    wait[id] = m => {
      if (m && test && !test(m)) return;
      clearTimeout(t); delete wait[id];
      if (!m) no(new Error(tr('Telewizor zerwał połączenie'))); else ok(m);
    };
    c.send(JSON.stringify(msg));
  });
  l.ask = async (uri, payload) => {
    const m = await l.send({ type: 'request', uri: 'ssap://' + uri, payload: payload || {} });
    if (m.type === 'error' || (m.payload || {}).returnValue === false) throw new Error(tr('Telewizor odmówił: ') + (m.error || (m.payload || {}).errorText || uri));
    return m.payload || {};
  };
  l.subscribe = (uri, fn) => { const id = 's' + ++n; l.subs[id] = fn; c.send(JSON.stringify({ id, type: 'subscribe', uri: 'ssap://' + uri, payload: {} })); };
  try {
    l.hello = (await l.send({ id: 'hello', type: 'hello', payload: {} })).payload || {};
    l.info = await l.ask('system/getSystemInfo').catch(() => ({})); // nowsze wersje podają to tylko przed logowaniem
  } catch (e) { l.close(); throw e; }
  return l;
}
// Loguje połączenie. Bez zgody na pytanie na ekranie zwraca '' zamiast czekać na pilota.
async function register(l, key, mayAsk) {
  const go = signed => {
    const manifest = signed ? MANIFEST : Object.assign({}, MANIFEST, { permissions: [...new Set(MANIFEST.permissions.concat(MANIFEST.signed.permissions))] });
    if (!signed) { delete manifest.signed; delete manifest.signatures; }
    const payload = { forcePairing: false, manifest, pairingType: 'PROMPT' };
    if (key) payload['client-key'] = key;
    return l.send({ id: 'register_' + (signed ? 0 : 1), type: 'register', payload }, mayAsk ? 40000 : 6000, m => m.type !== 'response' || !mayAsk);
  };
  let m = await go(true);
  if (m.type === 'error' && !/reject|cancel|denied/i.test(m.error || '')) m = await go(false);
  if (m.type === 'response') return '';
  if (m.type === 'error') throw new Error(/reject|cancel|denied/i.test(m.error || '') ? tr('Połączenie zostało odrzucone na telewizorze') : tr('Telewizor odmówił: ') + m.error);
  return (m.payload || {})['client-key'] || key;
}

function run(t) {
  if (t.running) return;
  t.running = true;
  (async () => {
    while (tvs.includes(t)) {
      if (t.key) {
        let l;
        try {
          l = await open(t.ip);
          if (l.hello.deviceUUID && l.hello.deviceUUID !== t.id) throw new Error(tr('Pod tym adresem jest inny telewizor'));
          if (!await register(l, t.key, false)) { t.key = ''; save(); throw new Error(tr('Telewizor nie pamięta panelu')); }
          await live(t, l);
        } catch (e) { t.why = String(e.message || e); } finally { if (l) l.close(); t.link = null; publish(); }
      }
      await sleep(Date.now() < t.wake ? 1500 : 10000);
    }
  })();
}
async function live(t, l) {
  t.link = l; t.power = 'Active'; t.why = '';
  const gone = new Promise(r => l.onClose = r);
  l.subscribe('com.webos.service.tvpower/power/getPowerState', p => { if (p.state && !(t.off > Date.now())) t.power = p.processing && STANDBY.includes(p.processing.toLowerCase()) ? p.processing : p.state; publish(); });
  l.subscribe('audio/getVolume', p => { const v = p.volumeStatus || p; if (typeof v.volume === 'number') t.volume = v.volume; const m = v.muteStatus !== undefined ? v.muteStatus : v.muted; if (m !== undefined) t.muted = m; publish(); });
  l.subscribe('audio/getStatus', p => { if (p.mute !== undefined) t.muted = p.mute; publish(); });
  l.subscribe('com.webos.applicationManager/getForegroundAppInfo', p => { t.app = p.appId || ''; publish(); });
  l.subscribe('com.webos.applicationManager/listLaunchPoints', p => { if (p.launchPoints) t.apps = p.launchPoints.map(a => ({ id: a.id, title: a.title })); publish(); });
  l.subscribe('tv/getExternalInputList', p => { if (p.devices) t.inputs = p.devices.map(d => ({ id: d.id, app: d.appId, title: d.label || d.id })); publish(); });
  l.subscribe('com.webos.media/getForegroundAppInfo', p => { const f = (p.foregroundAppInfo || [])[0]; t.playing = f ? f.playState === 'playing' : undefined; publish(); });
  l.ask('com.webos.service.connectionmanager/getinfo').then(p => {
    const macs = Object.keys(p).map(k => (p[k] || {}).macAddress).filter(x => /^([0-9a-f]{2}:){5}[0-9a-f]{2}$/i.test(x));
    if (macs.length && macs.join() !== (t.macs || []).join()) { t.macs = macs; save(); }
  }, () => {});
  publish();
  while (await Promise.race([gone.then(() => false), sleep(20000).then(() => true)])) await l.ask('audio/getVolume');
}

const on = t => !!t.link && !STANDBY.includes((t.power || '').toLowerCase());
function publish() {
  entities.set(tvs.map(t => {
    const app = (t.apps || []).find(a => a.id === t.app), input = (t.inputs || []).find(i => i.app === t.app), is = on(t), waking = !is && Date.now() < t.wake;
    return {
      id: t.id, name: t.name, kind: 'screen', icon: t.muted && is ? 'mute' : 'tv', detail: tr('telewizor LG'), link: t.link ? tr('Lokalnie') : '', state: is ? 'on' : t.key ? 'off' : 'offline', big: waking ? '…' : '',
      status: !t.key ? tr('Połącz telewizor ponownie') : waking ? tr('Włącza się') : !is ? tr('Wyłączony') : [input ? input.title : app ? app.title : tr('Włączony'), t.muted ? tr('wyciszony') : ''].filter(Boolean).join(', '),
      actions: [{ id: 'power', label: tr('Włącz lub wyłącz') }, { id: 'on', label: tr('Włącz') }, { id: 'off', label: tr('Wyłącz') }, { id: 'mute', label: tr('Wycisz') }, { id: 'toggle', label: tr('Odtwarzaj lub wstrzymaj') }, { id: 'next', label: tr('Następny kanał') }, { id: 'prev', label: tr('Poprzedni kanał') }]
        .concat((t.inputs || []).map(i => ({ id: 'input:' + i.id, label: tr('Źródło: ') + i.title })), (t.apps || []).map(a => ({ id: 'app:' + a.id, label: tr('Włącz: ') + a.title }))),
      levels: is && t.volume >= 0 ? [{ id: 'volume', label: tr('Głośność'), value: t.volume }] : []
    };
  }));
  status(!tvs.length ? (Object.keys(seen).length ? tr('Znaleziono telewizor. Naciśnij „Połącz telewizor”') : tr('Naciśnij „Połącz telewizor”')) : tvs.some(t => !t.key) ? tr('Telewizor nie pamięta panelu. Połącz go ponownie') : tr('Telewizory: ') + tvs.length, tvs.length > 0 && tvs.every(t => t.key));
}

let udp;
const look = () => { for (let i = 0; i < 2; i++) udp.send(bytes.from('M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nMAN: "ssdp:discover"\r\nMX: 2\r\nST: urn:lge-com:service:webos-second-screen:1\r\n\r\n'), '239.255.255.250', 1900); };
// Router mógł przydzielić telewizorowi nowy adres.
async function found(ip) {
  seen[ip] = true;
  if (probing[ip] || tvs.every(t => t.link || t.ip === ip)) return;
  probing[ip] = true;
  try { const l = await open(ip); l.close(); const t = tvs.find(x => x.id === l.hello.deviceUUID); if (t && t.ip !== ip) { t.ip = ip; save(); } } catch (e) { /* spróbujemy przy następnym ogłoszeniu */ }
  setTimeout(() => delete probing[ip], 60000);
}

module.exports = {
  start() {
    saved.forEach(s => tvs.push(Object.assign({ wake: 0 }, s)));
    udp = net.udp(0, (b, ip) => { if (/webos-second-screen/i.test(bytes.text(b))) { found(ip); if (!tvs.length) publish(); } });
    look(); setInterval(() => { if (!tvs.length || tvs.some(t => !t.link)) look(); }, 60000);
    publish(); tvs.forEach(run);
  },
  async setup(step, q) {
    let ip = String(q.ip || '').trim();
    if (!ip) {
      look(); await sleep(2500);
      const free = Object.keys(seen).filter(x => !tvs.some(t => t.ip === x && t.key));
      if (!free.length) throw new Error(tr('Nie widzę telewizora. Włącz go albo wpisz jego adres IP'));
      if (free.length > 1) throw new Error(tr('Jest kilka telewizorów. Wpisz adres jednego z nich: ') + free.join(', '));
      ip = free[0];
    }
    const l = await open(ip);
    try {
      const id = l.hello.deviceUUID || ip, old = tvs.find(t => t.id === id), key = await register(l, old ? old.key : '', true);
      const t = old || { id, wake: 0, name: tr('Telewizor LG') + (l.info.modelName ? ' ' + l.info.modelName : '') };
      t.key = key; t.ip = ip;
      if (!old) tvs.push(t);
      save(); publish(); run(t);
      return { message: tr('Połączono: ') + t.name };
    } finally { l.close(); }
  },
  async action(id, what) {
    const t = tvs.find(x => x.id === id);
    if (!t) throw new Error(tr('Nie ma już tego telewizora'));
    if (what === 'power') what = on(t) ? 'off' : 'on';
    if (what === 'on') {
      if (on(t)) return;
      if (!(t.macs || []).length) throw new Error(tr('Nie znam jeszcze adresu MAC. Włącz telewizor raz pilotem'));
      for (let i = 0; i < 3; i++) {
        for (const m of t.macs) for (const to of ['255.255.255.255', t.ip.replace(/\d+$/, '255'), t.ip]) udp.send(bytes.concat(bytes.fromHex('ffffffffffff'), ...Array(16).fill(bytes.fromHex(m.replace(/:/g, '')))), to, 9);
        await sleep(100);
      }
      t.wake = Date.now() + 40000; t.off = 0;
      if (t.link) t.link.close();
      setTimeout(publish, 40500);
      return publish();
    }
    if (!on(t)) throw new Error(tr('Telewizor jest wyłączony'));
    if (what === 'off') {
      await t.link.ask('system/turnOff');
      t.power = 'Suspend'; t.off = Date.now() + 5000; t.wake = 0; // przez chwilę telewizor podaje jeszcze stary stan
      return publish();
    }
    if (what === 'mute') { await t.link.ask('audio/setMute', { mute: !t.muted }); t.muted = !t.muted; return publish(); }
    if (what === 'next' || what === 'prev') return void await t.link.ask(what === 'next' ? 'tv/channelUp' : 'tv/channelDown');
    if (what === 'toggle') { const now = t.playing === undefined ? !t.paused : t.playing; await t.link.ask('media.controls/' + (now ? 'pause' : 'play')); t.paused = now; return; }
    const [k, ...rest] = what.split(':'), v = rest.join(':');
    if (k === 'input') await t.link.ask('tv/switchInput', { inputId: v }); else await t.link.ask('com.webos.applicationManager/launch', { id: v });
  },
  async level(id, what, v) {
    const t = tvs.find(x => x.id === id);
    if (!t || !on(t)) throw new Error(tr('Telewizor jest wyłączony'));
    await t.link.ask('audio/setVolume', { volume: Math.round(v) });
    t.volume = Math.round(v); publish();
  }
};
