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
      if (r.status !== 200) throw new Error('Baza stacji odpowiedziała błędem ' + r.status);
      HOSTS.unshift(...HOSTS.splice(HOSTS.indexOf(h), 1));
      return JSON.parse(r.body);
    } catch (e) { err = e; }
  }
  throw err;
}

function publish() {
  const list = stations(), out = players.list();
  const rows = out.map(p => {
    const s = p.state === 'on' && list.find(x => x.url === p.media);
    return {
      id: 'p.' + p.id, name: 'Radio: ' + p.name, kind: 'player', icon: 'radio', detail: 'radio', state: p.state === 'offline' ? 'offline' : s ? 'on' : 'off', label: s ? s.name : p.name,
      status: s ? 'Gra ' + s.name : 'Nie gra',
      actions: [{ id: 'toggle', label: 'Włącz lub wyłącz radio' }, { id: 'next', label: 'Następna stacja' }, { id: 'prev', label: 'Poprzednia stacja' }, { id: 'stop', label: 'Wyłącz radio' }]
        .concat(list.map(x => ({ id: 'play:' + x.name, label: 'Włącz: ' + x.name })))
    };
  });
  for (const s of list) {
    const on = out.filter(p => p.state === 'on' && p.media === s.url);
    rows.push({ id: 's.' + s.name, name: s.name, kind: 'button', icon: 'radio', detail: 'stacja radiowa', state: on.length ? 'on' : 'info', status: on.length ? 'Gra: ' + on.map(p => p.name).join(', ') : 'Nie gra',
      actions: out.map(p => ({ id: 'on:' + p.id, label: 'Włącz lub wyłącz w: ' + p.name })) });
  }
  const now = JSON.stringify(rows);
  if (now !== shown) { shown = now; entities.set(rows); }
  status(!list.length ? 'Dodaj pierwszą stację' : !out.length ? 'Nie widzę głośników. Włącz moduł Sonos lub Chromecast' : `Stacje: ${list.length}, głośniki: ${out.length}`, list.length > 0 && out.length > 0);
}
async function play(id, s) {
  if (!s) throw new Error(stations().length ? 'Nie ma już tej stacji' : 'Dodaj stację w ustawieniach modułu');
  await players.play(id, { url: s.url, type: s.type, title: s.name });
  if (last[id] !== s.name) { last[id] = s.name; store.set('last', last); }
  if (s.uuid) http({ url: `https://${HOSTS[0]}.api.radio-browser.info/json/url/${s.uuid}`, headers: { 'User-Agent': 'panel-ajazz/1.0' } }).catch(() => {}); // baza prosi o zliczanie słuchaczy
}

module.exports = {
  start() { publish(); setInterval(publish, 1000); },
  async setup(step, q) {
    const name = String(q.name || '').trim(), same = x => x.name.toLowerCase() === name.toLowerCase();
    if (!name) throw new Error('Wpisz nazwę stacji');
    if (step === 'remove') {
      if (own.some(same)) throw new Error('Tę stację usuniesz z listy własnych stacji');
      if (!found.some(same)) throw new Error('Nie masz takiej stacji');
      found = found.filter(x => !same(x)); store.set('stations', found); publish();
      return { message: 'Usunięto: ' + name };
    }
    const q2 = `stations/search?hidebroken=true&order=clickcount&reverse=true&limit=20&name=${encodeURIComponent(name)}`;
    let list = await search(q2 + '&countrycode=PL');
    if (!list.length) list = await search(q2);
    list = list.filter(s => !s.hls && TYPES[s.codec] && /^https?:/.test(s.url_resolved || s.url)).map(s => ({ name: s.name.trim().slice(0, 60), url: s.url_resolved || s.url, type: TYPES[s.codec], uuid: s.stationuuid, about: `${s.codec}${s.bitrate ? ' ' + s.bitrate + ' kb/s' : ''}` }));
    const s = list.find(same) || list[0];
    if (!s) throw new Error('Nie znalazłem takiej stacji');
    found = found.filter(x => x.name !== s.name).concat({ name: s.name, url: s.url, type: s.type, uuid: s.uuid }); store.set('stations', found); publish();
    const more = [...new Set(list.map(x => x.name))].filter(n => n !== s.name).slice(0, 4);
    return { message: `Dodano: ${s.name} (${s.about})` + (more.length ? `. Podobne: ${more.join(', ')}` : '') };
  },
  async action(id, what) {
    const list = stations();
    if (id.startsWith('s.')) {
      const s = list.find(x => 's.' + x.name === id), p = players.list().find(x => 'on:' + x.id === what);
      if (!p) throw new Error('Głośnik jest niedostępny');
      if (s && p.state === 'on' && p.media === s.url) await players.action(p.id, 'stop'); else await play(p.id, s);
      return publish();
    }
    const p = players.list().find(x => 'p.' + x.id === id);
    if (!p) throw new Error('Głośnik jest niedostępny');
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
