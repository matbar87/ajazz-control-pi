// Dni liczymy jako numery od 1970 roku, bez godzin, żeby zmiana czasu niczego nie przesuwała.
const DAY = 86400000, WEEK = ['niedziela', 'poniedziałek', 'wtorek', 'środa', 'czwartek', 'piątek', 'sobota'], WD = ['SU', 'MO', 'TU', 'WE', 'TH', 'FR', 'SA'];
const SHORT = ['nd.', 'pn.', 'wt.', 'śr.', 'czw.', 'pt.', 'sob.'], plain = s => s.toLowerCase().replace(/[ąćęłńóśźż]/g, c => 'acelnoszz'['ąćęłńóśźż'.indexOf(c)]);
const day = (y, m, d) => { const t = Date.UTC(y, m - 1, d), x = new Date(t); return x.getUTCMonth() === m - 1 && x.getUTCDate() === d ? t / DAY : NaN; };
const now = () => { const p = time.parts(Date.now(), ''); return { today: day(p.year, p.month, p.day), year: p.year, hour: p.hour }; };
const wday = n => (n + 4) % 7;
// Kolory pojemników według krajowego systemu segregacji.
const COLORS = [[/papier|makulat/, '#1565c0'], [/szkl/, '#2e7d32'], [/plast|metal|tworzyw/, '#f2c200'], [/bio|kuchen|trawa|zielon/, '#6d4c2f'], [/zmiesz|komunal|resztk|pozosta/, '#3a3f45'], [/gabaryt|wielkogab/, '#7e57c2'], [/popio/, '#8d8d8d'], [/choink/, '#2e7d32']];
const color = name => (COLORS.find(c => c[0].test(plain(name))) || [0, ''])[1];
const cal = { items: [], error: '' };

// Wiersz terminów → funkcja, która podaje pierwszy termin nie wcześniejszy niż dany dzień.
function rule(text) {
  // Termin → funkcja, która dla danego dnia podaje najbliższą taką datę. Rok zgadujemy przy każdym pytaniu,
  // bo tuż po włączeniu panelu zegar pokazuje jeszcze dawną datę.
  const one = s => {
    const iso = /^(\d{4})-(\d\d)-(\d\d)$/.exec(s), m = /^(\d{1,2})\.(\d{1,2})\.?(\d{4})?$/.exec(s);
    const at = iso ? day(+iso[1], +iso[2], +iso[3]) : m && m[3] ? day(+m[3], +m[2], +m[1]) : NaN;
    if (at >= 0) return { at, next: d => at >= d ? at : undefined };
    if (iso || !m || m[3] || !(day(2028, +m[2], +m[1]) >= 0)) return null;
    return { next: d => { const y = new Date(d * DAY).getUTCFullYear(); return [0, 1, 2, 3, 4].map(i => day(y + i, +m[2], +m[1])).find(x => x >= d); } };
  };
  const every = /^co\s+(?:(\d+)\s+)?(dni|dzień|tydzień|tygodnie|tygodni)\s+od\s+([\d.-]+)$/i.exec(text);
  if (every) {
    const n = +(every[1] || 1) * (/^ty/i.test(every[2]) ? 7 : 1), from = (one(every[3]) || {}).at; // bez roku nie wiadomo, który to tydzień
    return n > 0 && from >= 0 ? d => d <= from ? from : from + Math.ceil((d - from) / n) * n : null;
  }
  const days = text.split(/[,;\s]+/).filter(Boolean), names = days.map(x => WEEK.findIndex(w => plain(w) === plain(x).replace(/^(sobote|srode|niedziele)$/, k => ({ sobote: 'sobota', srode: 'sroda', niedziele: 'niedziela' })[k])));
  if (days.length && names.every(x => x >= 0)) return d => { while (!names.includes(wday(d))) d++; return d; };
  const list = days.map(one);
  return list.length && list.every(Boolean) ? d => list.map(x => x.next(d)).filter(x => x >= 0).sort((a, b) => a - b)[0] : null;
}
const plan = [], bad = [];
for (const l of String(settings.plan || '').split('\n').map(x => x.trim()).filter(Boolean)) {
  const [name, ...rest] = l.split('|'), f = rule(rest.join('|').trim());
  if (f && name.trim()) plan.push({ name: name.trim(), next: f }); else bad.push(name.trim());
}

async function load() {
  const url = String(settings.url || '').trim().replace(/^webcals?:/i, 'https:');
  if (!url) return;
  try {
    const r = await http({ url, timeout: 20000 });
    if (r.status !== 200 || r.body.indexOf('BEGIN:VCALENDAR') < 0) throw new Error('Pod tym adresem nie ma kalendarza iCal');
    const by = {}, today = now().today;
    for (const b of r.body.replace(/\r?\n[ \t]/g, '').split('BEGIN:VEVENT').slice(1)) {
      const f = k => { const m = new RegExp(`^${k}(?:;[^:\\n]*)?:(.*)$`, 'm').exec(b); return m ? m[1].trim() : ''; };
      const at = /^(\d{4})(\d\d)(\d\d)(?:T(\d\d)(\d\d)(\d\d)(Z?))?/.exec(f('DTSTART')), name = f('SUMMARY').replace(/\\([,;\\])/g, '$1');
      if (!at || !name) continue;
      let first = day(+at[1], +at[2], +at[3]);
      if (at[7]) { const p = time.parts(Date.UTC(+at[1], +at[2] - 1, +at[3], +at[4], +at[5]), ''); first = day(p.year, p.month, p.day); }
      const days = by[name] = by[name] || [], q = f('RRULE');
      if (!q) { days.push(first); continue; }
      const r2 = Object.fromEntries(q.split(';').map(x => x.split('='))), step = +r2.INTERVAL || 1, u = /^(\d{4})(\d\d)(\d\d)/.exec(r2.UNTIL || ''), last = u ? day(+u[1], +u[2], +u[3]) : Infinity;
      if (r2.FREQ !== 'WEEKLY' && r2.FREQ !== 'DAILY') throw new Error('Kalendarz używa powtórzeń, których moduł nie zna. Wpisz terminy ręcznie');
      const skip = (b.match(/^EXDATE.*:(.*)$/gm) || []).flatMap(x => x.match(/\d{8}/g) || []).map(x => day(+x.slice(0, 4), +x.slice(4, 6), +x.slice(6))), wd = r2.BYDAY && r2.FREQ === 'WEEKLY' ? r2.BYDAY.split(',').map(x => WD.indexOf(x)) : [wday(first)];
      let left = +r2.COUNT || Infinity;
      const monday = first - (wday(first) + 6) % 7;
      for (let d = first; d <= Math.min(last, today + 400) && left > 0; d++) {
        const hit = r2.FREQ === 'DAILY' ? (d - first) % step === 0 : Math.floor((d - monday) / 7) % step === 0 && wd.includes(wday(d));
        if (hit) { left--; if (!skip.includes(d)) days.push(d); }
      }
    }
    cal.items = Object.keys(by).map(name => { const list = by[name].sort((a, b) => a - b); return { name, next: d => list.find(x => x >= d) }; });
    cal.error = '';
  } catch (e) { cal.error = String(e.message || e); }
}

const word = (d, t) => d === t ? 'dziś' : d === t + 1 ? 'jutro' : d < t + 7 ? WEEK[wday(d)] : (x => `${SHORT[wday(d)]} ${x.getUTCDate()}.${String(x.getUTCMonth() + 1).padStart(2, '0')}`)(new Date(d * DAY));
const cap = s => s[0].toUpperCase() + s.slice(1);
let shown = '';
function tick() {
  const { today: t, hour } = now(), list = plan.concat(cal.items.filter(c => !plan.some(p => p.name === c.name))).map(p => ({ name: p.name, at: p.next(t) })).filter(p => p.at !== undefined).sort((a, b) => a.at - b.at);
  const rows = [], big = d => d - t < 2 ? '' : d - t < 100 ? d - t + ' dni' : '';
  if (list.length) {
    const at = list[0].at, same = list.filter(x => x.at === at).map(x => x.name);
    rows.push({ id: 'next', name: 'Najbliższy wywóz', label: at - t < 2 ? cap(word(at, t)) : same[0], kind: 'value', icon: 'trash', state: at - t < 2 ? 'on' : 'info', color: color(same[0]), big: big(at), status: `${cap(word(at, t))}: ${same.join(', ')}` });
  }
  for (const x of list) rows.push({ id: 'k.' + x.name, name: x.name, kind: 'value', icon: 'trash', detail: 'wywóz', state: x.at - t < 2 ? 'on' : 'info', color: color(x.name), big: big(x.at), status: cap(word(x.at, t)) });
  const s = JSON.stringify(rows);
  if (s !== shown) { shown = s; entities.set(rows); }
  status(bad.length ? 'Nie rozumiem terminów: ' + bad.join(', ') : cal.error || (list.length ? `Najbliższy wywóz: ${word(list[0].at, t)}` : 'Wpisz terminy wywozu'), !bad.length && !cal.error && list.length > 0);
  const due = list.filter(x => x.at === t + 1).map(x => x.name);
  if (settings.hour && hour >= +settings.hour && due.length && store.get('told') !== t) { store.set('told', t); alert({ icon: 'trash', big: 'Jutro', text: 'Wystaw: ' + due.join(', ') }); }
}

module.exports = {
  suggest(field, text) {
    const has = s => plain(s).includes(plain(text));
    if (field === 'plan.0') return ['Papier', 'Szkło', 'Plastik i metale', 'Bio', 'Zmieszane', 'Gabaryty', 'Popiół', 'Elektrośmieci', 'Choinki'].filter(has).map(value => ({ value }));
    const p = time.parts(Date.now(), ''), today = `${p.day}.${String(p.month).padStart(2, '0')}.${p.year}`;
    return [{ value: 'co 14 dni od ' + today, note: 'zmień datę na dzień jednego z wywozów' }, { value: 'co 28 dni od ' + today, note: 'zmień datę na dzień jednego z wywozów' }].concat(WEEK.slice(1).concat(WEEK[0]).map(value => ({ value, note: 'w każdym tygodniu' }))).filter(x => has(x.value));
  },
  async start() {
    tick(); setInterval(tick, 20000);
    for (;;) { await load(); tick(); await sleep(cal.error ? 900000 : 12 * 3600000); }
  }
};
