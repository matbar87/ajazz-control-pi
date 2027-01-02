// Sterowanie głośnikami przez lokalne UPnP na porcie 1400.
const hosts = new Set();
let zones = [];     // {uuid, ip, name, coord}
const live = {};    // uuid → {volume, muted, playing, title, ok}
let favs = [];
let lastTopo = 0, busy = false;

const S = {
  av: ['/MediaRenderer/AVTransport/Control', 'AVTransport'],
  rc: ['/MediaRenderer/RenderingControl/Control', 'RenderingControl'],
  zg: ['/ZoneGroupTopology/Control', 'ZoneGroupTopology'],
  cd: ['/MediaServer/ContentDirectory/Control', 'ContentDirectory']
};

async function soap(ip, svc, action, args) {
  const [path, name] = S[svc], urn = `urn:schemas-upnp-org:service:${name}:1`;
  const body = Object.keys(args || {}).map(k => `<${k}>${xml.encode(args[k])}</${k}>`).join('');
  const r = await http({
    method: 'POST', url: `http://${ip}:1400${path}`, timeout: 4000,
    headers: { 'Content-Type': 'text/xml; charset="utf-8"', SOAPACTION: `"${urn}#${action}"` },
    body: `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><u:${action} xmlns:u="${urn}">${body}</u:${action}></s:Body></s:Envelope>`
  });
  if (r.status !== 200) {
    const code = xml.tag(r.body, 'errorCode');
    throw new Error(code === '701' ? tr('Głośnik nie ma teraz czego odtworzyć') : tr('Głośnik odmówił, błąd ') + (code || r.status));
  }
  return r.body;
}
const secs = t => { const m = /^(\d+):(\d\d):(\d\d)/.exec(t || ''); return m ? +m[1] * 3600 + +m[2] * 60 + +m[3] : 0; };
const hms = v => [v / 3600, v / 60 % 60, v % 60].map(x => String(Math.floor(x)).padStart(2, '0')).join(':');
const av = (ip, action, args) => soap(ip, 'av', action, Object.assign({ InstanceID: 0 }, args));

async function topology() {
  for (const ip of [...zones.map(z => z.ip), ...hosts]) {
    let state;
    try { state = xml.tag(await soap(ip, 'zg', 'GetZoneGroupState'), 'ZoneGroupState'); } catch (e) { continue; }
    const next = [];
    for (const g of state.match(/<ZoneGroup\s[\s\S]*?<\/ZoneGroup>/g) || []) {
      const coord = xml.attr(g, 'Coordinator');
      for (const m of g.match(/<ZoneGroupMember\s[^>]*>/g) || []) {
        const host = (/^http:\/\/([\d.]+):/.exec(xml.attr(m, 'Location')) || [])[1];
        if (host) next.push({ uuid: xml.attr(m, 'UUID'), ip: host, name: xml.attr(m, 'ZoneName'), hidden: xml.attr(m, 'Invisible') === '1', coord });
      }
    }
    if (next.length) { zones = next; lastTopo = Date.now(); return true; }
  }
  return false;
}
const coordOf = z => zones.find(x => x.uuid === z.coord) || z;
const rooms = () => zones.filter(z => !z.hidden);

// Okładki leżą na głośniku albo w serwisie z muzyką; moduł łączy się z serwisami tylko szyfrowanym połączeniem.
const art = (ip, x) => !x ? '' : x[0] === '/' ? `http://${ip}:1400${x}` : x.startsWith(`http://${ip}`) ? x : x.replace(/^http:/, 'https:');
const track = (ip, didl) => ({ name: xml.tag(didl, 'title'), detail: xml.tag(didl, 'creator') || xml.tag(didl, 'album'), art: art(ip, xml.tag(didl, 'albumArtURI')) });

// around czyta z kolejki głośnika utwory przed bieżącym i po nim.
async function around(c, s, n) {
  const queue = /^x-rincon-queue:/.test(xml.tag(await av(c.ip, 'GetMediaInfo'), 'CurrentURI'));
  if (s.fav && s.fav.radio === queue && Date.now() - s.fav.at > 5000) s.fav = null; // ktoś włączył coś innego niż ostatnie ulubione z panelu
  if (!queue) return s.queue = null; // radio albo Spotify Connect
  const from = Math.max(n - 11, 0);
  const didl = xml.tag(await soap(c.ip, 'cd', 'Browse', { ObjectID: 'Q:0', BrowseFlag: 'BrowseDirectChildren', Filter: '*', StartingIndex: from, RequestedCount: 41, SortCriteria: '' }), 'Result');
  s.queue = (didl.match(/<item[\s>][\s\S]*?<\/item>/g) || []).map((i, k) => Object.assign({ id: String(from + k + 1) }, track(c.ip, i)));
}

async function favourites() {
  const z = rooms()[0];
  if (!z) return;
  try {
    const didl = xml.tag(await soap(z.ip, 'cd', 'Browse', { ObjectID: 'FV:2', BrowseFlag: 'BrowseDirectChildren', Filter: '*', StartingIndex: 0, RequestedCount: 50, SortCriteria: '' }), 'Result');
    favs = (didl.match(/<item[\s>][\s\S]*?<\/item>/g) || []).map(i => ({ id: xml.attr(i, 'id').replace('/', '_'), title: xml.tag(i, 'title'), uri: xml.tag(i, 'res'), meta: xml.tag(i, 'resMD'), detail: xml.tag(i, 'description'), art: art(z.ip, xml.tag(i, 'albumArtURI')) })).filter(f => f.uri);
    for (const f of favs) f.kind = (/object\.container\.(album|playlist)/.exec(f.meta) || /(album|playlist|savedqueues)/i.exec(f.uri) || [])[1];
    for (const f of favs) f.kind = f.kind === 'savedqueues' ? 'playlist' : (f.kind || '').toLowerCase();
  } catch (e) { log('ulubione:', e.message); }
}

async function poll() {
  if (busy) return;
  busy = true;
  try {
    if (!zones.length || Date.now() - lastTopo > 30000) {
      const first = !zones.length;
      if (!await topology()) {
        for (const u in live) live[u].ok = false;
        publish();
        return;
      }
      if (first) await favourites();
    }
    const play = {};
    await Promise.all(rooms().map(async z => {
      const s = live[z.uuid] = live[z.uuid] || {};
      try {
        const c = coordOf(z);
        play[c.uuid] = play[c.uuid] || Promise.all([av(c.ip, 'GetTransportInfo'), av(c.ip, 'GetPositionInfo')]);
        const [v, m, [t, p]] = await Promise.all([
          soap(z.ip, 'rc', 'GetVolume', { InstanceID: 0, Channel: 'Master' }),
          soap(z.ip, 'rc', 'GetMute', { InstanceID: 0, Channel: 'Master' }), play[c.uuid]]);
        if (!(s.hold > Date.now())) s.volume = +xml.tag(v, 'CurrentVolume');
        s.muted = xml.tag(m, 'CurrentMute') === '1';
        s.playing = ['PLAYING', 'TRANSITIONING'].includes(xml.tag(t, 'CurrentTransportState'));
        // Radio nie ma długości, więc nie da się go przewijać.
        s.len = secs(xml.tag(p, 'TrackDuration'));
        if (!(s.seek > Date.now())) { s.pos = secs(xml.tag(p, 'RelTime')); s.at = Date.now(); }
        const md = xml.tag(p, 'TrackMetaData'), stream = xml.tag(md, 'streamContent');
        s.title = xml.tag(md, 'title');
        s.card = s.title ? track(c.ip, md) : null;
        if (s.card && stream && !s.len) s.card = { name: stream, detail: s.title, art: s.card.art }; // radio podaje utwór osobno
        s.n = +xml.tag(p, 'Track');
        const key = s.n + '|' + xml.tag(p, 'TrackURI') + '|' + s.title;
        if (z === c && (key !== s.queued || Date.now() - s.queuedAt > 30000)) {
          if (key !== s.queued) s.shift = 0;
          s.queued = key; s.queuedAt = Date.now();
          try { await around(c, s, s.n); } catch (e) { s.queue = null; }
        }
        // Dopóki głośnik gra to, co wskazał inny moduł, podajemy mu ten adres.
        if (s.sent && Date.now() > s.sent.until && xml.tag(await av(c.ip, 'GetMediaInfo'), 'CurrentURI') !== s.sent.uri) s.sent = null;
        s.ok = true;
      } catch (e) { s.ok = false; }
    }));
    publish();
  } finally { busy = false; }
}

// browse to listy, po których chodzi pokrętło. Kolejkę zna tylko główny głośnik grupy.
function browse(z, s) {
  const out = [], q = (live[coordOf(z).uuid] || {}).queue || [], at = q.findIndex(x => +x.id === s.n);
  if (s.card && at >= 0) out.push({ id: 'songs', label: tr('Wybór utworu'), at, items: q });
  else if (s.card && s.len) out.push({ id: 'songs', label: tr('Wybór utworu'), at: 1, items: [{ id: 'prev', name: tr('Poprzedni utwór') }, Object.assign({ id: 'now' }, s.card), { id: 'next', name: tr('Następny utwór') }] });
  const last = (live[coordOf(z).uuid] || {}).fav, add = (id, label, empty, of) => out.push({ id, label, empty, at: of.findIndex(f => last && f.id === last.id), items: of.map(f => ({ id: f.id, name: f.title, detail: f.detail, art: f.art })) });
  add('albums', tr('Wybór albumu'), tr('Dodaj albumy do ulubionych w aplikacji Sonos'), favs.filter(f => f.kind === 'album'));
  add('playlists', tr('Wybór playlisty'), tr('Dodaj playlisty do ulubionych w aplikacji Sonos'), favs.filter(f => f.kind === 'playlist'));
  add('favs', tr('Wybór z ulubionych Sonos'), tr('Dodaj coś do ulubionych w aplikacji Sonos'), favs);
  return out;
}

function publish() {
  const list = rooms().map(z => {
    const s = live[z.uuid] || {};
    const what = s.muted ? tr('Wyciszony') : s.playing ? tr('Gra') : tr('Pauza');
    return {
      id: z.uuid, name: z.name, kind: 'speaker', detail: tr('głośnik'), link: s.ok ? tr('Lokalnie') : tr('Brak połączenia'),
      icon: s.muted ? 'mute' : 'speaker', big: s.muted ? '' : s.volume + '%', state: !s.ok ? 'offline' : s.playing ? 'on' : 'off',
      plays: true, media: s.sent && s.playing ? s.sent.url : '',
      card: s.card, lists: browse(z, s),
      status: !s.ok ? tr('Brak odpowiedzi') : `${what}, ${s.volume}%` + (s.playing && s.title ? `: ${s.title}` : ''),
      actions: [{ id: 'toggle', label: tr('Odtwórz lub wstrzymaj') }, { id: 'mute', label: tr('Wycisz lub przywróć'), on: !!s.muted }, { id: 'next', label: tr('Następny utwór') },
        { id: 'prev', label: tr('Poprzedni utwór') }, { id: 'play', label: tr('Odtwórz') }, { id: 'pause', label: tr('Wstrzymaj') }, { id: 'chime', label: tr('Zagraj sygnał') }],
      levels: [{ id: 'volume', label: tr('Głośność'), value: s.volume || 0 }, { id: 'position', label: tr('Przewijanie'), unit: 'time', value: s.pos || 0, max: s.len || 0, at: s.playing ? s.at : 0 }]
    };
  });
  for (const z of rooms()) {
    const s = live[z.uuid] || {};
    list.push({ id: z.uuid + '.cover', name: z.name + tr(': okładka'), kind: 'cover', detail: tr('okładka'), icon: 'note', link: s.ok ? tr('Lokalnie') : tr('Brak połączenia'), state: !s.ok ? 'offline' : s.playing ? 'info' : 'off',
      label: s.card ? s.card.name : tr('Cisza'), card: s.card, status: !s.ok ? tr('Brak odpowiedzi') : s.card ? s.card.name + (s.card.detail ? ', ' + s.card.detail : '') : tr('Nic nie gra'),
      actions: [{ id: 'toggle', label: tr('Odtwórz lub wstrzymaj') }, { id: '@cover', label: tr('Pokaż dużą okładkę') }, { id: 'next', label: tr('Następny utwór') }, { id: 'prev', label: tr('Poprzedni utwór') }] });
  }
  for (const f of favs) list.push({
    id: 'fav.' + f.id, name: f.title, art: f.art, kind: 'button', detail: tr('ulubione Sonos'), state: 'info', icon: 'playlist', link: tr('Lokalnie'),
    actions: rooms().map(z => ({ id: 'play:' + z.uuid, label: tr('Włącz w: ') + z.name }))
  });
  entities.set(list);
  const n = rooms().length;
  if (!n && early()) return status(tr('Szukam głośników'), 'busy');
  status(n ? tr`Głośniki: ${rooms().map(z => z.name).join(', ')}` : tr('Nie widzę głośników w sieci'), n > 0);
}

async function playFav(f, z) {
  const c = coordOf(z), meta = { CurrentURIMetaData: f.meta }, radio = /^x-(sonosapi-(stream|radio|hls)|rincon-mp3radio)/.test(f.uri);
  (live[c.uuid] = live[c.uuid] || {}).fav = { id: f.id, radio, at: Date.now() };
  if (radio) await av(c.ip, 'SetAVTransportURI', Object.assign({ CurrentURI: f.uri }, meta));
  else {
    await av(c.ip, 'RemoveAllTracksFromQueue');
    await av(c.ip, 'AddURIToQueue', { EnqueuedURI: f.uri, EnqueuedURIMetaData: f.meta, DesiredFirstTrackNumberEnqueued: 0, EnqueueAsNext: 1 });
    await av(c.ip, 'SetAVTransportURI', { CurrentURI: `x-rincon-queue:${c.uuid}#0`, CurrentURIMetaData: '' });
  }
  await av(c.ip, 'Play', { Speed: 1 });
}
const room = id => { const z = zones.find(x => x.uuid === id); if (!z) throw new Error(tr('Głośnik jest niedostępny')); return z; };

const born = time.mono(), early = () => time.mono() - born < 12000; // tuż po starcie urządzenia dopiero się zgłaszają
module.exports = {
  start() {
    if (settings.ip) hosts.add(String(settings.ip).trim());
    status(tr('Szukam głośników'), 'busy');
    const hit = ip => { if (!hosts.has(ip)) { hosts.add(ip); if (!zones.length) poll(); } };
    net.mdns('_sonos._tcp', s => hit(s.ip));
    const ssdp = net.udp(0, (b, ip) => { if (/Sonos|ZonePlayer/.test(bytes.text(b))) hit(ip); });
    const ask = () => {
      if (!zones.length) ssdp.send(bytes.from('M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nMAN: "ssdp:discover"\r\nMX: 1\r\nST: urn:schemas-upnp-org:device:ZonePlayer:1\r\n\r\n'), '239.255.255.250', 1900);
    };
    ask(); setInterval(ask, 15000); setInterval(poll, 3000); setInterval(favourites, 600000); poll();
  },
  async action(id, what, value) {
    id = id.replace(/\.cover$/, '');
    if (id.startsWith('fav.')) {
      const f = favs.find(x => 'fav.' + x.id === id);
      if (!f) throw new Error(tr('Nie ma już tej pozycji w ulubionych'));
      await playFav(f, room(what.slice(5)));
      return void setTimeout(poll, 500);
    }
    if (what === 'chime') return this.chime(id);
    const z = room(id), c = coordOf(z), s = live[z.uuid] || {};
    if (/^pick:(favs|albums|playlists)$/.test(what)) {
      const f = favs.find(x => x.id === value);
      if (!f) throw new Error(tr('Nie ma już tej pozycji w ulubionych'));
      await playFav(f, z);
      return void setTimeout(poll, 500);
    }
    if (what === 'pick:songs' && /^\d+$/.test(value)) {
      await av(c.ip, 'Seek', { Unit: 'TRACK_NR', Target: value });
      if (!s.playing) await av(c.ip, 'Play', { Speed: 1 });
      s.pos = 0; s.at = Date.now();
      return void setTimeout(poll, 500);
    }
    if (what === 'pick:songs') { // bez kolejki; lista może nie znać jeszcze poprzedniego skoku
      const to = { prev: -1, now: 0, next: 1 }[value] || 0, was = live[c.uuid] || s, n = to - (Date.now() - was.shiftAt < 5000 ? was.shift || 0 : 0);
      for (let i = 0; i < Math.abs(n); i++) await av(c.ip, n > 0 ? 'Next' : 'Previous');
      was.shift = to; was.shiftAt = Date.now(); s.pos = 0; s.at = Date.now();
      return void setTimeout(poll, 700);
    }
    if (what === 'toggle') what = s.playing ? 'pause' : 'play';
    if (what === 'mute') { await soap(z.ip, 'rc', 'SetMute', { InstanceID: 0, Channel: 'Master', DesiredMute: s.muted ? 0 : 1 }); s.muted = !s.muted; }
    else if (what === 'play') { await av(c.ip, 'Play', { Speed: 1 }); s.playing = true; }
    else if (what === 'stop') { await av(c.ip, 'Stop'); s.playing = false; s.sent = null; }
    else if (what === 'pause') { await av(c.ip, 'Pause'); s.playing = false; }
    else { await av(c.ip, what === 'next' ? 'Next' : 'Previous'); s.pos = 0; s.at = Date.now(); }
    publish(); setTimeout(poll, 700);
  },
  // Radio internetowe z innego modułu. Sonos przyjmuje je tylko pod własną nazwą protokołu.
  async play(id, m) {
    const z = room(id), c = coordOf(z), s = live[z.uuid] = live[z.uuid] || {}, uri = m.url.replace(/^https?:/i, 'x-rincon-mp3radio:');
    const meta = '<DIDL-Lite xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/" xmlns:r="urn:schemas-rinconnetworks-com:metadata-1-0/" xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/">'
      + `<item id="R:0/0/0" parentID="R:0/0" restricted="true"><dc:title>${xml.encode(m.title)}</dc:title><upnp:class>object.item.audioItem.audioBroadcast</upnp:class><desc id="cdudn" nameSpace="urn:schemas-rinconnetworks-com:metadata-1-0/">SA_RINCON65031_</desc></item></DIDL-Lite>`;
    await av(c.ip, 'SetAVTransportURI', { CurrentURI: uri, CurrentURIMetaData: meta });
    await av(c.ip, 'Play', { Speed: 1 });
    s.sent = { url: m.url, uri, until: Date.now() + 5000 }; s.playing = true;
    publish(); setTimeout(poll, 700);
  },
  async chime(id) {
    const z = room(id), c = coordOf(z), s = live[z.uuid] || {};
    try { // nowsze głośniki mają własny dzwonek, który gra na tle muzyki
      const w = await ws({ host: z.ip, port: 1443, tls: true, path: '/websocket/api', timeout: 4000, headers: { 'X-Sonos-Api-Key': '123e4567-e89b-12d3-a456-426655440000', 'Sec-WebSocket-Protocol': 'v1.api.smartspeaker.audio' } });
      try {
        const answer = new Promise((ok, no) => { w.onMessage = ok; w.onClose = () => no(new Error('ws')); setTimeout(() => no(new Error('ws')), 4000); });
        w.send(JSON.stringify([{ namespace: 'audioClip:1', command: 'loadAudioClip', playerId: z.uuid }, { name: 'KlikarOS', appId: 'net.barniak.klikaros', clipType: 'CHIME' }]));
        if (!(JSON.parse(await answer)[0] || {}).success) throw new Error('ws');
        return;
      } finally { w.onClose = null; w.close(); }
    } catch (e) { /* starszy głośnik dostaje nagranie z panelu */ }
    if (s.playing) throw new Error(tr('Ten głośnik nie umie zagrać sygnału w trakcie muzyki'));
    const was = await av(c.ip, 'GetMediaInfo'), at = await av(c.ip, 'GetPositionInfo'), uri = xml.tag(was, 'CurrentURI');
    if (/^x-sonos-vli:/.test(uri)) throw new Error(tr('Ten głośnik nie umie zagrać sygnału w trakcie muzyki')); // połączenia z aplikacją Spotify nie da się przywrócić
    try {
      await av(c.ip, 'SetAVTransportURI', { CurrentURI: boards.chime(c.ip), CurrentURIMetaData: '' });
      await av(c.ip, 'Play', { Speed: 1 });
      await sleep(3500);
    } finally { // potem głośnik ma mieć to, co przedtem
      if (uri) await av(c.ip, 'SetAVTransportURI', { CurrentURI: uri, CurrentURIMetaData: xml.tag(was, 'CurrentURIMetaData') });
    }
    if (/^x-rincon-queue:/.test(uri)) try { await av(c.ip, 'Seek', { Unit: 'TRACK_NR', Target: xml.tag(at, 'Track') }); await av(c.ip, 'Seek', { Unit: 'REL_TIME', Target: xml.tag(at, 'RelTime') }); } catch (e) { /* pusta kolejka */ }
  },
  async level(id, what, v) {
    const z = room(id), s = live[z.uuid] = live[z.uuid] || {};
    if (what === 'position') {
      await av(coordOf(z).ip, 'Seek', { Unit: 'REL_TIME', Target: hms(v) });
      s.pos = v; s.at = Date.now(); s.seek = s.at + 2000;
      return publish();
    }
    s.hold = Date.now() + 2000;
    await soap(z.ip, 'rc', 'SetVolume', { InstanceID: 0, Channel: 'Master', DesiredVolume: Math.round(v) });
    s.volume = Math.round(v); publish();
  }
};
