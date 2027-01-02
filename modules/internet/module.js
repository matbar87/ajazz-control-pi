// Dwa niezależne serwery, żeby awaria jednego nie wyglądała na brak internetu.
const HOSTS = ['https://www.gstatic.com/generate_204', 'https://one.one.one.one/cdn-cgi/trace'];
let up = null, ms = 0, since = 0, why = '', fails = 0, checked = 0, shown = '';
const day = () => { const p = time.parts(Date.now(), ''); return `${p.year}-${p.month}-${p.day}`; };
let log_ = store.get('log') || { day: '', n: 0, sec: 0 }; // przerwy z dzisiaj
const clock = t => { const p = time.parts(t, ''); return `${p.hour}:${String(p.minute).padStart(2, '0')}`; };
const long = s => s < 60 ? tr('poniżej minuty') : s < 3600 ? `${Math.round(s / 60)} min` : `${Math.floor(s / 3600)} h ${Math.round(s % 3600 / 60)} min`;

async function probe(url) { // pierwsze zapytanie zestawia połączenie, a czas mierzy drugie, na gotowym
  await http({ url, timeout: 6000 });
  const from = time.mono();
  await http({ url, timeout: 6000 });
  return Math.max(time.mono() - from, 1);
}
async function check() {
  let t = 0;
  for (const h of HOSTS) { try { t = await probe(h); break; } catch (e) { /* może odpowie drugi */ } }
  checked = time.mono();
  if (t) {
    fails = 0; ms = ms ? Math.round(ms * 0.6 + t * 0.4) : Math.round(t); why = '';
    if (up === false) { const s = Math.round((time.mono() - since) / 1000); if (log_.day !== day()) log_ = { day: day(), n: 1, sec: 0 }; log_.sec += s; log_.last = `${clock(Date.now() - s * 1000)}–${clock(Date.now())}`; store.set('log', log_); }
    if (up !== true) { up = true; since = time.mono(); }
    return;
  }
  if (++fails < 2) return; // pojedyncze potknięcie to jeszcze nie awaria
  const ip = net.gateway(), router = ip && (await net.alive(ip)).state !== 'down';
  why = !ip ? tr('Panel nie ma połączenia z Wi‑Fi') : router ? tr('Router działa, ale internetu nie ma') : tr('Router nie odpowiada');
  if (up === false) return;
  const was = up; up = false; since = time.mono(); ms = 0;
  if (log_.day !== day()) log_ = { day: day(), n: 0, sec: 0 };
  log_.n++; store.set('log', log_);
  if (was && settings.alert) alert({ icon: 'globe', big: tr('Awaria'), text: tr('Nie ma internetu') });
}
function publish() {
  const t = log_.day === day() ? log_ : { n: 0, sec: 0 }, sec = t.sec + (up === false ? (time.mono() - since) / 1000 : 0);
  const rows = [
    { id: 'net', name: 'Internet', label: up === false ? tr('Brak internetu') : 'Internet', kind: 'value', icon: up === false ? 'alert' : 'globe', detail: tr('połączenie'), state: up === null ? 'offline' : 'info', color: up === false ? '#A3211B' : '', big: up ? ms + ' ms' : '',
      status: up === null ? tr('Sprawdzam') : up ? tr`Działa, odpowiedź po ${ms} ms` : why,
      when: [{ id: 'down', label: tr('Internet przestanie działać'), on: up === false }, { id: 'up', label: tr('Internet wróci'), on: up === true }] },
    { id: 'cuts', of: 'net', part: tr('Przerwy dziś'), name: tr('Internet: przerwy dziś'), label: tr('Przerwy'), kind: 'value', icon: 'clock', detail: tr('odczyt'), state: 'info', big: String(t.n), status: !t.n ? tr('Dziś bez przerw') : tr`Przerwy: ${t.n}, razem ${long(sec)}` + (t.last ? tr(', ostatnia ') + t.last : '') }
  ];
  const s = JSON.stringify(rows);
  if (s !== shown) { shown = s; entities.set(rows); }
  if (up !== null) status(rows[0].status, up);
}
module.exports = {
  async start() {
    status(tr('Sprawdzam połączenie'), 'busy'); publish();
    for (;;) {
      await check(); publish();
      await sleep(up && !fails ? 60000 : 10000);
    }
  }
};
