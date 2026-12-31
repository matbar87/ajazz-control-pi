const API = 'https://api.gios.gov.pl/pjp-api/v1/rest', LIST = 'Lista stacji pomiarowych';
const COLORS = { 'Bardzo dobry': '#1f9d55', Dobry: '#7ab317', Umiarkowany: '#e6b800', Dostateczny: '#e67e00', 'Zły': '#c62828', 'Bardzo zły': '#7b1fa2' };
const SHORT = { 'Bardzo dobry': 'B. dobre', Dobry: 'Dobre', Umiarkowany: 'Średnie', Dostateczny: 'Takie sobie', 'Zły': 'Złe', 'Bardzo zły': 'B. złe' };
const get = async url => {
  const r = await http({ url, timeout: 20000 });
  if (r.status !== 200) throw new Error((url.startsWith(API) ? 'GIOŚ' : 'Wyszukiwarka miejscowości') + ' nie odpowiada, kod ' + r.status);
  return JSON.parse(r.body);
};
const far = (a, b) => { const r = Math.PI / 180, x = (b.lon - a.lon) * r * Math.cos((a.lat + b.lat) / 2 * r), y = (b.lat - a.lat) * r; return Math.sqrt(x * x + y * y) * 6371; };

async function nearest() {
  const city = String(settings.city || '').trim(), want = String(settings.station || '').trim().toLowerCase();
  const g = await get('https://geocoding-api.open-meteo.com/v1/search?count=5&language=pl&name=' + encodeURIComponent(city));
  const p = (g.results || []).find(x => x.country_code === 'PL');
  if (!p) throw Object.assign(new Error('Nie znam takiej miejscowości w Polsce'), { final: true });
  const here = { lat: p.latitude, lon: p.longitude };
  let all = [], pages = 1;
  for (let i = 0; i < pages && i < 10; i++) { const j = await get(`${API}/station/findAll?page=${i}&size=500`); all = all.concat(j[LIST] || []); pages = +j.totalPages || 1; }
  all = all.map(s => ({ id: s['Identyfikator stacji'], name: s['Nazwa stacji'], km: far(here, { lat: +s['WGS84 φ N'], lon: +s['WGS84 λ E'] }) })).filter(s => s.km >= 0).sort((a, b) => a.km - b.km);
  if (want) {
    const s = all.find(x => x.name.toLowerCase().includes(want));
    if (!s) throw Object.assign(new Error('Nie ma stacji o takiej nazwie. Najbliższe: ' + all.slice(0, 3).map(x => x.name).join('; ')), { final: true });
    return [s];
  }
  return all.slice(0, 6);
}
async function read(s) {
  const q = (await get(`${API}/aqindex/getIndex/${s.id}`)).AqIndex || {}, out = { index: q['Status indeksu ogólnego dla stacji pomiarowej'] ? q['Nazwa kategorii indeksu'] : '', values: {} };
  s.sensors = s.sensors || (await get(`${API}/station/sensors/${s.id}`))['Lista stanowisk pomiarowych dla podanej stacji'] || [];
  for (const k of ['PM10', 'PM2.5']) {
    for (const x of s.sensors.filter(y => y['Wskaźnik - wzór'] === k)) {
      try {
        const d = ((await get(`${API}/data/getData/${x['Identyfikator stanowiska']}`))['Lista danych pomiarowych'] || []).slice(0, 6).find(y => y['Wartość'] != null);
        if (d) { out.values[k] = { v: d['Wartość'], index: q['Nazwa kategorii indeksu dla wskażnika ' + k] || '' }; break; }
      } catch (e) { /* stanowisko ręczne nie ma bieżących danych */ }
    }
  }
  return out;
}
function publish(s, d) {
  const rows = [{ id: 'index', name: 'Jakość powietrza', label: SHORT[d.index] || 'Powietrze', kind: 'value', icon: 'leaf', detail: s.name, state: 'info', color: COLORS[d.index] || '', status: d.index ? d.index.toLowerCase() : 'Stacja nie podaje indeksu' }];
  for (const k in d.values) { const x = d.values[k], v = String(Math.round(x.v)); rows.push({ id: k.toLowerCase().replace('.', ''), name: 'Pył ' + k.replace('.', ','), label: k.replace('.', ','), kind: 'value', icon: 'leaf', detail: s.name, state: 'info', color: COLORS[x.index] || '', big: v, status: `${v} µg/m³${x.index ? ', ' + x.index.toLowerCase() : ''}` }); }
  entities.set(rows);
}

module.exports = {
  async start() {
    if (!settings.city) return status('Wpisz miejscowość', false);
    let list = null, good = 0;
    for (;;) {
      let wait = 30;
      try {
        list = list || await nearest();
        let done = false;
        for (const s of list) { // najbliższa stacja może mierzyć tylko jeden składnik albo mieć awarię
          const d = await read(s);
          if (!d.index && !Object.keys(d.values).length) continue;
          publish(s, d); status(`Stacja: ${s.name}, ${Math.round(s.km)} km`); good = time.mono(); done = true; list = [s].concat(list.filter(x => x !== s));
          break;
        }
        if (!done) throw new Error('Stacje w pobliżu nie podają teraz danych');
      } catch (e) {
        status(String(e.message || e), false);
        if (e.final) return;
        if (!good || time.mono() - good > 3 * 3600000) entities.set([{ id: 'index', name: 'Jakość powietrza', kind: 'value', icon: 'leaf', state: 'offline', status: 'Brak danych' }]);
        wait = good ? 5 : 0.5; // po włączeniu panelu sieć i zegar dopiero wstają
      }
      await sleep(wait * 60000);
    }
  }
};
