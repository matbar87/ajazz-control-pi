// Stacje włącza moduł, do którego należy głośnik. Tu jest tylko ich lista i przełączanie.
const TYPES = { MP3: 'audio/mpeg', AAC: 'audio/aac', 'AAC+': 'audio/aac', OGG: 'audio/ogg', FLAC: 'audio/flac' };
const own = String(settings.own || '').split('\n').map(l => l.split('|').map(x => x.trim())).filter(l => l[0] && /^https?:\/\//.test(l[1] || '')).map(([name, url]) => ({ name, url, type: /\.aac|aacp?\b/i.test(url) ? 'audio/aac' : 'audio/mpeg' }));
let found = store.get('stations') || [], last = store.get('last') || {}, shown = '';
const stations = () => own.concat(found.filter(s => !own.some(o => o.name === s.name)));

const HOSTS = ['all', 'de1', 'de2', 'nl1', 'at1', 'fi1'];
async function search(path) {
  let err;
  for (const h of HOSTS) {
    try {
      const r = await http({ url: `https://${h}.api.radio-browser.info/json/${path}`, headers: { 'User-Agent': 'panel-ajazz/1.0' }, timeout: 8000 });
      if (r.status !== 200) throw new Error(tr('Baza stacji odpowiedziała błędem ') + r.status);
      HOSTS.unshift(...HOSTS.splice(HOSTS.indexOf(h), 1));
      return JSON.parse(r.body);
    } catch (e) { err = e; }
  }
  throw err;
}

async function lookup(name, enough) {
  const q = `stations/search?hidebroken=true&order=clickcount&reverse=true&limit=30&name=${encodeURIComponent(name)}`;
  const tidy = list => list.filter(s => !s.hls && TYPES[s.codec] && /^https?:/.test(s.url_resolved || s.url)).map(s => ({ name: s.name.replace(/\s+/g, ' ').trim().slice(0, 60), url: s.url_resolved || s.url, type: TYPES[s.codec], uuid: s.stationuuid, about: `${s.codec}${s.bitrate ? ' ' + s.bitrate + ' kb/s' : ''}`, country: s.countrycode || '' })).filter(s => s.name);
  const list = tidy(await search(q + '&countrycode=PL')); // najpierw polskie
  return enough(list) ? list : list.concat(tidy(await search(q)));
}

function publish() {
  const list = stations(), out = players.list();
  const rows = out.map(p => {
    const s = p.state === 'on' && list.find(x => x.url === p.media);
    return {
      id: 'p.' + p.id, name: tr('Radio: ') + p.name, kind: 'player', icon: 'radio', detail: 'radio', state: p.state === 'offline' ? 'offline' : s ? 'on' : 'off', label: s ? s.name : p.name,
      status: s ? tr('Gra ') + s.name : tr('Nie gra'),
      actions: [{ id: 'toggle', label: tr('Włącz lub wyłącz radio') }, { id: 'next', label: tr('Następna stacja') }, { id: 'prev', label: tr('Poprzednia stacja') }, { id: 'stop', label: tr('Wyłącz radio') }]
        .concat(list.map(x => ({ id: 'play:' + x.name, label: tr('Włącz: ') + x.name })))
    };
  });
  for (const s of list) {
    const on = out.filter(p => p.state === 'on' && p.media === s.url);
    rows.push({ id: 's.' + s.name, name: s.name, kind: 'button', icon: 'radio', detail: tr('stacja radiowa'), state: on.length ? 'on' : 'info', status: on.length ? tr('Gra: ') + on.map(p => p.name).join(', ') : tr('Nie gra'),
      actions: out.map(p => ({ id: 'on:' + p.id, label: tr('Włącz lub wyłącz w: ') + p.name })) });
  }
  const now = JSON.stringify(rows);
  if (now !== shown) { shown = now; entities.set(rows); }
  status(!list.length ? tr('Dodaj pierwszą stację') : !out.length ? tr('Nie widzę głośników. Włącz moduł Sonos lub Chromecast') : tr`Stacje: ${list.length}, głośniki: ${out.length}`, list.length > 0 && out.length > 0);
}
async function play(id, s) {
  if (!s) throw new Error(stations().length ? tr('Nie ma już tej stacji') : tr('Dodaj stację w ustawieniach modułu'));
  await players.play(id, { url: s.url, type: s.type, title: s.name });
  if (last[id] !== s.name) { last[id] = s.name; store.set('last', last); }
  if (s.uuid) http({ url: `https://${HOSTS[0]}.api.radio-browser.info/json/url/${s.uuid}`, headers: { 'User-Agent': 'panel-ajazz/1.0' } }).catch(() => {}); // baza prosi o zliczanie słuchaczy
}

module.exports = {
  start() { publish(); setInterval(publish, 1000); },
  async suggest(field, text) {
    if (field === 'remove') return found.map(s => ({ value: s.name })).concat(own.map(s => ({ value: s.name, note: tr('wpisana ręcznie w dodatkowych ustawieniach'), fixed: true })));
    if (text.length < 3) return null;
    const names = new Set();
    return (await lookup(text, l => l.length >= 8)).filter(s => !names.has(s.name.toLowerCase()) && names.add(s.name.toLowerCase())).slice(0, 12).map(s => ({ value: s.name, note: [s.country === 'PL' ? '' : s.country, s.about, found.some(x => x.name === s.name) ? tr('już dodana') : ''].filter(Boolean).join(', ') }));
  },
  async setup(step, q) {
    const name = String(q.name || '').trim(), same = x => x.name.toLowerCase() === name.toLowerCase();
    if (!name) throw new Error(tr('Wpisz nazwę stacji'));
    if (step === 'remove') {
      if (own.some(same)) throw new Error(tr('Tę stację usuniesz z listy własnych stacji'));
      if (!found.some(same)) throw new Error(tr('Nie masz takiej stacji'));
      found = found.filter(x => !same(x)); store.set('stations', found); publish();
      return { message: tr('Usunięto: ') + name };
    }
    const list = await lookup(name, l => l.some(same)), s = list.find(same) || list[0];
    if (!s) throw new Error(tr('Nie znalazłem takiej stacji'));
    found = found.filter(x => x.name !== s.name).concat({ name: s.name, url: s.url, type: s.type, uuid: s.uuid }); store.set('stations', found); publish();
    const more = [...new Set(list.map(x => x.name))].filter(n => n !== s.name).slice(0, 4);
    return { message: tr`Dodano: ${s.name} (${s.about})` + (more.length ? tr`. Podobne: ${more.join(', ')}` : '') };
  },
  async action(id, what) {
    const list = stations();
    if (id.startsWith('s.')) {
      const s = list.find(x => 's.' + x.name === id), p = players.list().find(x => 'on:' + x.id === what);
      if (!p) throw new Error(tr('Głośnik jest niedostępny'));
      if (s && p.state === 'on' && p.media === s.url) await players.action(p.id, 'stop'); else await play(p.id, s);
      return publish();
    }
    const p = players.list().find(x => 'p.' + x.id === id);
    if (!p) throw new Error(tr('Głośnik jest niedostępny'));
    const at = list.findIndex(x => p.state === 'on' && x.url === p.media), n = list.length;
    if (what === 'stop' || what === 'toggle' && at >= 0) await players.action(p.id, 'stop');
    else if (what === 'toggle') await play(p.id, list.find(x => x.name === last[p.id]) || list[0]);
    else if (what.startsWith('play:')) await play(p.id, list.find(x => 'play:' + x.name === what));
    else {
      const from = at >= 0 ? at : list.findIndex(x => x.name === last[p.id]);
      await play(p.id, list[what === 'next' ? (from + 1) % n : (Math.max(from, 0) + n - 1) % n]);
    }
    publish();
  }
};
