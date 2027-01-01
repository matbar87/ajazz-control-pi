const base = String(settings.url || '').trim().replace(/\/+$/, '');
const domains = String(settings.domains || '').split(/[,\s]+/).filter(Boolean);
const ICONS = { light: 'lamp', switch: 'plug', media_player: 'speaker', cover: 'gate', scene: 'scene', script: 'scene', fan: 'fan', climate: 'heater', sensor: 'sun' };
const states = {};
let last = [], misses = 0;

async function call(method, path, body) {
  const r = await http({ method, url: base + path, headers: { Authorization: 'Bearer ' + settings.token, 'Content-Type': 'application/json' }, body: body ? JSON.stringify(body) : '' });
  if (r.status === 401) throw new Error(tr('Token dostępu jest nieprawidłowy'));
  if (r.status >= 400) throw new Error(tr('Home Assistant odpowiedział błędem ') + r.status);
  return JSON.parse(r.body);
}

async function poll() {
  if (!base || !settings.token) return status(tr('Wpisz adres serwera i token'), false);
  try {
    const out = [];
    for (const s of await call('GET', '/api/states')) {
      const dom = s.entity_id.split('.')[0], a = s.attributes || {};
      if (!domains.includes(dom)) continue;
      states[s.entity_id] = s;
      const run = dom === 'scene' || dom === 'script', on = ['on', 'playing', 'open', 'heat'].includes(s.state);
      const e = {
        id: s.entity_id, name: a.friendly_name || s.entity_id, kind: dom === 'light' ? 'light' : run ? 'button' : dom === 'sensor' ? 'value' : 'switch', detail: dom, icon: ICONS[dom] || 'puzzle', link: 'Home Assistant',
        state: s.state === 'unavailable' ? 'offline' : run || dom === 'sensor' ? 'info' : on ? 'on' : 'off', status: s.state, levels: [],
        actions: run ? [{ id: 'turn_on', label: tr('Uruchom') }] : dom === 'media_player' ? [{ id: 'toggle', label: tr('Odtwórz lub wstrzymaj') }, { id: 'next', label: tr('Następny utwór') }, { id: 'prev', label: tr('Poprzedni utwór') }, { id: 'mute', label: tr('Wycisz lub przywróć') }]
          : dom === 'sensor' ? [] : [{ id: 'toggle', label: tr('Przełącz') }, dom === 'cover' ? { id: 'open_cover', label: tr('Otwórz') } : { id: 'on', label: tr('Włącz') }, dom === 'cover' ? { id: 'close_cover', label: tr('Zamknij') } : { id: 'off', label: tr('Wyłącz') }]
      };
      if (dom === 'sensor') e.big = s.state + (a.unit_of_measurement || '').slice(0, 2);
      if (dom === 'light' && (a.supported_color_modes || []).some(m => m !== 'onoff')) e.levels.push({ id: 'brightness', label: tr('Jasność'), value: Math.round((a.brightness || 0) / 2.55) });
      if (dom === 'media_player') e.levels.push({ id: 'volume', label: tr('Głośność'), value: Math.round((a.volume_level || 0) * 100) }, { id: 'position', label: tr('Przewijanie'), unit: 'time', value: a.media_position || 0, max: a.media_duration || 0, at: s.state === 'playing' ? Date.parse(a.media_position_updated_at) || 0 : 0 });
      out.push(e);
    }
    last = out; misses = 0;
    entities.set(out);
    status(tr`Połączono, urządzenia: ${out.length}`);
  } catch (e) {
    status(String(e.message || e), false);
    // Po kilku nieudanych próbach nie wiadomo już, co jest włączone.
    if (++misses === 3) entities.set(last.map(x => Object.assign({}, x, { state: 'offline' })));
  }
}
const PLAYER = { toggle: 'media_play_pause', next: 'media_next_track', prev: 'media_previous_track' };
const service = (id, name, extra) => call('POST', `/api/services/${id.split('.')[0]}/${name}`, Object.assign({ entity_id: id }, extra));

module.exports = {
  async start() { for (;;) { await poll(); await sleep(4000); } },
  async action(id, what) {
    if (id.startsWith('media_player.') && what === 'mute') await service(id, 'volume_mute', { is_volume_muted: !((states[id] || {}).attributes || {}).is_volume_muted });
    else await service(id, (id.startsWith('media_player.') ? PLAYER : { on: 'turn_on', off: 'turn_off' })[what] || what);
    setTimeout(poll, 500);
  },
  async level(id, what, v) {
    if (what === 'volume') await service(id, 'volume_set', { volume_level: v / 100 });
    else if (what === 'position') { await service(id, 'media_seek', { seek_position: v }); setTimeout(poll, 500); }
    else await service(id, v > 0 ? 'turn_on' : 'turn_off', v > 0 ? { brightness_pct: Math.round(v) } : {});
  }
};
