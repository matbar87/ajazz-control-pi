// Telefon poznajemy po adresie karty Wi‑Fi (MAC), bo adres IP potrafi się zmienić.
const wait = (+settings.delay || 15) * 60000, mac = s => String(s || '').toLowerCase();
let people = store.get('people') || []; // {name, mac, ip, home, at}
for (const p of people) { p.seen = time.mono(); p.sure = false; } // po uruchomieniu nikt nie wychodzi tylko dlatego, że panel nie patrzył
let swept = -1e9, blind = false, shown = '';
const save = () => store.set('people', people.map(p => ({ name: p.name, mac: p.mac, ip: p.ip, home: p.home, at: p.at })));
const clock = t => { const p = time.parts(t, ''), n = time.parts(Date.now(), ''), h = `${p.hour}:${String(p.minute).padStart(2, '0')}`; return p.day === n.day && p.month === n.month ? h : dayMonth(p.day, p.month) + ', ' + h; };

function publish() {
  const sure = people.filter(p => p.sure), home = sure.filter(p => p.home), rows = [], known = people.length > 0 && sure.length === people.length && !blind;
  rows.push({ id: 'any', name: tr('Ktoś w domu'), label: !known ? tr('Domownicy') : home.length ? tr('W domu') : tr('Pusto'), kind: 'value', icon: 'people', detail: tr('obecność'), state: !known ? 'offline' : home.length ? 'on' : 'off', big: known && home.length ? String(home.length) : '',
    status: !people.length ? tr('Dodaj pierwszą osobę') : blind ? tr('Brak połączenia z domową siecią') : !known ? tr('Sprawdzam') : home.length ? tr('W domu: ') + home.map(p => p.name).join(', ') : tr('Nikogo nie ma'),
    when: [{ id: 'empty', label: tr('Wszyscy wyjdą'), on: known && !home.length }, { id: 'first', label: tr('Ktoś wróci do pustego domu'), on: known && home.length > 0 }] });
  for (const p of people) rows.push({ id: 'p.' + p.name, of: 'any', part: p.name, name: p.name, kind: 'value', icon: 'user', detail: tr('osoba'), state: !p.sure || blind ? 'offline' : p.home ? 'on' : 'off', label: p.name,
    status: blind ? tr('Brak połączenia z domową siecią') : !p.sure ? tr('Sprawdzam') : (p.home ? tr('W domu') : tr('Poza domem')) + (p.at ? tr(' od ') + clock(p.at) : ''),
    when: [{ id: 'back', label: tr('Wróci do domu'), on: p.sure && !!p.home }, { id: 'left', label: tr('Wyjdzie z domu'), on: p.sure && !p.home }] });
  const s = JSON.stringify(rows);
  if (s === shown) return;
  shown = s; entities.set(rows); status(rows[0].status, people.length ? !blind : 'stop');
}
// Inna lista domowników to nie czyjeś wyjście ani powrót, więc reguły dostają ten stan jako zastany.
const renew = () => { shown = ''; entities.set([]); publish(); };
function set(p, home) {
  if (p.sure && p.home === home) return;
  const change = p.home !== home;
  p.sure = true; p.home = home;
  if (change) { p.at = Date.now(); if (people.includes(p)) save(); }
}
async function check() {
  const gate = net.gateway(), lost = !gate || (await net.alive(gate)).state === 'down', now = () => time.mono();
  if (lost !== blind) { blind = lost; if (!lost) for (const p of people) p.seen = now(); } // to nie domownicy zniknęli, tylko panel stracił sieć
  if (blind) return publish();
  const here = async p => p.ip && mac((await net.alive(p.ip)).mac) === p.mac;
  for (const p of people) if (await here(p)) { p.seen = now(); set(p, true); }
  const gone = people.filter(p => now() - p.seen > 60000 || !p.sure);
  if (gone.length && now() - swept > 180000) { // telefon mógł dostać inny adres
    const all = await net.devices(); swept = now();
    for (const p of gone) { const d = all.find(x => mac(x.mac) === p.mac); if (d) { if (d.ip !== p.ip) { p.ip = d.ip; save(); } p.seen = now(); set(p, true); } }
  }
  for (const p of people) if (now() - p.seen > wait || !p.sure && p.home === false) set(p, false);
  publish();
}
function add(name, d) {
  name = String(name || '').trim().slice(0, 20);
  if (!name) throw new Error(tr('Wpisz imię'));
  if (people.some(p => p.name === name && p.mac !== mac(d.mac))) throw new Error(tr('Ktoś o takim imieniu już jest na liście'));
  people = people.filter(p => p.mac !== mac(d.mac)).concat({ name, mac: mac(d.mac), ip: d.ip, home: true, at: 0, seen: time.mono(), sure: true });
  save(); renew();
  return { message: tr('Dodano: ') + name };
}
module.exports = {
  async suggest(field, text) {
    if (field === 'drop') return people.map(p => ({ value: p.name, note: p.ip }));
    const q = text.toLowerCase(), all = await net.devices(), gate = net.gateway();
    return all.filter(d => d.ip !== gate && !people.some(p => p.mac === mac(d.mac))).map(d => ({ value: mac(d.mac), label: d.name || d.ip, note: d.name ? d.ip : mac(d.mac) })).filter(x => `${x.value} ${x.label} ${x.note}`.toLowerCase().includes(q)).slice(0, 60);
  },
  async setup(step, q) {
    if (step === 'drop') {
      if (!people.some(p => p.name === q.name)) throw new Error(tr('Nie ma takiej osoby'));
      people = people.filter(p => p.name !== q.name); save(); renew();
      return { message: tr('Usunięto: ') + q.name };
    }
    if (step === 'me') {
      const ip = q['@ip'] || '', d = /^\d+\.\d+\.\d+\.\d+$/.test(ip) ? await net.alive(ip) : {};
      if (!d.mac) throw new Error(tr('Nie widzę tego telefonu w sieci panelu. Wyłącz VPN i dane komórkowe, połącz się z domowym Wi‑Fi i spróbuj jeszcze raz'));
      return add(q.name, { ip, mac: d.mac });
    }
    const want = mac(q.device).trim();
    if (!/^([0-9a-f]{2}:){5}[0-9a-f]{2}$/.test(want)) throw new Error(tr('Wybierz urządzenie z listy'));
    const d = (await net.devices()).find(x => mac(x.mac) === want);
    return add(q.name, d || { mac: want, ip: '' });
  },
  async start() {
    publish();
    for (;;) { if (people.length) { try { await check(); } catch (e) { log(String(e.message || e)); } } await sleep(people.some(p => !p.home) ? 20000 : 45000); }
  }
};
