const DAYS = [tr('niedziela'), tr('poniedziałek'), tr('wtorek'), tr('środa'), tr('czwartek'), tr('piątek'), tr('sobota')];
// Kody pogody WMO: najwyższy kod, ikona w dzień, opis, ikona w nocy.
const SKY = [[0, 'sun', tr('Bezchmurnie'), 'moon'], [1, 'sun-cloud', tr('Prawie bezchmurnie'), 'moon-cloud'], [2, 'sun-cloud', tr('Częściowe zachmurzenie'), 'moon-cloud'], [3, 'clouds', tr('Pochmurno')],
  [48, 'fog', tr('Mgła')], [55, 'drizzle', tr('Mżawka')], [57, 'sleet', tr('Marznąca mżawka')], [63, 'rain', tr('Deszcz')], [65, 'downpour', tr('Ulewa')], [67, 'sleet', tr('Marznący deszcz')], [77, 'snowfall', tr('Śnieg')],
  [81, 'showers', tr('Przelotny deszcz'), 'rain'], [82, 'downpour', tr('Gwałtowna ulewa')], [86, 'snowfall', tr('Przelotny śnieg')], [99, 'storm', tr('Burza')]];
const sky = (c, night) => { const s = SKY.find(s => c <= s[0]) || SKY[3]; return [s[0], night && s[3] || s[1], s[2]]; };
const deg = n => { const r = Math.round(n); return (r < 0 ? '−' + -r : r) + '°'; };
let place = store.get('place'), data = null, at = 0;

const get = async url => {
  const r = await http({ url, timeout: 20000 });
  if (r.status !== 200) throw new Error(tr('Serwer pogody odpowiedział błędem ') + r.status);
  return JSON.parse(r.body);
};

// Miejscowość zapisujemy jako „nazwa, powiat, województwo”, bo wiele nazw się powtarza. Sama nazwa też działa.
const low = s => String(s || '').toLowerCase(), split = s => String(s || '').split(',').map(x => x.trim()).filter(Boolean);
const full = g => [g.name].concat([g.admin2, g.admin1, g.country_code === 'PL' ? '' : g.country].filter((x, i, a) => x && a.indexOf(x) === i)).join(', ');
async function places(text) {
  const [name, ...rest] = split(text);
  if (!name || name.length < 2) return [];
  for (const l of lang === 'pl' ? ['pl', 'en'] : ['en', 'pl']) { // miejscowość mogła zostać zapisana w drugim języku
    const list = ((await get(`https://geocoding-api.open-meteo.com/v1/search?count=50&language=${l}&name=` + encodeURIComponent(name))).results || [])
      .filter(g => rest.every(p => [g.admin1, g.admin2, g.admin3, g.admin4, g.country].some(a => low(a).startsWith(low(p)))));
    if (list.length || !rest.length) return list;
  }
  return [];
}

async function refresh() {
  const city = String(settings.city || '').trim();
  if (!city) { entities.set([]); status(tr('Wpisz miejscowość'), false); return true; }
  try {
    if (!place || place.query !== city) {
      const g = (await places(city))[0];
      if (!g) { entities.set([]); status(tr`Nie znalazłem miejscowości „${city}”`, false); return true; }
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
  const add = (id, name, label, icon, big, status, more) => out.push({ id, of: id === 'now' ? undefined : 'now', name, label, icon, big, status, kind: 'value', detail: place.name, link: tr('Przez internet'), state: old ? 'offline' : 'info', actions: [{ id: 'refresh', label: tr('Odśwież') }], ...more });
  add('now', tr('Temperatura teraz'), tr('Teraz'), now[1], deg(c.temperature_2m), `${deg(c.temperature_2m)}, ${now[2].toLowerCase()}`);
  const items = [], skies = [];
  d.time.forEach((t, i) => {
    const s = sky(d.weather_code[i]), day = DAYS[new Date(t + 'T12:00:00Z').getUTCDay()], wd = day.length > 10 ? day.slice(0, 7) + '.' : day, full = i === 0 ? tr('Dziś') : i === 1 ? tr('Jutro') : wd[0].toUpperCase() + wd.slice(1);
    const range = `${deg(d.temperature_2m_min[i])} / ${deg(d.temperature_2m_max[i])}`, text = `${s[2]}, ${range}`;
    const which = i < 2 ? full : tr('Za ') + i + tr(' dni');
    add('day' + i, `${which}: temperatura`, full, s[1], deg(d.temperature_2m_max[i]), text);
    skies.push(['sky' + i, `${which}: niebo`, full, s[1], '', text, { skip: true }]); // na ekranie sterowania ikonę nieba mają już temperatury
    items.push({ icon: s[1], big: range, label: full });
  });
  add('feels', tr('Temperatura odczuwalna'), tr('Odczuwal.'), 'thermometer', deg(c.apparent_temperature), deg(c.apparent_temperature));
  add('wind', tr('Wiatr'), 'km/h', 'wind', String(Math.round(c.wind_speed_10m)), Math.round(c.wind_speed_10m) + ' km/h');
  add('humidity', tr('Wilgotność'), tr('Wilgotność'), 'drop', c.relative_humidity_2m + '%', c.relative_humidity_2m + '%');
  add('rain', tr('Szansa deszczu dziś'), tr('Deszcz'), 'rain', (d.precipitation_probability_max[0] || 0) + '%', (d.precipitation_probability_max[0] || 0) + '%');
  add('sky', tr('Niebo teraz'), deg(c.temperature_2m), now[1], '', now[2], { skip: true });
  for (const x of skies) add(...x);
  entities.set(out);
  boards.set('forecast', tr('Pogoda'), { title: `${place.name}: ${deg(c.temperature_2m)}, ${now[2].toLowerCase()}`, items, note: tr`Stan z godziny ${c.time.slice(11, 16)}. Dane: Open-Meteo` });
  if (!old) status(`${place.name}${place.region ? ', ' + place.region : ''}: ${deg(c.temperature_2m)}`);
}

module.exports = {
  async suggest(field, text) {
    if (text.length < 2) return null;
    return [...new Set((await places(text)).map(full))].slice(0, 12).map(v => { const [name, ...rest] = split(v); return { value: v, label: name, note: rest.join(', ') }; });
  },
  async start() { for (;;) await sleep(await refresh() ? 900000 : 60000); },
  async action() { if (!await refresh()) throw new Error(tr('Nie udało się odświeżyć pogody')); }
};
