// Dzień to numer od 1970 roku. Zrobione zadania i serie przetrwają ponowne uruchomienie panelu.
const DAY = 86400000, plain = s => s.toLowerCase().replace(/[ąćęłńóśźż]/g, c => 'acelnoszz'['ąćęłńóśźż'.indexOf(c)]);
const WEEK = [/^(nd|nie|su)/, /^(pn|pon|mo)/, /^(wt|tu)/, /^(sr|we)/, /^(cz|th)/, /^(pt|pia|fr)/, /^(so|sb|sa)/];
const ICONS = [[/lek|tablet|witamin|antybiot|pill|medic|vitamin/, 'pill'], [/zab|zeb|teeth|tooth|brush/, 'tooth'], [/pies|psa|spacer|kot|karm|dog|cat|walk|feed|pet/, 'paw'], [/smiec|trash|bin/, 'trash'], [/kwiat|podl|rosl|plant|water/, 'leaf'], [/lozk|spac|bed|sleep/, 'moon'], [/czyt|lekcj|zadani|szkol|nauk|homework|read|school|study/, 'list'], [/cwicz|sport|bieg|exercis|run|gym/, 'heart'], [/pran|laundry/, 'washer'], [/odkurz|sprzat|vacuum|clean/, 'vacuum']];
function days(text) { // null, gdy nie wiadomo, o które dni chodzi
  const t = plain(text || '');
  if (!t || /codzien|every ?day|daily/.test(t)) return [0, 1, 2, 3, 4, 5, 6];
  const out = new Set();
  for (const w of t.replace(/dni robocz\w*|weekdays?/g, 'pn-pt').replace(/weekend\w*/g, 'so,nd').split(/[,;\s]+/).filter(Boolean)) {
    const [a, b] = w.split(/[-–]/).map(x => WEEK.findIndex(r => r.test(x)));
    if (a < 0 || b < 0) return null;
    for (let i = a; ; i = (i + 1) % 7) { out.add(i); if (b === undefined || i === b) break; }
  }
  return out.size ? [...out] : null;
}
const list = [], bad = [];
for (const l of String(settings.tasks || '').split('\n')) {
  const [name, on, at] = l.split('|').map(x => x.trim());
  if (!name || list.some(x => x.name === name)) continue;
  const d = days(on), h = /^(\d{1,2})(?:[:.](\d\d))?$/.exec(at || '');
  if (!d || at && !(h && +h[1] < 24 && +(h[2] || 0) < 60)) { bad.push(name); continue; }
  list.push({ id: 't.' + name, name, days: d, at: h ? +h[1] * 60 + +(h[2] || 0) : -1, icon: (ICONS.find(x => x[0].test(plain(name))) || [0, 'list'])[1] });
}
const now = () => { const p = time.parts(Date.now(), ''); return { n: Date.UTC(p.year, p.month - 1, p.day) / DAY, min: p.hour * 60 + p.minute, wday: p.weekday, ok: p.year > 2025 }; };
// Zapis zadania: last to ostatni zrobiony dzień, n to seria, back to stan sprzed dzisiejszego naciśnięcia.
const log_ = store.get('log') || {};
const before = (x, n) => { do n--; while (!x.days.includes((n + 4) % 7)); return n; }; // poprzedni dzień, w którym zadanie wypadało
const due = (x, t) => x.days.includes(t.wday), done = (x, t) => (log_[x.name] || {}).last === t.n;
const streak = (x, t) => { const s = log_[x.name]; return s && s.last >= before(x, t.n) ? s.n : 0; };
function mark(x, on) {
  const t = now(), s = log_[x.name] || { last: 0, n: 0 };
  if (on === done(x, t)) return;
  if (on) log_[x.name] = { last: t.n, n: s.last >= before(x, t.n) ? s.n + 1 : 1, back: { last: s.last, n: s.n } };
  else log_[x.name] = Object.assign({ last: 0, n: 0 }, s.back);
  for (const k in log_) if (!list.some(y => y.name === k)) delete log_[k];
  store.set('log', log_);
}
let shown = '';
function tick() {
  const t = now(), today = list.filter(x => due(x, t) || done(x, t)), ready = today.filter(x => done(x, t)).length, left = today.length - ready, rows = [];
  if (list.length) rows.push({ id: 'all', name: tr('Zadania na dziś'), label: !today.length ? tr('Dziś wolne') : left ? tr('Zadania') : tr('Zrobione'), kind: 'checklist', icon: left ? 'list' : 'check', detail: tr('lista'), state: !today.length ? 'off' : left ? 'info' : 'on', color: today.length && !left ? '#1E7B34' : '', big: today.length && left ? `${ready}/${today.length}` : '',
    status: !today.length ? tr('Dziś nic nie wypada') : left ? tr`Zrobione ${ready} z ${today.length}` : tr('Wszystko zrobione'),
    checks: today.map(x => ({ id: x.id, name: x.name, done: done(x, t) })), when: [{ id: 'all', label: tr('Wszystko będzie zrobione'), on: today.length > 0 && !left }] });
  for (const x of list) {
    const on = done(x, t), n = streak(x, t), row = n > 1 ? tr`, ${n} z rzędu` : '';
    rows.push({ id: x.id, of: 'all', part: x.name, name: x.name, kind: 'switch', detail: tr('zadanie'), icon: on ? 'check' : x.icon, state: on ? 'on' : due(x, t) ? 'info' : 'off', color: on ? '#1E7B34' : '',
      status: (on ? tr('Zrobione') : due(x, t) ? tr('Do zrobienia') : tr('Dziś nie wypada')) + row, when: [{ id: 'done', label: tr('Zostanie zrobione'), on }], actions: [{ id: 'toggle', label: tr('Zrobione lub cofnij') }, { id: 'done', label: tr('Zrobione') }] });
  }
  const s = JSON.stringify(rows);
  if (s !== shown) { shown = s; entities.set(rows); }
  status(bad.length ? tr('Popraw dni albo godzinę: ') + bad.join(', ') : !list.length ? tr('Dodaj pierwsze zadanie') : rows[0].status, !bad.length && list.length > 0);
  const told = store.get('told') || {}, late = t.ok ? today.filter(x => x.at >= 0 && !done(x, t) && t.min >= x.at && t.min < x.at + 60 && told[x.name] !== t.n) : []; // spóźnione o godzinę już nie przypomina
  if (!late.length) return;
  const keep = {}; for (const k in told) if (told[k] === t.n) keep[k] = t.n;
  for (const x of late) keep[x.name] = t.n;
  store.set('told', keep);
  alert({ icon: late[0].icon, big: '', text: late.map(x => x.name).join(', ') });
}
module.exports = {
  suggest(field, text) {
    const has = s => plain(s).includes(plain(text));
    if (field === 'tasks.1') return [tr('codziennie'), tr('dni robocze'), tr('weekend'), tr('pn, śr, pt')].filter(has).map(value => ({ value }));
    return [tr('Leki'), tr('Witaminy'), tr('Zęby'), tr('Pies'), tr('Kot'), tr('Lekcje'), tr('Czytanie'), tr('Kwiaty'), tr('Ćwiczenia')].filter(has).map(value => ({ value }));
  },
  start() { tick(); setInterval(tick, 20000); },
  action(id, what, value) {
    if (id === 'all' && what === 'clear') for (const x of list) mark(x, false);
    const x = list.find(y => y.id === (id === 'all' ? value : id));
    if (x) mark(x, what === 'done' || !done(x, now()));
    tick();
  }
};
