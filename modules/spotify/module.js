const REDIRECT = 'http://127.0.0.1:8888/callback', API = 'https://api.spotify.com/v1';
const SCOPES = 'user-read-playback-state user-modify-playback-state user-read-currently-playing user-library-read user-library-modify playlist-read-private playlist-read-collaborative';
const query = o => Object.keys(o).map(k => k + '=' + encodeURIComponent(o[k])).join('&');
const b64url = b => bytes.b64(b).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');

let auth = store.get('auth');      // {refresh}
let access = '', expires = 0, refreshing = null;
let loaded = false, tries = 0; // playlisty pobrane; tuż po włączeniu panelu nie ma jeszcze sieci
let at = 0, loud = 0, misses = 0; // chwila odczytu, głośność sprzed wyciszenia, nieudane odczyty pod rząd
let queue = [], queued = '', queuedAt = 0, past = [], albums = [], shift = 0, shiftAt = 0; // następne utwory, dla czego je pobrano, zagrane wcześniej, zapisane albumy, o ile utworów przeskoczono od ostatniego odczytu
let now = null, liked = false, likedFor = '', lists = [], pause = 0, hold = 0, failed = '';

const client = () => store.get('client') || settings.clientId || ''; // do wersji 1.1 identyfikator był w ustawieniach
async function token(params) {
  const r = await http({ method: 'POST', url: 'https://accounts.spotify.com/api/token', headers: { 'Content-Type': 'application/x-www-form-urlencoded' }, body: query(Object.assign({ client_id: client() }, params)) });
  const j = JSON.parse(r.body || '{}');
  if (r.status !== 200) {
    if (j.error === 'invalid_grant' && params.grant_type === 'refresh_token') { auth = null; store.set('auth', null); throw new Error(tr('Logowanie wygasło. Zaloguj się ponownie')); }
    throw new Error('Spotify: ' + (j.error_description || j.error || r.status));
  }
  access = j.access_token; expires = Date.now() + (j.expires_in - 60) * 1000;
  if (j.refresh_token && (!auth || auth.refresh !== j.refresh_token)) { auth = { refresh: j.refresh_token }; store.set('auth', auth); }
}

// Spotify przysyła do każdego albumu wszystkie utwory i listy krajów, a potrzebne jest tylko to.
const SONG = { uri: 1, name: 1, duration_ms: 1, artists: { name: 1 }, images: 1, album: { images: 1 }, show: { name: 1, images: 1 } };
const PLAYER = { item: SONG, context: { uri: 1 }, device: 1, is_playing: 1, progress_ms: 1 };

async function api(method, path, body, only) {
  if (!auth) throw new Error(tr('Najpierw zaloguj się do Spotify'));
  if (Date.now() > expires) {
    refreshing = refreshing || token({ grant_type: 'refresh_token', refresh_token: auth.refresh }).finally(() => refreshing = null);
    await refreshing;
  }
  const r = await http({ method, url: API + path, headers: { Authorization: 'Bearer ' + access, 'Content-Type': 'application/json' }, body: body ? JSON.stringify(body) : '', only });
  if (r.status === 429) { pause = Date.now() + (+r.headers['retry-after'] || 5) * 1000; throw new Error(tr('Spotify prosi o chwilę przerwy')); }
  if (r.status === 401) expires = 0;
  let j = null; try { j = JSON.parse(r.body); } catch (e) { /* polecenia zwracają pustą treść */ }
  if (r.status >= 400) {
    const e = (j && j.error) || {};
    if (e.reason === 'NO_ACTIVE_DEVICE' || r.status === 404) throw new Error(tr('Otwórz Spotify na telefonie lub komputerze'));
    if (e.reason === 'PREMIUM_REQUIRED') throw new Error(tr('To wymaga Spotify Premium'));
    if (now && now.device && now.device.is_restricted) throw new Error(tr('Tym głośnikiem steruje moduł Sonos'));
    throw new Error('Spotify: ' + (e.message || r.status));
  }
  return j;
}

const people = x => (x.artists || (x.show ? [x.show] : [])).map(a => a.name).join(', ');
// Najmniejsza okładka, która wystarczy na cztery klawisze.
const art = x => { const l = ((x.album || x).images || (x.show || {}).images || []).filter(i => i && i.url); return ((l.filter(i => !i.width || i.width >= 160).pop() || l[0]) || {}).url || ''; };
const song = x => ({ id: x.uri, name: x.name || '', detail: people(x), art: art(x) });

// upcoming pobiera kolejkę, gdy zmieni się utwór albo minie minuta.
async function upcoming() {
  const item = now && now.item, key = item ? item.uri + '|' + (now.context || {}).uri : '';
  if (!item) { queue = []; queued = ''; return; }
  if (key === queued && Date.now() - queuedAt < 60000) return;
  queued = key; queuedAt = Date.now();
  try { queue = ((await api('GET', '/me/player/queue', null, { queue: SONG }) || {}).queue || []).filter(x => x && x.uri).slice(0, 15).map(song); } catch (e) { queue = []; log('kolejka:', e.message); }
}
function remember(was, ctx, is) {
  if (!was || !is || was.uri === is.uri) return;
  shift = 0;
  if (past.length && past[past.length - 1].id === is.uri) past.pop(); // cofnięcie
  else past = past.concat(Object.assign(song(was), { ctx })).slice(-10);
}

async function poll() {
  if (!auth || Date.now() < pause) return publish();
  try {
    const was = now && now.item, ctx = now && now.context && now.context.uri;
    now = await api('GET', '/me/player', null, PLAYER);
    remember(was, ctx, now && now.item);
    at = Date.now(); failed = ''; misses = 0;
    const uri = now && now.item && now.item.uri;
    if (uri && uri !== likedFor) { liked = !!(await api('GET', '/me/library/contains?uris=' + encodeURIComponent(uri)) || [])[0]; likedFor = uri; }
    await upcoming();
  } catch (e) { failed = String(e.message || e); misses++; }
  publish();
}
async function playlists() {
  if (!auth || Date.now() < pause) return;
  tries++;
  let ok = true;
  try { lists = ((await api('GET', '/me/playlists?limit=50', null, { items: { id: 1, uri: 1, name: 1, images: 1 } })).items || []).filter(p => p && p.uri); publish(); } catch (e) { ok = false; log('playlisty:', e.message); }
  try { albums = ((await api('GET', '/me/albums?limit=50', null, { items: { album: { uri: 1, name: 1, artists: { name: 1 }, images: 1 } } })).items || []).map(x => x && x.album).filter(a => a && a.uri); publish(); } catch (e) { ok = false; log('albumy:', e.message); }
  loaded = ok;
}
// browse to listy, po których chodzi pokrętło.
function browse(item) {
  const ctx = now && now.context && now.context.uri, at = l => l.findIndex(x => x.id === ctx), out = [];
  if (item) out.push({ id: 'songs', label: tr('Wybór utworu'), at: past.length || 1, items: (past.length ? past : [{ id: 'prev', name: tr('Poprzedni utwór') }]).concat(song(item), queue.length ? queue : [{ id: 'next', name: tr('Następny utwór') }]) });
  const al = albums.map(song), pl = lists.map(p => ({ id: p.uri, name: p.name, detail: tr('Playlista'), art: art(p) }));
  out.push({ id: 'albums', label: tr('Wybór albumu'), at: at(al), items: al, empty: tr('Zapisz albumy w bibliotece Spotify') });
  out.push({ id: 'playlists', label: tr('Wybór playlisty'), at: at(pl), items: pl, empty: tr('Nie masz playlist w Spotify') });
  return out;
}
// playFrom włącza dokładnie ten utwór: w jego albumie lub playliście, a gdy się nie da, z tym, co ma grać po nim.
async function playFrom(list, i, ctx) {
  if (/^spotify:(album|playlist):/.test(ctx || '')) {
    try { return await start({ context_uri: ctx, offset: { uri: list[i].id } }); } catch (e) { log(tr('skok do utworu:'), e.message); } // np. utwór dodany do kolejki spoza płyty
  }
  await start({ uris: list.slice(i).map(x => x.id) });
}
// pickSong włącza utwór z kolejki albo zagrany wcześniej. Lista może nie znać jeszcze poprzedniego skoku, więc liczy się od niego.
async function pickSong(uri) {
  const item = now && now.item, all = item ? past.concat(song(item), queue) : [], here = past.length, ctx = now && now.context && now.context.uri;
  if (Date.now() - shiftAt > 5000) shift = 0;
  let i = uri === 'next' ? here + 1 : uri === 'prev' ? here - 1 : item && uri === item.uri ? here : here + 1 + queue.findIndex(x => x.id === uri);
  if (i === here && !(item && uri === item.uri)) i = past.map(x => x.id).lastIndexOf(uri);
  if (i < 0 && uri !== 'prev') throw new Error(tr('Tego utworu nie ma już w kolejce'));
  const step = i - here - shift;
  const skip = async () => { for (let n = 0; n < Math.abs(step); n++) await api('POST', step > 0 ? '/me/player/next' : '/me/player/previous'); };
  if (step < 0 && all[i]) await playFrom(all, i, i < here ? all[i].ctx : ctx); // „poprzedni” idzie kolejnością płyty, a nie tym, co grało
  else if (step > 2 && all[i] && /^spotify:(album|playlist):/.test(ctx || '')) {
    try { await start({ context_uri: ctx, offset: { uri } }); } catch (e) { log(tr('skok do utworu:'), e.message); await skip(); }
  } else await skip();
  shift = i - here; shiftAt = Date.now();
}

function publish() {
  if (!auth) { entities.set([]); return status(tr('Zaloguj się do Spotify'), false); }
  const dev = now && now.device, item = now && now.item, playing = !!(now && now.is_playing);
  const vol = dev && dev.volume_percent;
  const text = item ? item.name + (item.artists ? ', ' + item.artists.map(a => a.name).join(', ') : '') : tr('Nic nie gra');
  const base = { link: tr('Przez internet'), detail: 'Spotify' };
  const levels = [{ id: 'volume', label: tr('Głośność'), value: vol || 0 },
    { id: 'position', label: tr('Przewijanie'), unit: 'time', value: (now && now.progress_ms || 0) / 1000, max: (item && item.duration_ms || 0) / 1000, at: playing ? at : 0 }];
  const card = item ? song(item) : null;
  const off = failed && (!now || misses > 2); // po chwili bez odpowiedzi nie wiadomo już, czy coś gra
  entities.set([
    Object.assign({}, base, { id: 'player', name: 'Spotify', kind: 'player', icon: playing ? 'pause' : 'play', label: playing ? tr('Pauza') : tr('Graj'), state: off ? 'offline' : playing ? 'on' : 'off', status: failed || text, levels, card, lists: browse(item),
      actions: [{ id: 'toggle', label: tr('Odtwórz lub wstrzymaj') }, { id: 'next', label: tr('Następny utwór') }, { id: 'prev', label: tr('Poprzedni utwór') }, { id: 'mute', label: tr('Wycisz lub przywróć'), on: !!dev && vol === 0 }, { id: 'like', label: tr('Polub lub cofnij'), on: !!item && liked }] }),
    Object.assign({}, base, { id: 'cover', name: tr('Okładka ze Spotify'), kind: 'cover', icon: 'note', label: item ? item.name : tr('Cisza'), state: off ? 'offline' : playing ? 'info' : 'off', status: text, card,
      actions: [{ id: 'toggle', label: tr('Odtwórz lub wstrzymaj') }, { id: '@cover', label: tr('Pokaż dużą okładkę') }, { id: 'next', label: tr('Następny utwór') }, { id: 'prev', label: tr('Poprzedni utwór') }] }),
    Object.assign({}, base, { id: 'title', name: tr('Co gra w Spotify'), kind: 'value', icon: 'note', label: item ? item.name : tr('Cisza'), state: off ? 'offline' : 'info', status: text, actions: [{ id: 'next', label: tr('Następny utwór') }] }),
    Object.assign({}, base, { id: 'next', name: tr('Dalej'), kind: 'button', icon: 'skip', state: 'info', actions: [{ id: 'next', label: tr('Następny utwór') }] }),
    Object.assign({}, base, { id: 'prev', name: tr('Wstecz'), kind: 'button', icon: 'back', state: 'info', actions: [{ id: 'prev', label: tr('Poprzedni utwór') }] }),
    Object.assign({}, base, { id: 'like', name: tr('Polub'), kind: 'button', icon: 'heart', state: liked && item ? 'on' : 'off', status: liked ? tr('Polubiony') : tr('Niepolubiony'), actions: [{ id: 'like', label: tr('Polub lub cofnij') }] })
  ].concat(lists.map(p => Object.assign({}, base, { id: 'pl.' + p.id, name: p.name, kind: 'button', detail: tr('playlista'), icon: 'playlist', art: art(p), state: now && now.context && now.context.uri === p.uri && playing ? 'on' : 'info', actions: [{ id: 'play', label: tr('Odtwórz playlistę') }] })),
    albums.map(a => Object.assign({}, base, { id: 'al.' + a.uri.split(':').pop(), name: a.name, kind: 'button', detail: tr('album'), status: people(a), icon: 'note', art: art(a), state: now && now.context && now.context.uri === a.uri && playing ? 'on' : 'info', actions: [{ id: 'play', label: tr('Odtwórz album') }] }))));
  status(failed || (dev ? tr`Połączono, gra na: ${dev.name}` : tr('Połączono')), !failed);
}

async function start(body) {
  try { await api('PUT', '/me/player/play', body); } catch (e) {
    if (!/Otwórz|Open/.test(e.message)) throw e;
    const d = ((await api('GET', '/me/player/devices')).devices || []).find(x => !x.is_restricted);
    if (!d) throw e;
    await api('PUT', '/me/player/play?device_id=' + d.id, body);
  }
}

module.exports = {
  start() {
    publish(); poll(); playlists();
    let n = 0;
    setInterval(() => { if (++n % (now && now.is_playing ? 2 : 5) === 0) poll(); if (!loaded && n % (8 * 2 ** Math.min(tries, 5)) === 0) playlists(); }, 2500);
    setInterval(playlists, 1800000);
  },
  async action(id, what, value) {
    if (what === 'pick:songs') await pickSong(value);
    else if (what === 'pick:albums' || what === 'pick:playlists') await start({ context_uri: value });
    else if (id.startsWith('pl.')) {
      const p = lists.find(x => 'pl.' + x.id === id);
      if (!p) throw new Error(tr('Nie ma już tej playlisty'));
      await start({ context_uri: p.uri });
    } else if (id.startsWith('al.')) {
      const a = albums.find(x => x.uri.endsWith(':' + id.slice(3)));
      if (!a) throw new Error(tr('Nie ma już tego albumu'));
      await start({ context_uri: a.uri });
    } else if (what === 'toggle') {
      if (now && now.is_playing) { await api('PUT', '/me/player/pause'); now.is_playing = false; }
      else { await start(); if (now) now.is_playing = true; }
    } else if (what === 'next') await api('POST', '/me/player/next');
    else if (what === 'prev') await api('POST', '/me/player/previous');
    else if (what === 'mute') {
      const v = now && now.device && now.device.volume_percent;
      if (v) loud = v;
      return module.exports.level(id, 'volume', v ? 0 : loud || 30);
    } else if (what === 'like') {
      const uri = now && now.item && now.item.uri;
      if (!uri) throw new Error(tr('Nic teraz nie gra'));
      await api(liked ? 'DELETE' : 'PUT', '/me/library?uris=' + encodeURIComponent(uri));
      liked = !liked;
    }
    if (/^(next|prev|pick:.*)$/.test(what) && now) { now.progress_ms = 0; at = Date.now(); }
    publish(); setTimeout(poll, 800);
  },
  async level(id, what, v) {
    if (!now || !now.device) throw new Error(tr('Otwórz Spotify na telefonie lub komputerze'));
    if (what === 'position') {
      await api('PUT', '/me/player/seek?position_ms=' + Math.round(v * 1000));
      now.progress_ms = v * 1000; at = Date.now();
      return publish();
    }
    if (now.device.is_restricted || now.device.supports_volume === false) throw new Error(tr('Tego urządzenia nie da się tak ściszyć'));
    await api('PUT', '/me/player/volume?volume_percent=' + Math.round(v));
    now.device.volume_percent = Math.round(v); publish();
  },
  async setup(step, input) {
    if (step === 'login') {
      const id = String(input.clientId || '').trim() || client();
      if (!/^\w{2,64}$/.test(id)) throw new Error(id ? tr('To nie wygląda na Client ID. Skopiuj go ze strony Spotify') : tr('Wklej Client ID ze strony Spotify'));
      store.set('client', id);
      const verifier = b64url(crypto.random(48)), state = b64url(crypto.random(12));
      store.set('pending', { verifier, state });
      return { open: 'https://accounts.spotify.com/authorize?' + query({ client_id: id, response_type: 'code', redirect_uri: REDIRECT, scope: SCOPES, state, code_challenge_method: 'S256', code_challenge: b64url(crypto.sha256(verifier)) }), message: tr('Zaloguj się w nowej karcie, a potem wklej skopiowany adres.') };
    }
    const p = store.get('pending'), get = k => decodeURIComponent((new RegExp('[?&]' + k + '=([^&#]+)').exec(String(input.url || '')) || [])[1] || '');
    if (!p) throw new Error(tr('Zacznij od przycisku „Zaloguj do Spotify”'));
    if (get('error')) throw new Error(tr('Spotify nie dostało zgody'));
    if (!get('code') || get('state') !== p.state) throw new Error(tr('To nie jest adres z ostatniego logowania'));
    await token({ grant_type: 'authorization_code', code: get('code'), redirect_uri: REDIRECT, code_verifier: p.verifier });
    store.set('pending', null);
    await poll(); await playlists();
    return { message: tr('Połączono ze Spotify.') };
  }
};
