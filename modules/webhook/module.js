const rows = s => String(s || '').split('\n').map(l => l.trim()).filter(Boolean);
const heads = rows(settings.headers).map(l => /^([^|]+)\|\s*([\w-]+)\s*:\s*(.*)$/.exec(l)).filter(Boolean).map(m => ({ host: m[1].trim().toLowerCase(), name: m[2], value: m[3].trim() }));
const list = [], bad = [];
for (const l of rows(settings.requests)) {
  const m = /^([^|]+)\|\s*(?:(GET|POST|PUT|PATCH|DELETE)\s+)?(https?:\/\/[^\s|]+)\s*(?:\|\s*([\s\S]*))?$/i.exec(l);
  if (!m) { bad.push(l.split('|')[0].trim()); continue; }
  let id = m[1].trim();
  while (list.some(x => x.id === id)) id += '+';
  list.push({ id, name: m[1].trim(), method: (m[2] || 'GET').toUpperCase(), url: m[3], body: m[4] || '', last: tr('Jeszcze nieużyte') });
}

function publish() {
  entities.set(list.map(x => ({ id: x.id, name: x.name, kind: 'button', icon: 'send', state: 'info', detail: tr('własny adres'), status: x.last, actions: [{ id: 'run', label: tr('Wywołaj') }] })));
}

module.exports = {
  start() {
    publish();
    if (bad.length) status(tr('Nie rozumiem wiersza: ') + bad.join(', '), false);
    else if (!list.length) status(tr('Dodaj pierwsze polecenie'), false);
    else status(tr('Polecenia: ') + list.length);
  },
  async action(id) {
    const x = list.find(y => y.id === id);
    if (!x) throw new Error(tr('Nie ma już tego polecenia'));
    const host = /^https?:\/\/(?:[^/@]*@)?([^/:?#]+)/i.exec(x.url)[1].toLowerCase(), headers = {};
    if (x.body) headers['Content-Type'] = /^[[{]/.test(x.body) ? 'application/json' : 'application/x-www-form-urlencoded';
    for (const h of heads) if (h.host === host) headers[h.name] = h.value;
    const p = time.parts(Date.now(), ''), at = `${p.hour}:${String(p.minute).padStart(2, '0')}`;
    try {
      const r = await http({ method: x.method, url: x.url, headers, body: x.body });
      if (r.status >= 400) throw new Error(tr('serwer odpowiedział błędem ') + r.status);
      x.last = tr('Wykonane o ') + at;
    } catch (e) { x.last = `O ${at}: ${e.message}`; throw e; } finally { publish(); }
  }
};
