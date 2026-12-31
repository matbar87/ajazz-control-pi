const REDIRECT = 'http://127.0.0.1:8888/callback', API = 'https://api.spotify.com/v1';
const SCOPES = 'user-read-playback-state user-modify-playback-state user-read-currently-playing user-library-read user-library-modify playlist-read-private playlist-read-collaborative';
const query = o => Object.keys(o).map(k => k + '=' + encodeURIComponent(o[k])).join('&');
const b64url = b => bytes.b64(b).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');

let auth = store.get('auth');      // {refresh}
let access = '', expires = 0, refreshing = null;
let loaded = false, tries = 0; // playlisty pobrane; tuż po włączeniu panelu nie ma jeszcze sieci
let at = 0, loud = 0, misses = 0; // chwila odczytu, głośność sprzed wyciszenia, nieudane odczyty pod rząd
let now = null, liked = false, likedFor = '', lists = [], pause = 0, hold = 0, failed = '';

async function token(params) {
  const r = await http({ method: 'POST', url: 'https://accounts.spotify.com/api/token', headers: { 'Content-Type': 'application/x-www-form-urlencoded' }, body: query(Object.assign({ client_id: settings.clientId }, params)) });
  const j = JSON.parse(r.body || '{}');
  if (r.status !== 200) {
    if (j.error === 'invalid_grant' && params.grant_type === 'refresh_token') { auth = null; store.set('auth', null); throw new Error('Logowanie wygasło. Zaloguj się ponownie'); }
    throw new Error('Spotify: ' + (j.error_description || j.error || r.status));
  }
  access = j.access_token; expires = Date.now() + (j.expires_in - 60) * 1000;
  if (j.refresh_token && (!auth || auth.refresh !== j.refresh_token)) { auth = { refresh: j.refresh_token }; store.set('auth', auth); }
}

async function api(method, path, body) {
  if (!auth) throw new Error('Najpierw zaloguj się do Spotify');
  if (Date.now() > expires) {
    refreshing = refreshing || token({ grant_type: 'refresh_token', refresh_token: auth.refresh }).finally(() => refreshing = null);
    await refreshing;
  }
  const r = await http({ method, url: API + path, headers: { Authorization: 'Bearer ' + access, 'Content-Type': 'application/json' }, body: body ? JSON.stringify(body) : '' });
  if (r.status === 429) { pause = Date.now() + (+r.headers['retry-after'] || 5) * 1000; throw new Error('Spotify prosi o chwilę przerwy'); }
  if (r.status === 401) expires = 0;
  let j = null; try { j = JSON.parse(r.body); } catch (e) { /* polecenia zwracają pustą treść */ }
  if (r.status >= 400) {
    const e = (j && j.error) || {};
    if (e.reason === 'NO_ACTIVE_DEVICE' || r.status === 404) throw new Error('Otwórz Spotify na telefonie lub komputerze');
    if (e.reason === 'PREMIUM_REQUIRED') throw new Error('To wymaga Spotify Premium');
    if (now && now.device && now.device.is_restricted) throw new Error('Tym głośnikiem steruje moduł Sonos');
    throw new Error('Spotify: ' + (e.message || r.status));
  }
  return j;
}

async function poll() {
  if (!auth || Date.now() < pause) return publish();
  try {
    now = await api('GET', '/me/player');
    at = Date.now(); failed = ''; misses = 0;
    const uri = now && now.item && now.item.uri;
    if (uri && uri !== likedFor) { liked = !!(await api('GET', '/me/library/contains?uris=' + encodeURIComponent(uri)) || [])[0]; likedFor = uri; }
  } catch (e) { failed = String(e.message || e); misses++; }
  publish();
}
async function playlists() {
  if (!auth || Date.now() < pause) return;
  tries++;
  try { lists = ((await api('GET', '/me/playlists?limit=50')).items || []).filter(p => p && p.uri); loaded = true; publish(); } catch (e) { log('playlisty:', e.message); }
}

function publish() {
  if (!auth) { entities.set([]); return status(settings.clientId ? 'Zaloguj się do Spotify' : 'Wpisz Client ID', false); }
  const dev = now && now.device, item = now && now.item, playing = !!(now && now.is_playing);
  const vol = dev && dev.volume_percent;
  const text = item ? item.name + (item.artists ? ', ' + item.artists.map(a => a.name).join(', ') : '') : 'Nic nie gra';
  const base = { link: 'Przez internet', detail: 'Spotify' };
  const levels = [{ id: 'volume', label: 'Głośność', value: vol || 0 },
    { id: 'position', label: 'Przewijanie', unit: 'time', value: (now && now.progress_ms || 0) / 1000, max: (item && item.duration_ms || 0) / 1000, at: playing ? at : 0 }];
  const off = failed && (!now || misses > 2); // po chwili bez odpowiedzi nie wiadomo już, czy coś gra
  entities.set([
    Object.assign({}, base, { id: 'player', name: 'Spotify', kind: 'player', icon: playing ? 'pause' : 'play', label: playing ? 'Pauza' : 'Graj', state: off ? 'offline' : playing ? 'on' : 'off', status: failed || text, levels,
      actions: [{ id: 'toggle', label: 'Odtwórz lub wstrzymaj' }, { id: 'next', label: 'Następny utwór' }, { id: 'prev', label: 'Poprzedni utwór' }, { id: 'mute', label: 'Wycisz lub przywróć' }, { id: 'like', label: 'Polub lub cofnij' }] }),
    Object.assign({}, base, { id: 'title', name: 'Co gra w Spotify', kind: 'value', icon: 'note', label: item ? item.name : 'Cisza', state: off ? 'offline' : 'info', status: text, actions: [{ id: 'next', label: 'Następny utwór' }] }),
    Object.assign({}, base, { id: 'next', name: 'Dalej', kind: 'button', icon: 'skip', state: 'info', actions: [{ id: 'next', label: 'Następny utwór' }] }),
    Object.assign({}, base, { id: 'prev', name: 'Wstecz', kind: 'button', icon: 'back', state: 'info', actions: [{ id: 'prev', label: 'Poprzedni utwór' }] }),
    Object.assign({}, base, { id: 'like', name: 'Polub', kind: 'button', icon: 'heart', state: liked && item ? 'on' : 'off', status: liked ? 'Polubiony' : 'Niepolubiony', actions: [{ id: 'like', label: 'Polub lub cofnij' }] })
  ].concat(lists.map(p => Object.assign({}, base, { id: 'pl.' + p.id, name: p.name, kind: 'button', detail: 'playlista', icon: 'playlist', state: now && now.context && now.context.uri === p.uri && playing ? 'on' : 'info', actions: [{ id: 'play', label: 'Odtwórz playlistę' }] }))));
  status(failed || (dev ? `Połączono, gra na: ${dev.name}` : 'Połączono'), !failed);
}

async function start(body) {
  try { await api('PUT', '/me/player/play', body); } catch (e) {
    if (!/Otwórz/.test(e.message)) throw e;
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
  async action(id, what) {
    if (id.startsWith('pl.')) {
      const p = lists.find(x => 'pl.' + x.id === id);
      if (!p) throw new Error('Nie ma już tej playlisty');
      await start({ context_uri: p.uri });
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
      if (!uri) throw new Error('Nic teraz nie gra');
      await api(liked ? 'DELETE' : 'PUT', '/me/library?uris=' + encodeURIComponent(uri));
      liked = !liked;
    }
    if ((what === 'next' || what === 'prev') && now) { now.progress_ms = 0; at = Date.now(); }
    publish(); setTimeout(poll, 800);
  },
  async level(id, what, v) {
    if (!now || !now.device) throw new Error('Otwórz Spotify na telefonie lub komputerze');
    if (what === 'position') {
      await api('PUT', '/me/player/seek?position_ms=' + Math.round(v * 1000));
      now.progress_ms = v * 1000; at = Date.now();
      return publish();
    }
    if (now.device.is_restricted || now.device.supports_volume === false) throw new Error('Tego urządzenia nie da się tak ściszyć');
    await api('PUT', '/me/player/volume?volume_percent=' + Math.round(v));
    now.device.volume_percent = Math.round(v); publish();
  },
  async setup(step, input) {
    if (!settings.clientId) throw new Error('Najpierw wpisz i zapisz Client ID');
    if (step === 'login') {
      const verifier = b64url(crypto.random(48)), state = b64url(crypto.random(12));
      store.set('pending', { verifier, state });
      return { open: 'https://accounts.spotify.com/authorize?' + query({ client_id: settings.clientId, response_type: 'code', redirect_uri: REDIRECT, scope: SCOPES, state, code_challenge_method: 'S256', code_challenge: b64url(crypto.sha256(verifier)) }), message: 'Zaloguj się w nowej karcie, a potem wklej adres poniżej.' };
    }
    const p = store.get('pending'), get = k => decodeURIComponent((new RegExp('[?&]' + k + '=([^&#]+)').exec(String(input.url || '')) || [])[1] || '');
    if (!p) throw new Error('Zacznij od przycisku „Zaloguj do Spotify”');
    if (get('error')) throw new Error('Spotify nie dostało zgody');
    if (!get('code') || get('state') !== p.state) throw new Error('To nie jest adres z ostatniego logowania');
    await token({ grant_type: 'authorization_code', code: get('code'), redirect_uri: REDIRECT, code_verifier: p.verifier });
    store.set('pending', null);
    await poll(); await playlists();
    return { message: 'Połączono ze Spotify.' };
  }
};
