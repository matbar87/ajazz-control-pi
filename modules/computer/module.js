const rows = s => String(s || '').split('\n').map(l => l.split('|').map(x => x.trim())).filter(l => l[0] && l[1]);
const macOf = s => { const h = String(s || '').replace(/[^0-9a-f]/gi, ''); return h.length === 12 ? h.toLowerCase() : ''; };
const off = {};
for (const [name, url] of rows(settings.off)) off[name] = url;
const saved = store.get('macs') || {}, list = [];
for (const [name, ip, mac] of rows(settings.list)) {
  if (!/^\d+\.\d+\.\d+\.\d+$/.test(ip) || list.some(x => x.name === name)) continue;
  list.push({ name, ip, mac: macOf(mac) || macOf(saved[name + ' ' + ip]), state: '', until: 0 });
}
const udp = list.length ? net.udp(0, () => {}) : null;

function publish() {
  entities.set(list.map(c => {
    const wait = c.until > Date.now(), on = c.state === 'up' || c.state === 'silent';
    return {
      id: c.name, name: c.name, kind: 'switch', icon: 'computer', detail: tr('komputer'), link: tr('Lokalnie'), state: on ? 'on' : 'off',
      big: wait && c.want !== on ? '…' : '',
      status: wait && c.want !== on ? (c.want ? tr('Uruchamia się') : tr('Wyłącza się')) : c.state === 'up' ? tr('Włączony') : on ? tr('Włączony (zapora nie odpowiada)') : c.state ? tr('Wyłączony') : tr('Sprawdzam'),
      actions: [{ id: 'toggle', label: off[c.name] ? tr('Włącz lub wyłącz') : tr('Włącz') }, { id: 'on', label: tr('Włącz') }].concat(off[c.name] ? [{ id: 'off', label: tr('Wyłącz') }] : [])
    };
  }));
}
async function check(c) {
  try {
    const r = await net.alive(c.ip);
    c.state = r.state;
    if (!c.mac && macOf(r.mac)) { c.mac = saved[c.name + ' ' + c.ip] = macOf(r.mac); store.set('macs', saved); }
  } catch (e) { c.state = 'down'; }
}

module.exports = {
  async start() {
    if (!list.length) return status(tr('Wpisz nazwę i adres komputera'), false);
    status(tr('Komputery: ') + list.length);
    publish();
    for (let n = 0; ; n++) {
      const now = Date.now(), some = list.filter(c => n % 5 === 0 || c.until > now);
      await Promise.all(some.map(check));
      if (some.length) publish();
      await sleep(3000);
    }
  },
  async action(id, what) {
    const c = list.find(x => x.name === id);
    if (!c) throw new Error(tr('Nie ma już tego komputera w ustawieniach'));
    if (what === 'toggle') what = (c.state === 'up' || c.state === 'silent') && off[c.name] ? 'off' : 'on';
    c.want = what === 'on'; c.until = Date.now() + 90000;
    if (what === 'off') {
      const r = await http({ url: off[c.name] });
      if (r.status >= 400) throw new Error(tr('Komputer odpowiedział błędem ') + r.status);
      return publish();
    }
    if (!c.mac) { c.until = 0; throw new Error(tr('Nie znam adresu MAC. Wpisz go w ustawieniach albo raz włącz komputer ręcznie')); }
    const one = bytes.fromHex(c.mac), pack = bytes.concat(bytes.fromHex('ffffffffffff'), ...Array(16).fill(one));
    for (let i = 0; i < 3; i++) {
      for (const ip of ['255.255.255.255', c.ip.replace(/\d+$/, '255')]) udp.send(pack, ip, 9);
      await sleep(150);
    }
    publish();
  }
};
