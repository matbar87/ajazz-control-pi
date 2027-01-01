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
      if (!k) { d.why = tr('Czeka na klucz'); return publish(); }
      raw = bytes.text(crypto.cbcDecrypt(aesKey(k), bytes.fromB64(t.iv), bytes.fromB64(raw)));
    }
    const j = JSON.parse(raw);
    if (Array.isArray(j.switches)) { d.multi = true; d.sw = {}; for (const x of j.switches) d.sw[x.outlet] = x.switch === 'on'; }
    else if (j.switch) d.sw = { 0: j.switch === 'on' };
  } catch (e) { d.why = tr('Klucz jest nieprawidłowy'); }
  publish();
}

const born = time.mono(), early = () => time.mono() - born < 12000; // tuż po starcie urządzenia dopiero się zgłaszają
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
        id: o === '0' ? id : id + '.' + o, name: outlets.length > 1 ? base + ' ' + (+o + 1) : base, kind: 'switch', detail: tr('gniazdko'),
        icon: d.why === tr('Czeka na klucz') ? 'key' : 'plug', link: online ? tr('Lokalnie') : tr('Brak połączenia'),
        state: online ? on ? 'on' : 'off' : 'offline', status: online ? on ? tr('Włączone') : tr('Wyłączone') : d.why || tr('Brak odpowiedzi'),
        actions: [{ id: 'toggle', label: tr('Przełącz') }, { id: 'on', label: tr('Włącz') }, { id: 'off', label: tr('Wyłącz') }]
      });
    }
  }
  entities.set(out);
  const n = Object.keys(devs).length;
  if (ok < (n || 1) && early() && !Object.values(devs).some(d => d.why)) return status(tr('Szukam urządzeń'), 'busy');
  status(n ? tr`Połączone urządzenia: ${ok} z ${n}` : tr('Nie widzę urządzeń Sonoff w sieci'), n > 0 && ok === n);
}

// ---- konto eWeLink ----
// Oficjalne logowanie OAuth z własnym identyfikatorem aplikacji z dev.ewelink.cc. Hasło widzi tylko strona eWeLink.
const REDIRECT = 'http://127.0.0.1:8888/callback';
const API = { eu: 'https://eu-apia.coolkit.cc', us: 'https://us-apia.coolkit.cc', as: 'https://as-apia.coolkit.cc', cn: 'https://cn-apia.coolkit.cn' };
const sign = (secret, text) => bytes.b64(crypto.hmac(secret, text));
const nonce = () => bytes.hex(crypto.random(4));
let pending = null; // { id, secret, state }

async function cloud(url, opts) {
  const r = await http(Object.assign({ url, timeout: 15000 }, opts));
  let j; try { j = JSON.parse(r.body); } catch (e) { throw new Error(tr('eWeLink odpowiedział błędem ') + r.status); }
  if (j.error) throw new Error('eWeLink: ' + (j.msg || tr('błąd ') + j.error));
  return j.data || {};
}
function login(input) {
  const id = String(input.appId || '').trim(), secret = String(input.secret || '').trim();
  if (!id || !secret) throw new Error(tr('Wpisz APP ID i APP SECRET'));
  const seq = String(Date.now()), state = bytes.hex(crypto.random(8));
  pending = { id, secret, state };
  const q = { clientId: id, redirectUrl: REDIRECT, grantType: 'authorization_code', state, nonce: nonce(), seq, authorization: sign(secret, id + '_' + seq) };
  return { open: 'https://c2ccdn.coolkit.cc/oauth/index.html?' + Object.keys(q).map(k => k + '=' + encodeURIComponent(q[k])).join('&'), message: tr('Zaloguj się w nowej karcie, a potem wklej adres poniżej.') };
}
async function finish(input) {
  if (!pending) throw new Error(tr('Zacznij od logowania do eWeLink'));
  const p = pending, get = k => decodeURIComponent((new RegExp('[?&]' + k + '=([^&#]+)').exec(String(input.url || '')) || [])[1] || '');
  if (!get('code') || get('state') !== p.state) throw new Error(tr('To nie jest adres z ostatniego logowania'));
  const host = API[get('region') || 'eu'];
  if (!host) throw new Error(tr('Nieznany region konta'));
  const body = JSON.stringify({ redirectUrl: REDIRECT, code: get('code'), grantType: 'authorization_code' });
  const a = await cloud(host + '/v2/user/oauth/token', { method: 'POST', body, headers: { 'Content-Type': 'application/json', 'X-CK-Appid': p.id, 'X-CK-Nonce': nonce(), Authorization: 'Sign ' + sign(p.secret, body) } });
  pending = null; // kod działa tylko raz
  const headers = { 'X-CK-Appid': p.id, Authorization: 'Bearer ' + a.accessToken };
  const homes = (await cloud(host + '/v2/family', { headers })).familyList || [];
  let n = 0;
  for (const f of homes) for (const t of (await cloud(host + '/v2/device/thing?num=0&familyid=' + encodeURIComponent(f.id), { headers })).thingList || []) {
    const d = t.itemData || {};
    if (!d.deviceid || !d.devicekey) continue;
    saved[d.deviceid] = { name: d.name || 'Sonoff ' + d.deviceid.slice(-4), key: d.devicekey }; n++;
    if (devs[d.deviceid]) onService(devs[d.deviceid].last);
  }
  if (!n) throw new Error(tr('eWeLink nie podał kluczy żadnego urządzenia'));
  store.set('devices', saved); publish();
  const here = Object.keys(devs).filter(id => saved[id] && !devs[id].why).length;
  return { message: tr`Pobrane urządzenia: ${n}, widoczne teraz w sieci: ${here}.` + (here < n ? tr(' Pozostałym włącz sterowanie LAN w aplikacji eWeLink. Nie każdy model je ma.') : '') };
}

module.exports = {
  start() { publish(); setTimeout(publish, 12500); net.mdns('_ewelink._tcp', onService); setInterval(publish, 60000); },
  async action(eid, what) {
    const [id, o] = [eid.split('.')[0], +(eid.split('.')[1] || 0)], d = devs[id];
    if (!d) throw new Error(tr('Urządzenie jest niedostępne'));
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
    if (r.status !== 200 || j.error) throw new Error(tr('Urządzenie odmówiło, błąd ') + (j.error || r.status));
    d.sw[o] = on; d.seen = Date.now(); publish();
  },
  async setup(step, input) {
    if (step === 'login') return login(input);
    if (step === 'finish') return finish(input);
    const id = String(input.id || '').trim(), key = String(input.key || '').trim();
    if (!/^[0-9a-f]{10}$/i.test(id)) throw new Error(tr('ID urządzenia ma 10 znaków'));
    saved[id] = { name: String(input.name || '').trim() || (saved[id] || {}).name || 'Sonoff ' + id.slice(-4), key: key || (saved[id] || {}).key };
    store.set('devices', saved);
    if (!devs[id]) return { message: tr('Zapisano. Czekam, aż urządzenie odezwie się w sieci.') };
    onService(devs[id].last);
    if (devs[id].why) throw new Error(devs[id].why);
    return { message: tr('Zapisano. Urządzenie działa.') };
  }
};
