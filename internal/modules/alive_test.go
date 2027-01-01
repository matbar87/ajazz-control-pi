package modules

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/core"
	"github.com/matbar87/klikaros/internal/mdns"
)

// Moduł na próbę: bez sieci (settings.net) nie działa i niczego nie zgłasza, tak jak moduły z kontem tuż po starcie.
const flaky = `module.exports = {
  start() {
    store.set('starts', (store.get('starts') || 0) + 1);
    if (!store.get('net')) { entities.set([]); return status('Brak sieci', store.get('stop') ? 'stop' : false); }
    entities.set((store.get('list') || ['a', 'b']).map(id => ({ id, name: 'Lampa ' + id, icon: 'lamp', kind: 'light', state: 'on', actions: [{ id: 'toggle', label: 'x' }] })));
    status('Działa');
  },
  setup(step, q) { store.set('list', ['a']); entities.set([{ id: 'a', name: 'Lampa a', icon: 'lamp', kind: 'light', state: 'on' }]); return { message: 'ok' }; }
};`

func TestAlive(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pkg := Package{Manifest: Manifest{ID: "proba", Name: "Próba", Version: "1.0.0", API: 1, Permissions: Permissions{LAN: true}, Setup: []Step{{ID: "drop", List: true}}}, Code: flaky}
	boot := func(ready chan struct{}) *Manager {
		cfg, err := config.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		m := &Manager{Cfg: cfg, Engine: core.New(cfg), Dir: dir + "/moduly", Host: &Host{Client: http.DefaultClient, MDNS: mdns.New(ctx, 80, "ajazz-alive"), Boards: NewBoards(1)}}
		if ready != nil {
			m.Ready = ready
		}
		m.Init([]Package{pkg})
		return m
	}
	lamp := func(m *Manager, id string) string {
		for _, x := range m.Engine.Entities() {
			if x.ID == "proba:"+id {
				return x.Name + " " + x.State
			}
		}
		return ""
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("nie doczekałem się: " + what)
			}
		}
	}
	data := func(m *Manager) map[string]any { return m.Host.Load("proba") }
	network := func(m *Manager, on bool) {
		d := data(m)
		if d == nil {
			d = map[string]any{}
		}
		d["net"] = on
		if err := m.Host.Save("proba", d); err != nil {
			t.Fatal(err)
		}
	}

	// Pierwszy raz: moduł nigdy nie działał, więc nikt go nie uruchamia w kółko.
	m := boot(nil)
	until("pierwszy start", func() bool { return m.States()["proba"].Status == "Brak sieci" })
	m.check(time.Now())
	m.check(time.Now().Add(time.Hour))
	if n := data(m)["starts"]; n != 1.0 {
		t.Errorf("nieustawiony moduł wystartował %v razy", n)
	}
	m.StopAll()
	network(m, true)
	m = boot(nil)
	until("działa", func() bool { return lamp(m, "b") == "Lampa b on" })
	m.check(time.Now()) // zapamiętuje urządzenia
	m.StopAll()

	// Po włączeniu panelu sieci jeszcze nie ma: moduł czeka, a urządzenia już są na klawiszach.
	network(m, false)
	ready := make(chan struct{})
	m = boot(ready)
	if s := m.States()["proba"]; s.Status != "Czekam na sieć" || !s.Busy || lamp(m, "b") != "Lampa b offline" {
		t.Errorf("czekanie: %+v %q", s, lamp(m, "b"))
	}
	close(ready)
	until("start bez internetu", func() bool { return m.States()["proba"].Status == "Brak sieci" })
	if lamp(m, "b") != "Lampa b offline" {
		t.Error("urządzenie zniknęło, gdy moduł nie mógł się połączyć")
	}
	now := time.Now()
	m.check(now)
	m.check(now.Add(time.Minute))
	if m.States()["proba"].Status != "Brak sieci" {
		t.Error("za wcześnie na ponowne uruchomienie")
	}
	m.mu.Lock()
	m.mod["proba"].run.store["net"] = true
	_ = m.Host.Save("proba", m.mod["proba"].run.store)
	m.mu.Unlock()
	m.check(now.Add(3 * time.Minute))
	until("samo wróciło", func() bool { return lamp(m, "b") == "Lampa b on" && m.States()["proba"].OK })

	// Gdy choć jedno urządzenie działa albo moduł czeka na użytkownika, zostaje w spokoju.
	set := func(key string, v any) {
		e := m.mod["proba"]
		e.run.store[key] = v
		_ = m.Host.Save("proba", e.run.store)
	}
	starts := func() any { return data(m)["starts"] }
	before := starts()
	m.setStatus("proba", State{Status: "Połączone: 1 z 2"})
	for i := range 5 {
		m.check(now.Add(time.Duration(i) * 10 * time.Hour))
	}
	m.setEntities("proba", nil)
	m.setStatus("proba", State{Status: "Złe hasło", stop: true})
	for i := range 5 {
		m.check(now.Add(time.Duration(i) * 10 * time.Hour))
	}
	if starts() != before {
		t.Errorf("zbędne uruchomienia: %v, potem %v", before, starts())
	}
	// Po zmianie ustawień nie zostają urządzenia, których już nie ma.
	set("net", false)
	if err := m.Configure("proba", nil); err != nil {
		t.Fatal(err)
	}
	until("po zmianie ustawień", func() bool { return m.States()["proba"].Status == "Brak sieci" })
	m.check(now.Add(99 * time.Hour))
	if lamp(m, "b") != "" || len(m.known["proba"]) != 0 || m.States()["proba"].Status != "Brak sieci" {
		t.Errorf("po zmianie ustawień: %q %v", lamp(m, "b"), m.known)
	}
	m.StopAll()
	network(m, true)
	m = boot(nil)
	until("znowu działa", func() bool { return lamp(m, "b") == "Lampa b on" })
	m.check(time.Now())

	// Usunięte przez użytkownika nie wraca po ponownym uruchomieniu.
	if _, err := m.Setup("proba", "drop", nil); err != nil {
		t.Fatal(err)
	}
	m.StopAll()
	network(m, false)
	m = boot(make(chan struct{}))
	defer m.StopAll()
	if lamp(m, "a") != "Lampa a offline" || lamp(m, "b") != "" {
		t.Errorf("po usunięciu: %q %q", lamp(m, "a"), lamp(m, "b"))
	}
}

// Urządzenie, którego działający moduł już nie zgłasza, po pewnym czasie znika.
// Moduł, który zawiesza się raz za razem, nie zostaje wyłączony na zawsze: panel próbuje coraz rzadziej, a użytkownik od razu.
func TestCrashes(t *testing.T) {
	old := jobLimit
	jobLimit = 500 * time.Millisecond // zdrowy moduł musi zdążyć także na obciążonym serwerze
	defer func() { jobLimit = old }()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cfg, err := config.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := &Manager{Cfg: cfg, Engine: core.New(cfg), Dir: t.TempDir(), Host: &Host{Client: http.DefaultClient, MDNS: mdns.New(ctx, 80, "ajazz-alive"), Boards: NewBoards(1)}}
	m.Init([]Package{{Manifest: Manifest{ID: "proba", Name: "Próba", Version: "1.0.0", API: 1, Permissions: Permissions{}},
		Code: "module.exports={start(){store.set('n',(store.get('n')||0)+1);status('Działa');if(!store.get('ok'))for(;;){}},setup(){return {message:'tak'}}}"}})
	defer m.StopAll()
	starts := func() any { return m.Host.Load("proba")["n"] }
	dead := func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.mod["proba"].run == nil && m.mod["proba"].crashes > maxCrashes
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(15 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("nie doczekałem się: "+what, starts())
			}
		}
	}
	until("koniec prób", dead)
	now := time.Now()
	m.check(now)
	m.check(now.Add(time.Minute))
	if starts() != 4.0 {
		t.Errorf("starty: %v", starts())
	}
	m.check(now.Add(3 * time.Minute))
	until("piąta próba", func() bool { return starts() == 5.0 && dead() })
	d := m.Host.Load("proba")
	d["ok"] = true
	_ = m.Host.Save("proba", d)
	if _, err := m.Setup("proba", "x", nil); err != nil {
		t.Errorf("ustawienia nie uruchomiły modułu: %v", err)
	}
	until("działa", func() bool { s := m.States()["proba"]; return s.OK && s.Status == "Działa" })
}

func TestGhost(t *testing.T) {
	m := &Manager{mod: map[string]*entry{}, known: map[string][]core.Entity{}, Dir: t.TempDir()}
	cfg, err := config.Open(m.Dir)
	m.Cfg = cfg
	if err != nil {
		t.Fatal(err)
	}
	m.Engine = core.New(cfg)
	if err := cfg.Update(func(c *config.Config) error {
		c.Layout.Pages[0].Keys[0] = &config.Key{Entity: "x:na klawiszu"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	m.mod["x"] = &entry{run: &Runtime{}, ok: true, live: []core.Entity{{ID: "a"}}, ghosts: []core.Entity{{ID: "a"}, {ID: "b"}, {ID: "na klawiszu"}}, health: health{started: now}}
	m.check(now.Add(time.Minute))
	if len(m.known["x"]) != 3 {
		t.Errorf("zapamiętane: %v", m.known["x"])
	}
	m.check(now.Add(ghostTime + time.Minute))
	m.check(now.Add(ghostTime + time.Minute))
	if g := m.mod["x"].ghosts; len(m.known["x"]) != 2 || len(g) != 1 || g[0].ID != "na klawiszu" || g[0].Status != notSeen {
		t.Errorf("po czasie: %v", m.known["x"])
	}
}
