package modules

import (
	"bytes"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/core"
	"github.com/matbar87/klikaros/internal/lang"
)

// Żeby po włączeniu panelu wszystko wróciło samo: moduły czekają na sieć i dobrą godzinę, urządzenia znane z poprzedniego
// razu od początku są na klawiszach, a moduł, który działał i przestał, jest co jakiś czas uruchamiany od nowa.

const (
	readyLimit = time.Minute      // dłużej na sieć nie czekamy, bo urządzenia w domu mogą działać bez internetu
	ghostTime  = 10 * time.Minute // tyle czasu ma działający moduł, żeby zgłosić urządzenia znane z poprzedniego razu
	nurseTick  = 15 * time.Second
	kickGrace  = 20 * time.Second // po powrocie sieci moduł ma chwilę, żeby połączyć się sam
	maxKnown   = 200
	maxCrashes = 3
	notSeen    = "Nie widzę w sieci"
)

// Coraz rzadziej, bo powtarzanie złego hasła blokuje konta.
var nurseWaits = []time.Duration{2 * time.Minute, 5 * time.Minute, 15 * time.Minute, 30 * time.Minute, time.Hour, 6 * time.Hour}

// health mówi, kiedy moduł działał i kiedy uruchomić go od nowa.
type health struct {
	was     bool      // kiedyś działał, więc jest ustawiony
	sick    time.Time // od kiedy nie działa; zero, gdy działa
	well    time.Time // od kiedy działa
	final   bool      // moduł czeka na użytkownika, więc nie uruchamiać go ponownie
	tries   int
	started time.Time
	setup   time.Time // ostatnie ustawianie przez użytkownika
}

func (m *Manager) knownPath() string { return filepath.Join(m.Dir, "znane.json") }

func (m *Manager) loadKnown() {
	m.known = map[string][]core.Entity{}
	if b, err := os.ReadFile(m.knownPath()); err == nil {
		_ = json.Unmarshal(b, &m.known)
	}
	if m.known == nil {
		m.known = map[string][]core.Entity{}
	}
}

// ghost to urządzenie z poprzedniego razu: wiadomo, jak się nazywa i co umie, ale nie, co teraz robi.
func ghost(x core.Entity) core.Entity {
	g := core.Entity{ID: x.ID, Name: x.Name, Kind: x.Kind, Detail: x.Detail, Icon: x.Icon, Label: x.Label, Actions: slices.Clone(x.Actions), Dial: x.Dial, Swap: x.Swap, Of: x.Of, Part: x.Part, State: "offline", Status: lang.T("Łączę się")}
	for _, l := range x.Levels {
		l.Value, l.At = 0, 0
		g.Levels = append(g.Levels, l)
	}
	for _, l := range x.Lists {
		g.Lists = append(g.Lists, core.List{ID: l.ID, Label: l.Label, At: -1})
	}
	for _, w := range x.When {
		g.When = append(g.When, core.When{ID: w.ID, Label: w.Label})
	}
	for i := range g.Actions {
		g.Actions[i].On = false
	}
	return g
}

// merged dokłada do urządzeń modułu te, których jeszcze nie zgłosił; wymaga trzymania mu.
func (e *entry) merged() []core.Entity {
	have := map[string]bool{}
	out := make([]core.Entity, 0, len(e.live)+len(e.ghosts))
	for _, x := range e.live {
		have[x.ID] = true
		out = append(out, x)
	}
	for _, x := range e.ghosts {
		if !have[x.ID] {
			out = append(out, x)
		}
	}
	return out
}

// setEntities przyjmuje listę od modułu.
func (m *Manager) setEntities(id string, list []core.Entity) {
	m.show.Lock()
	defer m.show.Unlock()
	m.mu.Lock()
	e := m.mod[id]
	if e != nil {
		e.live = list
		list = e.merged()
	}
	m.mu.Unlock()
	m.Engine.SetEntities(id, list)
}

// haunt ustawia urządzenia z poprzedniego razu; nil je usuwa.
func (m *Manager) haunt(id string, ghosts []core.Entity) {
	m.show.Lock()
	defer m.show.Unlock()
	m.mu.Lock()
	e := m.mod[id]
	if e == nil {
		m.mu.Unlock()
		return
	}
	e.ghosts = ghosts
	list := e.merged()
	m.mu.Unlock()
	m.Engine.SetEntities(id, list)
}

// wait mówi, czy moduł ma czekać na sieć.
func (p Permissions) wait() bool { return p.LAN || p.Own || len(p.HTTP) > 0 }

// launch uruchamia moduły po włączeniu panelu.
func (m *Manager) launch() {
	m.quit = make(chan struct{})
	m.loadKnown()
	now := time.Now()
	var later []string
	for id, e := range m.mod {
		c := m.Cfg.Get().Modules[id]
		if c != nil && c.Off {
			continue
		}
		e.was = len(m.known[id]) > 0
		e.setup = now.Add(-time.Hour)
		if m.Ready != nil && e.pkg.Manifest.Permissions.wait() {
			later = append(later, id)
			m.setStatus(id, State{Status: lang.T("Czekam na sieć"), OK: true, Busy: true})
			m.Engine.SetProvider(id, &proxy{})
		}
		m.haunt(id, m.known[id])
	}
	for id := range m.mod {
		if !slices.Contains(later, id) {
			m.start(id)
		}
	}
	m.awake.Store(true)
	go func() {
		if m.Ready != nil {
			select {
			case <-m.Ready:
			case <-time.After(readyLimit):
				log.Print(lang.T("moduły: nie ma jeszcze sieci albo godziny, uruchamiam mimo to"))
			case <-m.quit:
				return
			}
			for _, id := range later {
				m.op.Lock()
				if !m.stopped() {
					m.start(id)
				}
				m.op.Unlock()
			}
		}
		m.nurse()
	}()
}

func (m *Manager) stopped() bool {
	select {
	case <-m.quit:
		return true
	default:
		return false
	}
}

// working mówi, że moduł działa albo choć jedno jego urządzenie odpowiada. Jedna lampa wyjęta z gniazdka
// i dane sprzed przerwy w internecie to nie powód, żeby zaczynać od nowa; wymaga trzymania mu.
func (e *entry) working() bool {
	return e.ok || slices.ContainsFunc(e.live, func(x core.Entity) bool { return x.State != "offline" })
}

// Kick przyspiesza ponowne uruchomienie tego, co nie działa: wróciła sieć albo zegar dostał dobrą godzinę.
func (m *Manager) Kick() {
	if !m.awake.Load() { // moduły dopiero wystartują
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.mod {
		if e.run != nil && !e.working() {
			e.sick = time.Now().Add(kickGrace - nurseWaits[min(e.tries, len(nurseWaits)-1)])
		}
	}
}

func (m *Manager) nurse() {
	t := time.NewTicker(nurseTick)
	defer t.Stop()
	for {
		select {
		case <-m.quit:
			return
		case <-t.C:
			m.check(time.Now())
		}
	}
}

// check uruchamia od nowa moduły, które przestały działać, i zapamiętuje urządzenia tych, które działają.
func (m *Manager) check(now time.Time) {
	var again []string
	drop := map[string][]core.Entity{}
	cfg := m.Cfg.Get()
	layout, _ := json.Marshal([]any{cfg.Layout, cfg.Screens})
	save := false
	m.mu.Lock()
	for id, e := range m.mod {
		dead := e.run == nil && e.crashes > maxCrashes
		if e.run == nil && !dead || e.busy {
			continue
		}
		if e.working() {
			e.was, e.sick = true, time.Time{}
			if e.well.IsZero() {
				e.well = now
			}
			if now.Sub(e.well) > ghostTime { // krótka poprawa nie liczy się jako wyzdrowienie
				e.tries, e.crashes = 0, 0
			}
			if len(e.ghosts) > 0 && now.Sub(e.started) > ghostTime {
				if left := lasting(id, e.ghosts, layout); len(left) != len(e.ghosts) || left[0].Status != lang.T(notSeen) {
					drop[id] = left
					e.ghosts = left
				}
			}
			if list := remember(e.merged()); !alike(list, m.known[id]) {
				m.known[id] = list
				save = true
			}
			continue
		}
		e.well = time.Time{}
		if !dead && (!e.was || e.final || now.Sub(e.setup) < ghostTime) {
			continue
		}
		if e.sick.IsZero() {
			e.sick = now
		}
		if now.Sub(e.sick) >= nurseWaits[min(e.tries, len(nurseWaits)-1)] {
			e.tries++
			e.sick = now
			again = append(again, id)
		}
	}
	var b []byte
	if save {
		b, _ = json.Marshal(m.known)
	}
	m.mu.Unlock()
	if save {
		m.writeKnown(b)
	}
	for id, left := range drop {
		m.haunt(id, left)
	}
	for _, id := range again {
		m.revive(id)
	}
}

// lasting zostawia z dawno niewidzianych urządzeń te, które są na klawiszach.
func lasting(id string, ghosts []core.Entity, layout []byte) []core.Entity {
	var out []core.Entity
	for _, x := range ghosts {
		if name, _ := json.Marshal(id + ":" + x.ID); bytes.Contains(layout, name) {
			x.Status = lang.T(notSeen)
			out = append(out, x)
		}
	}
	return out
}

func (m *Manager) writeKnown(b []byte) {
	err := os.MkdirAll(m.Dir, 0o700)
	if err == nil {
		err = config.WriteFile(m.knownPath(), b)
	}
	if err != nil {
		log.Printf(lang.T("zapis listy urządzeń: %v"), err)
	}
}

// revive uruchamia moduł od nowa, a jego urządzenia zostają na klawiszach.
func (m *Manager) revive(id string) {
	m.op.Lock()
	defer m.op.Unlock()
	m.mu.Lock()
	e := m.mod[id]
	if m.stopped() || e == nil || e.run == nil && e.crashes <= maxCrashes || e.working() {
		m.mu.Unlock()
		return
	}
	list, sick, tries, crashes := remember(e.merged()), e.sick, e.tries, e.crashes
	log.Printf(lang.T("moduł %s: nie działa (%s), uruchamiam ponownie"), id, e.status)
	m.mu.Unlock()
	m.stop(id)
	m.mu.Lock()
	e.ghosts, e.sick, e.tries, e.crashes = list, sick, tries, min(crashes, maxCrashes) // po kolejnym zawieszeniu znowu poczeka
	m.mu.Unlock()
	m.start(id)
}

// forget zapomina urządzenia, których moduł już nie zgłasza: użytkownik usunął je albo odłączył konto.
func (m *Manager) forget(id string) {
	m.haunt(id, nil)
	m.mu.Lock()
	m.known[id] = nil
	if e := m.mod[id]; e != nil {
		m.known[id] = remember(e.live)
		e.was = len(e.live) > 0
	}
	if len(m.known[id]) == 0 {
		delete(m.known, id)
	}
	b, _ := json.Marshal(m.known)
	m.mu.Unlock()
	m.writeKnown(b)
}

// Remember zostawia z urządzeń to, co warto mieć na karcie: nazwy, ikony i możliwości.
func Remember(list []core.Entity) []core.Entity { return remember(list) }

// Alike mówi, że takich samych urządzeń nie trzeba zapisywać drugi raz.
func Alike(a, b []core.Entity) bool { return alike(a, b) }

func remember(list []core.Entity) []core.Entity {
	out := make([]core.Entity, 0, min(len(list), maxKnown))
	for _, x := range list[:min(len(list), maxKnown)] {
		out = append(out, ghost(x))
	}
	return out
}

// alike porównuje to, co jest na karcie, żeby nie zapisywać jej bez potrzeby: kolejność i napisy zmieniają się często.
func alike(a, b []core.Entity) bool {
	if len(a) != len(b) {
		return false
	}
	names := map[string]string{}
	for _, x := range b {
		names[x.ID] = x.Name + "\n" + x.Kind + "\n" + x.Icon
	}
	for _, x := range a {
		if s, ok := names[x.ID]; !ok || s != x.Name+"\n"+x.Kind+"\n"+x.Icon {
			return false
		}
	}
	return true
}
