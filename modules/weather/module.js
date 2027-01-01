const DAYS = ['niedziela', 'poniedziałek', 'wtorek', 'środa', 'czwartek', 'piątek', 'sobota'];
// Kody pogody WMO: najwyższy kod, ikona w dzień, opis, ikona w nocy.
const SKY = [[0, 'sun', 'Bezchmurnie', 'moon'], [1, 'sun-cloud', 'Prawie bezchmurnie', 'moon-cloud'], [2, 'sun-cloud', 'Częściowe zachmurzenie', 'moon-cloud'], [3, 'clouds', 'Pochmurno'],
  [48, 'fog', 'Mgła'], [55, 'drizzle', 'Mżawka'], [57, 'sleet', 'Marznąca mżawka'], [63, 'rain', 'Deszcz'], [65, 'downpour', 'Ulewa'], [67, 'sleet', 'Marznący deszcz'], [77, 'snowfall', 'Śnieg'],
  [81, 'showers', 'Przelotny deszcz', 'rain'], [82, 'downpour', 'Gwałtowna ulewa'], [86, 'snowfall', 'Przelotny śnieg'], [99, 'storm', 'Burza']];
const sky = (c, night) => { const s = SKY.find(s => c <= s[0]) || SKY[3]; return [s[0], night && s[3] || s[1], s[2]]; };
const deg = n => { const r = Math.round(n); return (r < 0 ? '−' + -r : r) + '°'; };
let place = store.get('place'), data = null, at = 0;

const get = async url => {
  const r = await http({ url, timeout: 20000 });
  if (r.status !== 200) throw new Error('Serwer pogody odpowiedział błędem ' + r.status);
  return JSON.parse(r.body);
};

// Miejscowość zapisujemy jako „nazwa, powiat, województwo”, bo wiele nazw się powtarza. Sama nazwa też działa.
const low = s => String(s || '').toLowerCase(), split = s => String(s || '').split(',').map(x => x.trim()).filter(Boolean);
const full = g => [g.name].concat([g.admin2, g.admin1, g.country_code === 'PL' ? '' : g.country].filter((x, i, a) => x && a.indexOf(x) === i)).join(', ');
async function places(text) {
  const [name, ...rest] = split(text);
  if (!name || name.length < 2) return [];
  const list = (await get('https://geocoding-api.open-meteo.com/v1/search?count=50&language=pl&name=' + encodeURIComponent(name))).results || [];
  return list.filter(g => rest.every(p => [g.admin1, g.admin2, g.admin3, g.admin4, g.country].some(a => low(a).startsWith(low(p)))));
}

async function refresh() {
  const city = String(settings.city || '').trim();
  if (!city) { entities.set([]); status('Wpisz miejscowość', false); return true; }
  try {
    if (!place || place.query !== city) {
      const g = (await places(city))[0];
      if (!g) { entities.set([]); status(`Nie znalazłem miejscowości „${city}”`, false); return true; }
      place = { query: city, name: g.name, region: g.admin1, lat: g.latitude, lon: g.longitude };
      store.set('place', place);
    }
    data = await get(`https://api.open-meteo.com/v1/forecast?latitude=${place.lat}&longitude=${place.lon}&timezone=auto&forecast_days=6` +
      '&current=temperature_2m,apparent_temperature,relative_humidity_2m,weather_code,wind_speed_10m,is_day' +
      '&daily=weather_code,temperature_2m_max,temperature_2m_min,precipitation_probability_max');
    at = Date.now();
    publish();
    return true;
  } catch (e) {
    status(String(e.message || e), false);
    if (Date.now() - at > 3 * 3600000) publish(true);
    return false;
  }
}

function publish(old) {
  if (!data) return entities.set([]);
  const c = data.current, d = data.daily, now = sky(c.weather_code, c.is_day === 0), out = [];
  const add = (id, name, label, icon, big, status) => out.push({ id, name, label, icon, big, status, kind: 'value', detail: place.name, link: 'Przez internet', state: old ? 'offline' : 'info', actions: [{ id: 'refresh', label: 'Odśwież' }] });
  add('now', 'Temperatura teraz', 'Teraz', now[1], deg(c.temperature_2m), `${deg(c.temperature_2m)}, ${now[2].toLowerCase()}`);
  add('sky', 'Niebo teraz', deg(c.temperature_2m), now[1], '', now[2]);
  add('feels', 'Temperatura odczuwalna', 'Odczuwal.', 'thermometer', deg(c.apparent_temperature), deg(c.apparent_temperature));
  add('wind', 'Wiatr', 'km/h', 'wind', String(Math.round(c.wind_speed_10m)), Math.round(c.wind_speed_10m) + ' km/h');
  add('humidity', 'Wilgotność', 'Wilgotność', 'drop', c.relative_humidity_2m + '%', c.relative_humidity_2m + '%');
  add('rain', 'Szansa deszczu dziś', 'Deszcz', 'rain', (d.precipitation_probability_max[0] || 0) + '%', (d.precipitation_probability_max[0] || 0) + '%');
  const items = [];
  d.time.forEach((t, i) => {
    const s = sky(d.weather_code[i]), wd = DAYS[new Date(t + 'T12:00:00Z').getUTCDay()], full = i === 0 ? 'Dziś' : i === 1 ? 'Jutro' : wd[0].toUpperCase() + wd.slice(1);
    const range = `${deg(d.temperature_2m_min[i])} / ${deg(d.temperature_2m_max[i])}`, text = `${s[2]}, ${range}`;
    const which = i < 2 ? full : 'Za ' + i + ' dni';
    add('day' + i, `${which}: temperatura`, full, s[1], deg(d.temperature_2m_max[i]), text);
    add('sky' + i, `${which}: niebo`, full, s[1], '', text);
    items.push({ icon: s[1], big: range, label: full });
  });
  entities.set(out);
  boards.set('forecast', 'Pogoda', { title: `${place.name}: ${deg(c.temperature_2m)}, ${now[2].toLowerCase()}`, items, note: `Stan z godziny ${c.time.slice(11, 16)}. Dane: Open-Meteo` });
  if (!old) status(`${place.name}${place.region ? ', ' + place.region : ''}: ${deg(c.temperature_2m)}`);
}

module.exports = {
  async suggest(field, text) {
    if (text.length < 2) return null;
    return [...new Set((await places(text)).map(full))].slice(0, 12).map(v => { const [name, ...rest] = split(v); return { value: v, label: name, note: rest.join(', ') }; });
  },
  async start() { for (;;) await sleep(await refresh() ? 900000 : 60000); },
  async action() { if (!await refresh()) throw new Error('Nie udało się odświeżyć pogody'); }
};
