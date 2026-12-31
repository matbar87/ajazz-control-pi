// Stoper i minutniki liczą czas zegarem time.mono(), więc przestawienie godziny ich nie psuje.
const lines = s => String(s || '').split('\n').map(l => l.split('=').map(x => x.trim())).filter(l => l[0] && l[1]);
// Identyfikator pochodzi z nazwy, więc klawisz trafia w swój minutnik także po zmianie kolejności na liście.
const used = {}, uid = s => { while (used[s]) s += '+'; used[s] = true; return s; };
const two = n => String(n).padStart(2, '0');
const span = s => s >= 3600 ? `${Math.floor(s / 3600)}:${two(Math.floor(s / 60) % 60)}:${two(s % 60)}` : `${Math.floor(s / 60)}:${two(s % 60)}`;
// Własny minutnik: pokrętło ustawia minuty, naciśnięcie przechodzi do sekund, a kolejne uruchamia odliczanie.
const own = Object.assign({ id: 'own', name: 'Własny minutnik', min: 5, sec: 0 }, store.get('own'), { end: 0, part: '', touched: -1e9 });
const watch = { run: false, sum: 0, from: 0 };
const timers = lines(settings.timers).map(([name, min]) => ({ id: uid('t.' + name), name, len: Math.round(parseFloat(min.replace(',', '.')) * 60000), end: 0, left: 0 })).filter(t => t.len > 0 && t.len < 86400000);
const zones = [], bad = [];
for (const [name, zone] of lines(settings.zones)) { try { time.parts(0, zone); zones.push([name, zone, uid('z.' + name)]); } catch (e) { bad.push(name); } }
const MONTHS = ['stycznia', 'lutego', 'marca', 'kwietnia', 'maja', 'czerwca', 'lipca', 'sierpnia', 'września', 'paźdz.', 'listopada', 'grudnia'];
const DAYS = ['Niedziela', 'Poniedziałek', 'Wtorek', 'Środa', 'Czwartek', 'Piątek', 'Sobota'];

function tick() {
  const now = time.mono(), out = [], w = watch.sum + (watch.run ? now - watch.from : 0);
  out.push({ id: 'stopwatch', name: 'Stoper', kind: 'timer', icon: 'timer', state: watch.run ? 'on' : w ? 'info' : 'off', big: w || watch.run ? span(Math.floor(w / 1000)) : '',
    status: watch.run ? 'Mierzy ' + span(Math.floor(w / 1000)) : w ? 'Zatrzymany, ' + span(Math.floor(w / 1000)) : 'Gotowy',
    actions: [{ id: 'cycle', label: 'Start, stop, wyzeruj' }, { id: 'toggle', label: 'Start lub stop' }, { id: 'reset', label: 'Wyzeruj' }] });
  for (const t of timers) {
    if (t.end && t.end <= now) { t.end = 0; alert({ icon: 'timer', big: 'Koniec', text: t.name }); }
    const ms = t.end ? t.end - now : t.left, s = Math.ceil(ms / 1000);
    out.push({ id: t.id, name: t.name, kind: 'timer', icon: 'timer', state: t.end ? 'on' : t.left ? 'info' : 'off', big: ms ? span(s) : '', detail: 'minutnik ' + span(t.len / 1000),
      status: t.end ? 'Zostało ' + span(s) : t.left ? 'Wstrzymany, ' + span(s) : 'Gotowy',
      actions: [{ id: 'toggle', label: 'Start lub wyzeruj' }, { id: 'pause', label: 'Start lub pauza' }, { id: 'plus', label: 'Dodaj minutę' }, { id: 'reset', label: 'Wyzeruj' }] });
  }
  if (own.end && own.end <= now) { own.end = 0; alert({ icon: 'timer', big: 'Koniec', text: own.name }); }
  if (now - own.touched > 60000) own.part = ''; // porzucone ustawianie zaczyna się znowu od minut
  const o = own.end ? Math.ceil((own.end - now) / 1000) : own.min * 60 + own.sec, secs = own.part === 'sec';
  out.push({ id: own.id, name: own.name, kind: 'timer', icon: 'timer', state: own.end ? 'on' : 'info', big: span(o), label: own.end ? '' : secs ? 'Sekundy' : own.part ? 'Minuty' : '', detail: 'minutnik ustawiany pokrętłem',
    status: own.end ? 'Zostało ' + span(o) : `Ustawione ${span(o)}`,
    levels: [secs ? { id: 'set', label: 'Sekundy', value: own.sec, min: 0, max: 59, unit: ' s', step: 1 } : { id: 'set', label: 'Minuty', value: own.end ? Math.floor(o / 60) : own.min, min: 0, max: 180, unit: ' min', step: 1 }],
    actions: [{ id: 'step', label: 'Minuty, sekundy, start, stop' }, { id: 'toggle', label: 'Start lub stop' }, { id: 'reset', label: 'Zatrzymaj' }] });
  const p = time.parts(Date.now(), '');
  out.push({ id: 'date', name: 'Data', kind: 'value', state: 'info', icon: 'calendar', big: String(p.day), label: MONTHS[p.month - 1], status: `${DAYS[p.weekday]}, ${p.day} ${MONTHS[p.month - 1]}` });
  zones.forEach(([name, zone, id]) => { const z = time.parts(Date.now(), zone), h = `${two(z.hour)}:${two(z.minute)}`; out.push({ id, name, kind: 'value', state: 'info', icon: 'clock', big: h, detail: 'zegar', status: `${DAYS[z.weekday]}, ${h}` }); });
  entities.set(out);
}

module.exports = {
  start() { status(bad.length ? 'Nie znam strefy: ' + bad.join(', ') : 'Działa', !bad.length); tick(); setInterval(tick, 250); },
  action(id, what) {
    const now = time.mono();
    if (id === 'stopwatch') {
      const idle = !watch.run && watch.sum > 0;
      if (what === 'reset' || what === 'cycle' && idle) { watch.run = false; watch.sum = 0; }
      else if (watch.run) { watch.sum += now - watch.from; watch.run = false; }
      else { watch.from = now; watch.run = true; }
      return tick();
    }
    if (id === own.id) {
      if (own.end || what === 'reset') { own.end = 0; own.part = ''; }
      else if (what === 'step' && own.part !== 'sec') { own.part = 'sec'; own.touched = now; }
      else if (own.min || own.sec) { own.end = now + (own.min * 60 + own.sec) * 1000; own.part = ''; try { store.set('own', { min: own.min, sec: own.sec }); } catch (e) { /* odliczanie działa także bez zapisu */ } }
      else own.part = ''; // zero minut i zero sekund: wróć do minut
      return tick();
    }
    const t = timers.find(x => x.id === id);
    if (!t) return;
    const on = t.end > 0, left = on ? t.end - now : t.left;
    if (what === 'plus') { if (on || !left) t.end = now + Math.min(left + 60000, 86400000); else t.left = left + 60000; }
    else if (what === 'pause') { if (on) { t.left = left; t.end = 0; } else { t.end = now + (left || t.len); t.left = 0; } }
    else if (what === 'reset' || on || left) { t.end = 0; t.left = 0; }
    else t.end = now + t.len;
    tick();
  },
  level(id, _, v) {
    if (id !== own.id) return;
    const now = time.mono();
    v = Math.round(v);
    if (own.end) own.end = Math.max(now + 1000, own.end + (v - Math.floor(Math.ceil((own.end - now) / 1000) / 60)) * 60000); // w trakcie zmienia, ile zostało
    else { if (own.part === 'sec') own.sec = v; else { own.min = v; own.part = 'min'; } own.touched = now; }
    tick();
  }
};
