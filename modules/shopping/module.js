// Lista leży na panelu, a z kluczem Todoist w projekcie na tym koncie, który wtedy jest jedynym źródłem prawdy.
const same = (a, b) => a.trim().toLowerCase() === b.trim().toLowerCase(), token = String(settings.token || '').trim();
const goods = []; for (const x of String(settings.items || '').split('\n').map(s => s.trim()).filter(Boolean)) if (!goods.some(y => same(x, y))) goods.push(x);
let list = (store.get('list') || []).map(x => token ? x : Object.assign(x, { far: '' })); // {id, name, done, far}; far to numer zadania w Todoist
let project = '', error = '', shown = '', busy = Promise.resolve();
const save = () => store.set('list', list);
const uid = () => bytes.hex(crypto.random(4));

function publish() {
  const todo = list.filter(x => !x.done), rows = [{ id: 'list', name: tr('Lista zakupów'), label: tr('Zakupy'), kind: 'checklist', icon: 'cart', detail: tr('lista'), link: token ? 'Todoist' : '', state: 'info', big: todo.length ? String(todo.length) : '',
    status: todo.length ? todo.map(x => x.name).join(', ') : tr('Lista jest pusta'), checks: list.map(x => ({ id: x.id, name: x.name, done: !!x.done })), actions: [{ id: 'clear', label: tr('Usuń kupione') }],
    when: [{ id: 'some', label: tr('Coś trafi na pustą listę'), on: todo.length > 0 }] }];
  for (const g of goods) {
    const on = todo.some(x => same(x.name, g));
    rows.push({ id: 'g.' + g, of: 'list', part: g, name: g, kind: 'check', icon: on ? 'check' : 'cart', detail: tr('produkt'), state: on ? 'on' : 'off', status: on ? tr('Na liście') : tr('Nie ma na liście'), actions: [{ id: 'toggle', label: tr('Dopisz lub wykreśl') }, { id: 'add', label: tr('Dopisz') }, { id: 'remove', label: tr('Wykreśl') }] });
  }
  const s = JSON.stringify(rows);
  if (s !== shown) { shown = s; entities.set(rows); }
  status(error || tr('Na liście: ') + todo.length, !error);
}

// ---- Todoist ----
async function cloud(method, path, body) {
  const r = await http({ method, url: 'https://api.todoist.com/api/v1/' + path, headers: { Authorization: 'Bearer ' + token, 'Content-Type': 'application/json' }, body: body ? JSON.stringify(body) : '', timeout: 15000 });
  if (r.status === 401 || r.status === 403) throw new Error(tr('Todoist nie przyjął klucza'));
  if (r.status >= 300 && !(r.status === 404 && /close|DELETE/.test(method + path))) throw new Error(tr('Todoist odpowiada błędem ') + r.status);
  return r.body && r.status < 300 ? JSON.parse(r.body) : null;
}
async function pages(path) {
  let out = [], next = '';
  for (let i = 0; i < 10; i++) {
    const j = await cloud('GET', `${path}${path.includes('?') ? '&' : '?'}limit=200${next && '&cursor=' + encodeURIComponent(next)}`);
    out = out.concat(j.results || []); next = j.next_cursor || '';
    if (!next) break;
  }
  return out;
}
async function sync() {
  const want = String(settings.project || '').trim() || tr('Zakupy');
  if (!project) project = ((await pages('projects')).find(p => same(p.name, want)) || await cloud('POST', 'projects', { name: want })).id;
  for (const x of list.filter(x => x.done && x.far)) { await cloud('POST', `tasks/${x.far}/close`); x.far = ''; }
  for (const x of list.filter(x => !x.done && !x.far)) {
    x.far = (await cloud('POST', 'tasks', { content: x.name, project_id: project })).id;
    if (!list.includes(x)) await cloud('POST', `tasks/${x.far}/close`); // ktoś zdążył wykreślić
    save();
  }
  const far = await pages('tasks?project_id=' + project), closing = list.filter(x => x.done && x.far); // lista mogła się zmienić w trakcie rozmowy z serwerem
  const next = far.filter(t => !closing.some(x => x.far === t.id)).map(t => ({ id: (list.find(x => x.far === t.id) || { id: 'z' + t.id }).id, name: t.content, far: t.id })).concat(closing, list.filter(x => !x.done && !x.far)), was = JSON.stringify(list);
  list = next;
  if (JSON.stringify(list) !== was) save();
  error = '';
}
// Zmiany idą po kolei, żeby odczyt nie cofnął właśnie dopisanego produktu.
const run = () => token ? busy = busy.then(async () => { try { await sync(); } catch (e) { error = String(e.message || e); project = ''; } publish(); }) : null;

function put(name) {
  name = String(name || '').replace(/\s+/g, ' ').trim().slice(0, 60);
  if (!name) throw new Error(tr('Wpisz nazwę produktu'));
  const x = list.find(y => same(y.name, name));
  if (x && !x.done) return;
  if (x && x.far) { x.done = false; return; } // to samo zadanie w Todoist, więc nie powstanie drugie
  if (list.length >= 100) throw new Error(tr('Lista jest pełna'));
  list = list.filter(y => y !== x).concat({ id: uid(), name });
}
module.exports = {
  suggest(field, text) { return tr('Mleko, Chleb, Jajka, Masło, Ser, Jogurt, Kawa, Herbata, Cukier, Mąka, Ryż, Makaron, Ziemniaki, Cebula, Pomidory, Banany, Jabłka, Woda, Papier toaletowy, Ręczniki papierowe, Płyn do naczyń, Kapsułki do zmywarki, Proszek do prania, Worki na śmieci, Karma').split(', ').filter(x => x.toLowerCase().includes(text.toLowerCase())).map(value => ({ value })); },
  async start() { publish(); if (!token) return; for (;;) { await run(); await sleep(error ? 120000 : 60000); } },
  action(id, what, value) {
    if (id === 'list') {
      const x = list.find(y => y.id === value);
      if (what === 'add') put(value);
      else if (what === 'clear') list = list.filter(y => !y.done || y.far);
      else if (what === 'check' && x) x.done = !x.done;
    } else {
      const name = goods.find(g => 'g.' + g === id), on = name && list.find(x => !x.done && same(x.name, name));
      if (!name) throw new Error(tr('Nie ma już tego produktu'));
      if (!on && what !== 'remove') put(name);
      else if (on && what !== 'add') { if (on.far) on.done = true; else list = list.filter(x => x !== on); }
    }
    save(); publish(); run();
  }
};
