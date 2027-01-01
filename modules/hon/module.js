// Stan pralki z serwera aplikacji hOn. Logowanie i odczyt według otwartych integracji
// gvigroux/hon i vjt/peppina (licencja MIT). Producent nie opisuje tego serwera.
const API = 'https://api-iot.he.services', AGENT = 'Mozilla/5.0 (compatible; panel-ajazz/1.0)';
const FRESH = 600000; // tokeny tracą ważność po około 15 minutach
const b64url = b => bytes.b64(b).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
const query = o => Object.keys(o).map(k => k + '=' + encodeURIComponent(o[k])).join('&');

const KINDS = {
  WM: { name: tr('Pralka'), works: tr('Pranie'), done: tr('Pranie skończone') },
  WD: { name: tr('Pralko-suszarka'), works: tr('Pranie'), done: tr('Pranie skończone') },
  TD: { name: tr('Suszarka'), works: tr('Suszenie'), done: tr('Suszenie skończone') },
  DW: { name: tr('Zmywarka'), works: tr('Zmywanie'), done: tr('Zmywanie skończone') }
};
const PHASES = { 1: tr('Pranie'), 2: tr('Pranie'), 3: tr('Wirowanie'), 4: tr('Płukanie'), 5: tr('Płukanie'), 6: tr('Płukanie'), 7: tr('Suszenie'), 8: tr('Suszenie'), 9: tr('Para'), 11: tr('Wirowanie'), 12: tr('Ważenie'), 13: tr('Ważenie'), 14: tr('Pranie'), 15: tr('Pranie'), 16: tr('Pranie'), 17: tr('Płukanie'), 18: tr('Płukanie'), 20: tr('Spulchnianie'), 24: tr('Odświeżanie'), 25: tr('Pranie'), 26: tr('Grzanie'), 27: tr('Pranie') };
const PROGRAMS = [[/eco/, tr('Eco')], [/autoclean|drum/, tr('Czyszczenie bębna')], [/cotton/, tr('Bawełna')], [/synth/, tr('Syntetyki')], [/wool|handwash/, tr('Wełna')], [/delic|silk/, tr('Delikatne')], [/quick|rapid|speed/, tr('Szybkie')], [/baby/, tr('Dziecięce')], [/jean/, tr('Dżins')], [/duvet|bulky|down/, tr('Kołdry')], [/bed|sheet/, tr('Pościel')], [/towel/, tr('Ręczniki')], [/shirt/, tr('Koszule')], [/sport|fitness/, tr('Sportowe')], [/hyg|allerg/, tr('Higieniczne')], [/refresh/, tr('Odświeżanie')], [/dark/, tr('Ciemne')], [/colou?r/, tr('Kolorowe')], [/mix|daily|casual/, tr('Mieszane')], [/drain|spin/, tr('Wirowanie')], [/rinse/, tr('Płukanie')]];

let tokens = null, since = 0, entering = null, list = null, listed = 0;
let refused = 0, failed = '', timer = 0, busy = false;
const seen = {}; // mac → {mode, over, info}

const num = v => { const n = parseInt(v, 10); return n > 0 ? n : 0; };
const span = m => Math.floor(m / 60) + ':' + String(m % 60).padStart(2, '0');
const clock = ms => { const t = time.parts(ms); return t.hour + ':' + String(t.minute).padStart(2, '0'); };
const json = r => { try { return JSON.parse(r.body); } catch (e) { return null; } };

async function login() {
  if (Date.now() < refused) throw new Error(tr('hOn odrzuciło logowanie. Sprawdź e-mail i hasło'));
  const verifier = b64url(crypto.random(64));
  // Aplikacja też przesyła hasło w adresie, więc adres nie może trafić do dziennika ani na ekran.
  const a = await http({ url: `${API}/ciam/authorize?` + query({ username: settings.email, password: settings.password, code_challenge: b64url(crypto.sha256(verifier)) }), headers: { 'User-Agent': AGENT }, timeout: 20000 });
  if (a.status === 429 || a.status >= 500) throw new Error(tr('Serwer hOn jest zajęty, spróbuję ponownie'));
  const id = (json(a) || {}).session_id;
  if (!id) { refused = Date.now() + 3600000; throw new Error(tr('hOn odrzuciło logowanie. Sprawdź e-mail i hasło')); }
  const t = await http({ method: 'POST', url: `${API}/ciam/token`, headers: { 'User-Agent': AGENT, 'Content-Type': 'application/json' }, body: JSON.stringify({ session_id: id, code_verifier: verifier }), timeout: 20000 });
  const k = (json(t) || {}).tokens;
  if (!k || !k.cognito_token || !k.id_token) throw new Error(tr('hOn nie dokończyło logowania, kod ') + t.status);
  tokens = { 'cognito-token': k.cognito_token, 'id-token': k.id_token }; since = Date.now();
}
async function call(method, path, body, again) {
  if (!tokens || Date.now() - since > FRESH) { entering = entering || login().finally(() => { entering = null; }); await entering; }
  const r = await http({ method, url: API + path, headers: Object.assign({ 'User-Agent': AGENT, 'Content-Type': 'application/json' }, tokens), body: body ? JSON.stringify(body) : '', timeout: 20000 });
  if ((r.status === 401 || r.status === 403) && !again) { tokens = null; return call(method, path, body, true); }
  if (r.status !== 200) throw new Error(tr('Serwer hOn odpowiedział błędem ') + r.status);
  const j = json(r);
  if (!j) throw new Error(tr('Serwer hOn odpowiedział niezrozumiale'));
  return j;
}

async function appliances() {
  const j = await call('POST', '/unified-api/v1/view/appliance-list', { deviceId: 'panel-ajazz' });
  const all = (((j.modules || {}).applianceList || {}).payload || {}).appliances;
  if (!Array.isArray(all)) throw new Error(tr('hOn podało listę urządzeń w nieznanej postaci'));
  list = all.filter(a => a.macAddress && KINDS[a.applianceTypeName]).map(a => ({ mac: a.macAddress, id: String(a.macAddress).replace(/[^0-9a-z]/gi, '').toLowerCase(), type: a.applianceTypeName, name: a.nickName && !/^[xX1\s-]+$/.test(a.nickName) ? a.nickName : KINDS[a.applianceTypeName].name }));
  listed = Date.now();
}

// read tłumaczy odpowiedź serwera na to, co widać na klawiszu.
function read(a, ctx) {
  const par = (ctx.shadow || {}).parameters || {}, get = k => par[k] && par[k].parNewVal;
  const conn = ctx.lastConnEvent || {}, gone = conn.category === 'DISCONNECTED' ? Date.now() - num(conn.timestampEvent) : 0;
  const k = KINDS[a.type], left = num(get('remainingTimeMM')), delay = num(get('delayTime'));
  let mode = { 0: 'ready', 1: 'ready', 2: 'run', 3: 'pause', 4: 'wait', 5: 'wait', 6: 'error', 7: 'done', 8: 'run', 9: 'run' }[num(get('machMode'))] || 'ready';
  if (a.type === 'DW') mode = { 3: 'wait', 5: 'ready' }[num(get('machMode'))] || mode;
  if (gone > 900000) mode = mode === 'run' || mode === 'pause' || mode === 'wait' ? 'lost' : 'off'; // krótkie przerwy w Wi-Fi zdarzają się w trakcie prania
  else if (get('onOffStatus') === '0' && mode === 'ready') mode = 'off';
  const hist = ((ctx.commandHistory || {}).command || {}), raw = String(((ctx.activity || {}).attributes || {}).programName || ctx.programName || hist.programName || (hist.parameters || {}).program || '').toLowerCase().split('.').pop();
  const end = left && (mode === 'run' || mode === 'wait') ? Date.now() + (left + (mode === 'wait' ? delay : 0)) * 60000 : 0;
  return { mode, left, delay, end, phase: a.type === 'WM' || a.type === 'WD' ? PHASES[num(get('prPhase'))] || k.works : k.works, program: (PROGRAMS.find(p => p[0].test(raw)) || [])[1] || '' };
}

function look(a) {
  const k = KINDS[a.type], i = (seen[a.id] || {}).info;
  if (!i) return { state: 'offline', status: failed || tr('Czekam na odpowiedź') };
  const more = (i.end ? tr(', koniec o ') + clock(i.end) : '') + (i.program ? tr(', program: ') + i.program : '');
  switch (i.mode) {
    case 'run': return { state: 'on', big: i.left ? span(i.left) : '', label: i.phase, status: i.phase + (i.left ? tr(', zostało ') + span(i.left) : '') + more };
    case 'pause': return { state: 'info', big: i.left ? span(i.left) : '', label: tr('Pauza'), status: tr('Pauza') + (i.left ? tr(', zostało ') + span(i.left) : '') };
    case 'wait': return { state: 'info', big: i.delay ? span(i.delay) : '', label: tr('Start za'), status: tr('Opóźniony start') + (i.delay ? tr(' za ') + span(i.delay) : '') + more };
    case 'done': return { state: 'info', icon: 'check', label: tr('Gotowe'), color: '#1E7B34', status: k.done };
    case 'error': return { state: 'info', icon: 'alert', label: tr('Błąd'), color: '#A3211B', status: tr('Zgłasza błąd, sprawdź wyświetlacz urządzenia') };
    case 'lost': return { state: 'offline', status: tr('Brak połączenia z urządzeniem') };
    case 'off': return { state: 'off', status: tr('Wyłączone') };
  }
  return { state: 'off', status: tr('Gotowe do pracy') };
}
function publish() {
  const out = [], act = [{ id: 'refresh', label: tr('Odśwież') }];
  for (const a of list || []) {
    const base = { kind: 'value', link: tr('Przez internet'), detail: KINDS[a.type].name.toLowerCase(), icon: 'washer', actions: act }, i = (seen[a.id] || {}).info;
    out.push(Object.assign({}, base, { id: a.id, name: a.name }, look(a)));
    out.push(Object.assign({}, base, { id: a.id + '.end', name: a.name + tr(': koniec'), icon: 'clock', label: tr('Koniec'), state: !i ? 'offline' : i.end ? 'info' : 'off', big: i && i.end ? clock(i.end) : '', status: i && i.end ? tr('Skończy o ') + clock(i.end) : tr('Nie pracuje') }));
  }
  entities.set(out);
  if (!settings.email || !settings.password) return status(tr('Wpisz e-mail i hasło z aplikacji hOn'), false);
  if (failed) return status(failed, Date.now() < refused ? 'stop' : false);
  if (!list) return status(tr('Łączę się z hOn'), 'busy');
  status(list.length ? tr('Połączono: ') + list.map(a => a.name).join(', ') : tr('Na tym koncie nie ma pralki, suszarki ani zmywarki'), list.length > 0);
}

async function poll() {
  if (busy || !settings.email || !settings.password) return publish();
  busy = true; clearTimeout(timer);
  let quick = false;
  try {
    if (!list || !list.length || Date.now() - listed > 21600000) await appliances();
    failed = '';
    for (const a of list) {
      try {
        const info = read(a, (await call('GET', '/commands/v1/context?' + query({ macAddress: a.mac, applianceType: a.type, category: 'CYCLE' }))).payload || {});
        const s = seen[a.id] = seen[a.id] || { over: 0 }, worked = s.on;
        s.miss = 0; s.info = info; quick = quick || info.mode === 'run' || info.mode === 'pause';
        // Po końcu serwer czasem na chwilę wraca do poprzedniego stanu; drugi raz nie powiadamiamy.
        if (worked && (info.mode === 'done' || info.mode === 'ready' && s.left <= 5) && Date.now() - s.over > 600000) {
          s.over = Date.now();
          if (settings.alert !== false) alert({ icon: 'washer', big: tr('Koniec'), text: KINDS[a.type].done });
        }
        // Pauza i przerwa w Wi-Fi nie kończą prania.
        if (info.mode === 'run') { s.on = true; s.left = info.left; } else if (/^(done|ready|off)$/.test(info.mode)) s.on = false;
      } catch (e) {
        failed = String(e.message || e);
        const s = seen[a.id];
        if (s && ++s.miss > 3) s.info = null; // po dłuższej ciszy stary czas wprowadzałby w błąd
      }
    }
  } catch (e) { failed = String(e.message || e); for (const id in seen) if (++seen[id].miss > 3) seen[id].info = null; }
  busy = false;
  publish();
  timer = setTimeout(poll, quick ? 60000 : failed ? 90000 : 120000);
}

module.exports = {
  start() { publish(); poll(); },
  async action() { refused = 0; await poll(); if (failed) throw new Error(failed); }
};
