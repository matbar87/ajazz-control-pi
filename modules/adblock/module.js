const base = String(settings.url || '').trim().replace(/\/+(admin\/?)?$/, ''), kind = settings.kind;
const minutes = Math.min(1440, Math.max(1, parseInt(settings.minutes) || 5));
let sid = store.get('sid') || '', state = null, fails = 0; // state: {on, end, percent, blocked}; end to koniec przerwy według time.mono()

async function call(method, path, body, again) {
  const headers = { 'Content-Type': 'application/json' };
  if (kind === 'adguard') headers.Authorization = 'Basic ' + bytes.b64(bytes.from(`${settings.user || ''}:${settings.password || ''}`));
  if (kind === 'pihole6' && sid) headers['X-FTL-SID'] = sid;
  const r = await http({ method, url: base + path, headers, body: body ? JSON.stringify(body) : '' });
  if (r.status === 401 && kind === 'pihole6' && !again) { await login(); return call(method, path, body, true); }
  if (r.status === 401 || r.status === 403) throw new Error('Hasło jest nieprawidłowe');
  if (r.status !== 200) throw new Error('Serwer odpowiedział błędem ' + r.status);
  try { return JSON.parse(r.body); } catch (e) { return null; }
}
async function login() { // sesję zapisujemy, bo Pi-hole pozwala tylko na kilka naraz
  if (!settings.password) throw new Error('Wpisz hasło do Pi-hole');
  const r = await http({ method: 'POST', url: base + '/api/auth', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ password: settings.password }) });
  if (r.status === 429) throw new Error('Pi-hole ma za dużo otwartych sesji. Spróbuj za kilka minut');
  const s = (JSON.parse(r.body) || {}).session || {};
  if (!s.valid) throw new Error('Hasło do Pi-hole jest nieprawidłowe');
  sid = s.sid || ''; store.set('sid', sid);
}
const v5 = q => call('GET', `/admin/api.php?${q}&auth=${encodeURIComponent(settings.password || '')}`);

async function read() {
  if (kind === 'adguard') {
    const s = await call('GET', '/control/status'), t = await call('GET', '/control/stats'), all = t.num_dns_queries;
    return { on: s.protection_enabled, left: s.protection_disabled_duration / 1000, blocked: t.num_blocked_filtering, percent: all ? t.num_blocked_filtering / all * 100 : 0 };
  }
  if (kind === 'pihole5') {
    const s = await v5('summaryRaw');
    if (!s || !s.status) throw new Error('Token do Pi-hole jest nieprawidłowy');
    return { on: s.status === 'enabled', left: state && !state.on && state.end ? (state.end - time.mono()) / 1000 : 0, blocked: s.ads_blocked_today, percent: s.ads_percentage_today };
  }
  const b = await call('GET', '/api/dns/blocking'), q = ((await call('GET', '/api/stats/summary')) || {}).queries || {};
  return { on: b.blocking === 'enabled', left: b.timer, blocked: q.blocked, percent: q.percent_blocked };
}
async function set(on, sec) {
  if (kind === 'adguard') await call('POST', '/control/protection', sec ? { enabled: on, duration: sec * 1000 } : { enabled: on });
  else if (kind === 'pihole6') await call('POST', '/api/dns/blocking', { blocking: on, timer: sec || null });
  else { const r = await v5(on ? 'enable' : 'disable=' + (sec || '')); if (!r || !r.status) throw new Error('Token do Pi-hole jest nieprawidłowy'); }
  state = Object.assign({}, state, { on, end: sec ? time.mono() + sec * 1000 : 0 });
  publish();
}
async function poll() {
  if (!base) return status('Wpisz adres serwera', false);
  try {
    const s = await read();
    state = { on: s.on, end: !s.on && s.left > 0 ? time.mono() + s.left * 1000 : 0, blocked: s.blocked || 0, percent: s.percent || 0 };
    fails = 0; publish(); status('Połączono');
  } catch (e) { status(String(e.message || e), false); if (++fails === 3) publish(); }
}
function publish() {
  if (!state) return;
  const left = state.end ? Math.max(0, Math.ceil((state.end - time.mono()) / 1000)) : 0, gone = fails >= 3;
  const time_ = left ? `${Math.floor(left / 60)}:${String(left % 60).padStart(2, '0')}` : '', pc = Math.round(state.percent || 0) + '%';
  entities.set([
    { id: 'blocking', name: 'Blokowanie reklam', label: 'Reklamy', kind: 'switch', icon: 'shield', link: 'Lokalnie', detail: 'ochrona', state: gone ? 'offline' : state.on ? 'on' : left ? 'info' : 'off', big: state.on ? '' : time_,
      status: gone ? 'Brak odpowiedzi' : state.on ? 'Reklamy zablokowane' : left ? 'Wyłączone jeszcze przez ' + time_ : 'Wyłączone',
      actions: [{ id: 'pause', label: `Wyłącz na ${minutes} min lub włącz` }, { id: 'toggle', label: 'Przełącz na stałe' }, { id: 'on', label: 'Włącz' }, { id: 'off', label: 'Wyłącz na stałe' }] },
    { id: 'percent', name: 'Zablokowane zapytania', label: 'Blokady', kind: 'value', icon: 'shield', link: 'Lokalnie', state: gone ? 'offline' : 'info', big: pc, status: `${pc}, razem ${state.blocked || 0}` }
  ]);
}

module.exports = {
  async start() {
    setInterval(() => { if (state && state.end) { if (time.mono() >= state.end) { state.end = 0; poll(); } else publish(); } }, 1000);
    for (;;) { await poll(); await sleep(15000); }
  },
  async action(id, what) {
    if (!state) throw new Error('Serwer jest niedostępny');
    if (what === 'pause') await (state.on ? set(false, minutes * 60) : set(true));
    else await set(what === 'toggle' ? !state.on : what === 'on');
  }
};
