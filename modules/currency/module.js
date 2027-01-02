// Tabela A Narodowego Banku Polskiego: kurs średni z dwóch ostatnich dni roboczych.
const codes = [...new Set(String(settings.codes || '').toUpperCase().split(/[\n,;]+/).map(x => x.trim().slice(0, 3)).filter(x => /^[A-Z]{3}$/.test(x)))];
let last = store.get('last'); // kurs jest ważny do następnego dnia, więc widać go od razu po włączeniu
const rate = v => num(v.toFixed(v < 10 ? 4 : 2)), short = v => num(v.toFixed(2));
function publish(error) {
  const rows = [], lost = [];
  for (const c of codes) {
    const r = last && last.rates[c];
    if (!r) { if (last) lost.push(c); rows.push({ id: c, name: c, kind: 'value', icon: 'coins', state: 'offline', status: last ? tr('NBP nie podaje kursu tej waluty') : error || tr('Czekam na odpowiedź') }); continue; }
    const n = r.now < 0.1 ? 100 : 1, d = r.was ? (r.now / r.was - 1) * 100 : 0, far = Math.abs(d) < 0.005;
    rows.push({ id: c, name: r.name ? `${c}, ${r.name}` : c, label: (n > 1 ? n + ' ' : '') + c, kind: 'value', icon: 'coins', detail: tr('kurs średni NBP'), link: tr('Przez internet'), state: 'info', big: short(r.now * n),
      status: tr`${n} ${c} = ${rate(r.now * n)} zł` + ', ' + (far ? tr('bez zmian') : (d > 0 ? tr('wzrost o ') : tr('spadek o ')) + num(Math.abs(d).toFixed(2)) + '%') });
  }
  entities.set(rows);
  const day = last && /^(\d+)-(\d+)-(\d+)$/.exec(last.day);
  status(!codes.length ? tr('Dodaj walutę') : error || (lost.length ? tr('NBP nie podaje kursu: ') + lost.join(', ') : day ? tr('Kursy z dnia ') + dayMonth(+day[3], +day[2]) : tr('Czekam na odpowiedź')), codes.length > 0 && !error && !lost.length);
}
async function load() {
  const r = await http({ url: 'https://api.nbp.pl/api/exchangerates/tables/A/last/2/?format=json', headers: { Accept: 'application/json' }, timeout: 20000 });
  if (r.status !== 200) throw new Error(tr('NBP odpowiada błędem ') + r.status);
  const t = JSON.parse(r.body), now = t[t.length - 1], was = t.length > 1 ? t[0] : { rates: [] }, rates = {};
  for (const x of now.rates) rates[x.code] = { name: x.currency, now: x.mid, was: (was.rates.find(y => y.code === x.code) || {}).mid };
  if (!last || last.day !== now.effectiveDate) store.set('last', { day: now.effectiveDate, rates });
  last = { day: now.effectiveDate, rates };
}
module.exports = {
  suggest(field, text) {
    const q = text.toLowerCase(), all = last ? Object.keys(last.rates).map(c => ({ value: c, note: last.rates[c].name })) : ['EUR', 'USD', 'GBP', 'CHF', 'CZK', 'NOK', 'SEK', 'DKK', 'UAH', 'JPY'].map(value => ({ value }));
    return all.filter(x => (x.value + ' ' + (x.note || '')).toLowerCase().includes(q)).slice(0, 40);
  },
  async start() {
    publish();
    for (;;) {
      let bad = '';
      try { await load(); } catch (e) { bad = String(e.message || e); }
      publish(bad);
      await sleep(bad ? 300000 : 3600000);
    }
  }
};
