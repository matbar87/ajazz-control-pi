package core

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/matbar87/ajazz-control-pi/internal/config"
	"github.com/matbar87/ajazz-control-pi/internal/panel"
	"github.com/matbar87/ajazz-control-pi/internal/render"
)

const (
	holdTime    = 600 * time.Millisecond
	overlayTime = 1500 * time.Millisecond
	callTimeout = 10 * time.Second
)

// Looks to obraz wszystkich sześciu klawiszy.
type Looks [config.Keys]render.Look

// Engine trzyma bieżący stan i decyduje, co widać na panelu.
type Engine struct {
	Cfg *config.Store

	mu        sync.Mutex
	layout    config.Layout
	pcfg      config.Panel
	names     map[string]string // własne nazwy urządzeń
	loc       *time.Location
	page      int
	entities  map[string]Entity
	providers map[string]Provider
	jobs      map[string]*levelJob
	overlay   *Looks
	overEnd   time.Time
	failed    [config.Keys]time.Time
	takeover  *Looks
	alert     *Looks // przypomnienie z modułu; znika po naciśnięciu czegokolwiek
	alertEnd  time.Time
	asleep    bool
	lastInput time.Time
	swallow   map[string]bool // naciśnięcia, które tylko obudziły panel
	holds     map[string]*time.Timer
	dev       *panel.Panel
	shown     *Looks // co jest teraz na panelu; nil = trzeba wysłać wszystko
	version   int
	subs      map[chan struct{}]bool
	bright    *time.Timer // jasność czeka na zapis

	dirty chan struct{}
}

type levelJob struct {
	target  float64
	pending bool
	expires time.Time
}

func New(cfg *config.Store) *Engine {
	e := &Engine{
		Cfg: cfg, entities: map[string]Entity{}, providers: map[string]Provider{},
		jobs: map[string]*levelJob{}, swallow: map[string]bool{}, holds: map[string]*time.Timer{},
		subs: map[chan struct{}]bool{}, dirty: make(chan struct{}, 1), lastInput: time.Now(),
	}
	e.Reload()
	return e
}

// Reload wczytuje układ po zmianie ustawień.
func (e *Engine) Reload() {
	c := e.Cfg.Get()
	loc, err := time.LoadLocation(c.TimeZone)
	if err != nil {
		loc = time.UTC
	}
	e.mu.Lock()
	id := ""
	if e.page < len(e.layout.Pages) {
		id = e.layout.Pages[e.page].ID
	}
	if e.bright != nil {
		c.Panel.Brightness = e.pcfg.Brightness
	}
	bright := e.pcfg.Brightness != c.Panel.Brightness
	format := e.pcfg.ImageSize != c.Panel.ImageSize || !samePtr(e.pcfg.Rotate, c.Panel.Rotate)
	e.layout, e.pcfg, e.names, e.loc, e.page = c.Layout, c.Panel, c.Names, loc, 0
	for i, p := range e.layout.Pages {
		if p.ID == id {
			e.page = i
		}
	}
	if format {
		e.shown = nil
	}
	e.refreshCore()
	dev, asleep := e.dev, e.asleep
	e.touch()
	e.mu.Unlock()
	if bright && dev != nil && !asleep {
		_ = dev.SetBrightness(c.Panel.Brightness)
	}
}

func samePtr(a, b *int) bool { return a == b || a != nil && b != nil && *a == *b }

// touch oznacza zmianę stanu; wymaga trzymania mu.
func (e *Engine) touch() {
	e.version++
	select {
	case e.dirty <- struct{}{}:
	default:
	}
	for ch := range e.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// Subscribe zwraca kanał, który dostaje sygnał po każdej zmianie stanu.
func (e *Engine) Subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	e.mu.Lock()
	e.subs[ch] = true
	e.mu.Unlock()
	return ch, func() { e.mu.Lock(); delete(e.subs, ch); e.mu.Unlock() }
}

// refreshCore odświeża wbudowane elementy: strony, sceny, zegar i sam panel.
func (e *Engine) refreshCore() {
	for id := range e.entities {
		if strings.HasPrefix(id, "core:") {
			delete(e.entities, id)
		}
	}
	add := func(x Entity) { x.ID = "core:" + x.ID; e.entities[x.ID] = x }
	add(Entity{ID: "nav", Name: "Zmiana strony", Kind: "nav", State: "nav", Icon: "next",
		Actions: []Choice{{"next", "Następna strona"}, {"prev", "Poprzednia strona"}, {"home", "Pierwsza strona"}},
		Levels:  []Level{{ID: "@page", Label: "Przełączanie stron"}}})
	add(Entity{ID: "panel", Name: "Panel", Kind: "panel", State: "info", Icon: "sun", Label: "Jasność",
		Actions: []Choice{{"sleep", "Wygaś ekrany"}},
		Levels:  []Level{brightness(e.pcfg.Brightness)}})
	add(Entity{ID: "lights", Name: "Zgaś światła", Kind: "scene", State: "info", Icon: "power",
		Actions: []Choice{{"run", "Zgaś wszystkie lampy"}}})
	now := time.Now().In(e.loc)
	add(Entity{ID: "clock", Name: "Zegar", Kind: "value", State: "info", Icon: "clock", Big: now.Format("15:04"),
		Label: []string{"niedziela", "poniedz.", "wtorek", "środa", "czwartek", "piątek", "sobota"}[now.Weekday()]})
	for i, p := range e.layout.Pages {
		icon := "next"
		if i == 0 {
			icon = "home"
		}
		add(Entity{ID: "page." + p.ID, Name: p.Name, Kind: "page", State: "nav", Icon: icon, Actions: []Choice{{"open", "Otwórz stronę"}}})
	}
	for _, s := range e.layout.Scenes {
		add(Entity{ID: "scene." + s.ID, Name: s.Name, Kind: "scene", State: "info", Icon: "scene", Actions: []Choice{{"run", "Uruchom scenę"}}})
	}
}

// SetProvider rejestruje moduł; nil usuwa go razem z jego urządzeniami.
func (e *Engine) SetProvider(module string, p Provider) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if p == nil {
		delete(e.providers, module)
		e.replace(module, nil)
		return
	}
	e.providers[module] = p
}

// SetEntities zastępuje listę urządzeń modułu.
func (e *Engine) SetEntities(module string, list []Entity) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.providers[module] != nil {
		e.replace(module, list)
	}
}

func (e *Engine) replace(module string, list []Entity) {
	old := map[string]Entity{}
	for id, x := range e.entities {
		if strings.HasPrefix(id, module+":") {
			old[id] = x
			delete(e.entities, id)
		}
	}
	changed := len(old) != len(list)
	for _, x := range list {
		x.ID = module + ":" + x.ID
		changed = changed || !equal(old[x.ID], x)
		e.entities[x.ID] = x
	}
	if changed {
		e.touch()
	}
}

func equal(a, b Entity) bool {
	return a.ID == b.ID && a.Name == b.Name && a.Kind == b.Kind && a.Detail == b.Detail && a.Link == b.Link &&
		a.State == b.State && a.Status == b.Status && a.Icon == b.Icon && a.Big == b.Big && a.Label == b.Label &&
		slices.Equal(a.Actions, b.Actions) && slices.Equal(a.Levels, b.Levels)
}

// entity zwraca urządzenie z nazwą nadaną przez użytkownika.
func (e *Engine) entity(id string) (Entity, bool) {
	x, ok := e.entities[id]
	if n := e.names[id]; ok && n != "" {
		x.Orig, x.Name, x.Label = x.Name, n, ""
	}
	return x, ok
}

// Entities zwraca wszystkie urządzenia, posortowane po nazwie.
func (e *Engine) Entities() []Entity {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]Entity, 0, len(e.entities))
	for id := range e.entities {
		x, _ := e.entity(id)
		out = append(out, x)
	}
	slices.SortFunc(out, func(a, b Entity) int {
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// Resolve wylicza wygląd klawisza. state wymusza stan (podgląd w edytorze), gdy nie jest pusty.
func (e *Engine) Resolve(k *config.Key, state string) render.Look {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.resolve(k, state)
}

func (e *Engine) resolve(k *config.Key, state string) render.Look {
	if k == nil || k.Entity == "" {
		return render.Look{State: "empty"}
	}
	x, ok := e.entity(k.Entity)
	if !ok {
		x = Entity{Name: cmp.Or(e.names[k.Entity], k.Name), Icon: k.Icon, State: "offline"}
	}
	l := render.Look{State: x.State, Icon: x.Icon, Big: x.Big, Label: x.Label}
	if l.Label == "" {
		l.Label = x.Name
	}
	if k.Label != nil {
		l.Label = *k.Label
	}
	if state != "" && state != l.State {
		l.State = state
	}
	if l.State == "off" || l.State == "offline" {
		l.Big = ""
	}
	if o, ok := k.Looks[l.State]; ok {
		if o.Icon != "" {
			l.Icon, l.Big, l.Full = o.Icon, "", o.Full
		}
		if o.Big != "" {
			l.Big = o.Big
		}
		if o.Label != nil {
			l.Label = *o.Label
		}
		if o.Bg != "" {
			l.Bg = o.Bg
		}
		if o.Fg != "" {
			l.Fg = o.Fg
		}
	}
	l.Theme = e.pcfg.Theme
	return l
}

// current wylicza, co powinno być teraz na klawiszach.
func (e *Engine) current(now time.Time) Looks {
	if e.takeover != nil {
		return *e.takeover
	}
	if e.alert != nil {
		l := *e.alert
		for i := range l {
			l[i].State = "on"
			if now.UnixMilli()/500%2 == 1 {
				l[i].State = "off"
			}
		}
		return l
	}
	if e.overlay != nil && now.Before(e.overEnd) {
		return *e.overlay
	}
	e.overlay = nil
	var out Looks
	for i, k := range e.layout.Pages[e.page].Keys {
		out[i] = e.resolve(k, "")
		if now.Before(e.failed[i]) {
			out[i] = render.Look{State: "offline", Icon: "alert", Label: "Błąd", Theme: e.pcfg.Theme}
		}
	}
	return out
}

// View to stan potrzebny konfiguratorowi.
type View struct {
	Version  int    `json:"version"`
	Page     string `json:"page"`
	Looks    Looks  `json:"looks"`
	Panel    string `json:"panel"` // nazwa rewizji albo puste, gdy panelu nie ma
	Hold     bool   `json:"hold"`  // panel wykrywa przytrzymanie
	Asleep   bool   `json:"asleep"`
	Takeover bool   `json:"takeover"`
}

func (e *Engine) View() View {
	e.mu.Lock()
	defer e.mu.Unlock()
	v := View{Version: e.version, Page: e.layout.Pages[e.page].ID, Looks: e.current(time.Now()), Asleep: e.asleep, Takeover: e.takeover != nil}
	if v.Takeover {
		v.Looks = Looks{} // kod dostępu nie może trafić do przeglądarki
	}
	if e.dev != nil {
		v.Panel, v.Hold = e.dev.Rev.Name, e.dev.Rev.SendsRelease
	}
	return v
}

// Takeover zajmuje cały panel, np. kodem dostępu. nil oddaje go stronom.
func (e *Engine) Takeover(l *Looks) {
	e.mu.Lock()
	e.takeover = l
	wake := l != nil && e.asleep
	e.touch()
	e.mu.Unlock()
	if wake {
		e.Wake()
	}
}

// Alert to przypomnienie na cały panel, np. koniec odliczania.
type Alert struct {
	Icon string `json:"icon"`
	Big  string `json:"big"`
	Text string `json:"text"`
}

// Alert budzi panel i miga komunikatem przez minutę albo do naciśnięcia czegokolwiek.
func (e *Engine) Alert(a Alert) {
	l := Looks{{Icon: a.Icon}, {Big: a.Big}}
	row := 3
	for _, w := range strings.Fields(a.Text) { // tekst zajmuje dolne trzy klawisze
		switch {
		case l[row].Big == "":
			l[row].Big = w
		case len([]rune(l[row].Big+w)) < 9 || row == 5:
			l[row].Big += " " + w
		default:
			row++
			l[row].Big = w
		}
	}
	e.mu.Lock()
	for i := range l {
		l[i].Theme = e.pcfg.Theme
	}
	e.alert, e.alertEnd = &l, time.Now().Add(time.Minute)
	e.touch()
	e.mu.Unlock()
	e.Wake()
}

// Wake włącza wygaszone ekrany.
func (e *Engine) Wake() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.lastInput = time.Now()
	if e.asleep {
		e.asleep, e.shown = false, nil
		e.touch()
	}
}

func (e *Engine) sleep() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.asleep && e.takeover == nil {
		e.asleep = true
		e.touch()
	}
}

// Run odświeża panel aż do zakończenia ctx.
func (e *Engine) Run(ctx context.Context) {
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	minute := -1
	overlay := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-e.dirty:
		case now := <-tick.C:
			e.mu.Lock()
			if m := now.Minute(); m != minute {
				minute = m
				e.refreshCore()
				e.touch()
			}
			// Koniec nakładki albo komunikatu o błędzie wymaga ponownego rysowania.
			visible := e.overlay != nil && now.Before(e.overEnd)
			for _, t := range e.failed {
				visible = visible || now.Before(t)
			}
			if overlay && !visible {
				e.touch()
			}
			overlay = visible
			if e.alert != nil {
				if now.After(e.alertEnd) {
					e.alert = nil
				}
				e.touch() // miganie
			}
			idle := e.pcfg.SleepMin > 0 && now.Sub(e.lastInput) > time.Duration(e.pcfg.SleepMin)*time.Minute
			e.mu.Unlock()
			if idle {
				e.sleep()
			}
			continue
		}
		e.draw()
	}
}

// draw wysyła na panel tylko te klawisze, które się zmieniły.
func (e *Engine) draw() {
	e.mu.Lock()
	dev, asleep := e.dev, e.asleep
	if dev == nil {
		e.mu.Unlock()
		return
	}
	want, had := e.current(time.Now()), e.shown
	wasAsleep := had == nil
	if asleep {
		want = Looks{}
		for i := range want {
			want[i].State = "empty"
		}
	}
	f := dev.Rev.Format
	if e.pcfg.ImageSize > 0 {
		f.Size = e.pcfg.ImageSize
	}
	if e.pcfg.Rotate != nil {
		f.Rotate = *e.pcfg.Rotate
	}
	bright := e.pcfg.Brightness
	e.shown = &want
	e.mu.Unlock()

	images := map[int][]byte{}
	for i := range want {
		if had != nil && sameLook(had[i], want[i]) {
			continue
		}
		jpg, err := f.Encode(render.Key(want[i], f.Size))
		if err != nil {
			log.Printf("rysowanie klawisza %d: %v", i+1, err)
			continue
		}
		images[i] = jpg
	}
	var err error
	if len(images) > 0 {
		err = dev.Show(images)
	}
	if asleep {
		err = errors.Join(err, dev.SetBrightness(0))
	} else if wasAsleep {
		err = errors.Join(err, dev.SetBrightness(bright))
	}
	if err != nil {
		log.Printf("panel: %v", err)
		dev.Close() // czytnik zdarzeń zakończy się i panel zostanie otwarty na nowo
	}
}

func sameLook(a, b render.Look) bool {
	if a.Bar != nil && b.Bar != nil {
		if math.Abs(a.Bar.Fill-b.Bar.Fill) > 0.001 {
			return false
		}
		a.Bar, b.Bar = nil, nil
	}
	return a == b
}

// Attach przejmuje panel i obsługuje jego zdarzenia, dopóki jest podłączony.
func (e *Engine) Attach(p *panel.Panel) {
	e.mu.Lock()
	e.dev, e.shown, e.asleep, e.lastInput = p, nil, false, time.Now()
	e.touch()
	e.mu.Unlock()
	for ev := range p.Events() {
		e.Input(ev)
	}
	p.Close()
	e.mu.Lock()
	e.dev = nil
	e.touch()
	e.mu.Unlock()
}

// Input obsługuje zdarzenie z panelu lub z podglądu w przeglądarce.
func (e *Engine) Input(ev panel.Event) {
	if ev.Kind == panel.Unknown {
		log.Printf("panel: nieznany kod 0x%02x", ev.Code)
		return
	}
	id := fmt.Sprint(ev.Kind, ".", ev.Index)
	down := ev.Kind == panel.Turn || ev.Down
	e.mu.Lock()
	e.lastInput = time.Now()
	if e.takeover != nil {
		e.mu.Unlock()
		return
	}
	if !down && e.swallow[id] {
		delete(e.swallow, id)
		e.mu.Unlock()
		return
	}
	if e.alert != nil && down {
		e.alert = nil
		e.swallow[id] = ev.Kind != panel.Turn
		e.touch()
		e.mu.Unlock()
		return
	}
	if e.asleep && down {
		acts := e.pcfg.WakeActs
		if !acts && ev.Kind != panel.Turn {
			e.swallow[id] = true
		}
		e.mu.Unlock()
		e.Wake()
		if !acts {
			return
		}
		e.mu.Lock()
	}
	hold := e.dev != nil && e.dev.Rev.SendsRelease
	if !hold {
		clear(e.swallow) // puszczenie i tak nie nadejdzie
	}
	pg := &e.layout.Pages[e.page]
	var press, long *config.Action
	key := -1
	switch ev.Kind {
	case panel.Key:
		if k := pg.Keys[ev.Index]; k != nil {
			press, long, key = k.Press, k.Hold, ev.Index
		}
	case panel.Round:
		if c := pick(pg.Rounds[ev.Index], e.layout.Rounds[ev.Index]); c != nil {
			press, long = c.Press, c.Hold
		}
	case panel.Knob, panel.Turn:
		if c := pick(pg.Knobs[ev.Index], e.layout.Knobs[ev.Index]); c != nil {
			press, long = c.Press, c.Hold
			if ev.Kind == panel.Turn {
				if c.Turn != nil {
					e.turn(*c.Turn, ev.Delta)
				}
				e.mu.Unlock()
				return
			}
		} else if ev.Kind == panel.Turn {
			e.mu.Unlock()
			return
		}
	}
	run := func(a *config.Action) {
		if a != nil {
			go e.runFor(*a, key)
		}
	}
	switch {
	case !hold || long == nil:
		if down {
			run(press)
		}
	case down:
		e.holds[id] = time.AfterFunc(holdTime, func() {
			e.mu.Lock()
			_, waiting := e.holds[id]
			delete(e.holds, id)
			e.mu.Unlock()
			if waiting {
				run(long)
			}
		})
	default:
		if t := e.holds[id]; t != nil {
			t.Stop()
			delete(e.holds, id)
			run(press)
		}
	}
	e.mu.Unlock()
}

func pick(page, global *config.Control) *config.Control {
	if page != nil {
		return page
	}
	return global
}

func (e *Engine) runFor(a config.Action, key int) {
	if err := e.Do(a); err != nil {
		log.Printf("%s %s: %v", a.Entity, a.Do, err)
		if key >= 0 {
			e.mu.Lock()
			e.failed[key] = time.Now().Add(overlayTime)
			e.touch()
			e.mu.Unlock()
		}
	}
}

func (e *Engine) goTo(i int) {
	n := len(e.layout.Pages)
	e.page = ((i % n) + n) % n
	e.overlay = nil
	e.failed = [config.Keys]time.Time{}
	e.touch()
}

// Do wykonuje jedno polecenie i czeka na wynik.
func (e *Engine) Do(a config.Action) error { return e.do(a, 0) }

func (e *Engine) do(a config.Action, depth int) error {
	module, id, _ := strings.Cut(a.Entity, ":")
	if module == "core" {
		return e.doCore(id, a, depth)
	}
	if lv, ok := strings.CutPrefix(a.Do, "level:"); ok {
		v, err := strconv.ParseFloat(strings.Replace(a.Value, ",", ".", 1), 64)
		if err != nil {
			return fmt.Errorf("poziom %q nie jest liczbą", a.Value)
		}
		return e.setLevel(a.Entity, lv, v)
	}
	e.mu.Lock()
	p := e.providers[module]
	e.mu.Unlock()
	if p == nil {
		return fmt.Errorf("moduł %q nie działa", module)
	}
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	return p.Action(ctx, id, a.Do, a.Value)
}

func (e *Engine) doCore(id string, a config.Action, depth int) error {
	kind, arg, _ := strings.Cut(id, ".")
	switch kind {
	case "nav":
		e.mu.Lock()
		defer e.mu.Unlock()
		switch a.Do {
		case "next":
			e.goTo(e.page + 1)
		case "prev":
			e.goTo(e.page - 1)
		default:
			e.goTo(0)
		}
	case "page":
		e.mu.Lock()
		defer e.mu.Unlock()
		for i, p := range e.layout.Pages {
			if p.ID == arg {
				e.goTo(i)
				return nil
			}
		}
		return errors.New("nie ma takiej strony")
	case "panel":
		if a.Do == "sleep" {
			e.sleep()
			return nil
		}
		v, err := strconv.ParseFloat(a.Value, 64)
		if err != nil {
			return err
		}
		return e.setLevel("core:panel", "brightness", v)
	case "scene":
		if depth > 3 {
			return errors.New("sceny wywołują się nawzajem")
		}
		e.mu.Lock()
		var steps []config.Action
		for _, s := range e.layout.Scenes {
			if s.ID == arg {
				steps = s.Steps
			}
		}
		e.mu.Unlock()
		return e.all(steps, depth+1)
	case "lights":
		var steps []config.Action
		for _, x := range e.Entities() {
			if x.Kind == "light" && x.State == "on" {
				steps = append(steps, config.Action{Entity: x.ID, Do: "off"})
			}
		}
		return e.all(steps, depth+1)
	}
	return nil
}

// all wykonuje polecenia jednocześnie, żeby jedno wolne urządzenie nie wstrzymywało reszty.
func (e *Engine) all(steps []config.Action, depth int) error {
	errs := make([]error, len(steps))
	var wg sync.WaitGroup
	for i, s := range steps {
		wg.Go(func() {
			if err := e.do(s, depth); err != nil {
				errs[i] = fmt.Errorf("%s: %w", s.Entity, err)
			}
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

// turn zmienia poziom o krok pokrętła; wymaga trzymania mu.
func (e *Engine) turn(t config.Turn, delta int) {
	if t.Level == "@page" {
		e.goTo(e.page + delta)
		return
	}
	x, ok := e.entity(t.Entity)
	if !ok || x.State == "offline" {
		return
	}
	l := x.level(t.Level)
	if l == nil {
		return
	}
	step := t.Step
	if step <= 0 {
		step = 2
	}
	key := t.Entity + "/" + t.Level
	v := l.Value
	if j := e.jobs[key]; j != nil && time.Now().Before(j.expires) {
		v = j.target
	}
	lo, hi, unit := l.bounds()
	step = max(math.Round(step*(hi-lo)/100), 1) // krok jest procentem zakresu
	v = math.Round(min(max(v+float64(delta)*step, lo), hi))
	if !t.Quiet {
		pct := strconv.Itoa(int(v)) + unit
		icon := x.Icon
		o := Looks{
			{State: "info", Icon: icon, Label: x.Name}, {State: "info", Big: pct, Label: strings.ToLower(l.Label)}, {State: "empty"}}
		if t.Entity == "core:panel" {
			o[0].Label, o[1].Label = "Panel", "jasność"
		}
		for i := range 3 {
			o[3+i] = render.Look{State: "empty", Bar: &render.Bar{Fill: min(max((v-lo)/(hi-lo)*3-float64(i), 0), 1)}}
		}
		for i := range o {
			o[i].Theme = e.pcfg.Theme
		}
		e.overlay, e.overEnd = &o, time.Now().Add(overlayTime)
	}
	e.queueLevel(key, t.Entity, t.Level, v)
	e.touch()
}

// queueLevel zapamiętuje cel; wysyła go od razu albo po zakończeniu poprzedniego polecenia.
func (e *Engine) queueLevel(key, entity, level string, v float64) {
	j := e.jobs[key]
	if j == nil {
		j = &levelJob{}
		e.jobs[key] = j
	}
	j.target, j.expires = v, time.Now().Add(3*time.Second)
	if j.pending {
		return
	}
	j.pending = true
	go func() {
		for {
			e.mu.Lock()
			sent := j.target
			e.mu.Unlock()
			if err := e.setLevel(entity, level, sent); err != nil {
				log.Printf("%s %s: %v", entity, level, err)
			}
			e.mu.Lock()
			if j.target == sent {
				j.pending = false
				e.mu.Unlock()
				return
			}
			e.mu.Unlock()
		}
	}()
}

func (e *Engine) setLevel(entity, level string, v float64) error {
	e.mu.Lock()
	x := e.entities[entity]
	lo, hi, _ := x.level(level).bounds()
	e.mu.Unlock()
	v = min(max(v, lo), hi)
	module, id, _ := strings.Cut(entity, ":")
	if module == "core" {
		e.mu.Lock()
		e.pcfg.Brightness = int(v)
		if x, ok := e.entities["core:panel"]; ok {
			x.Levels = []Level{brightness(int(v))}
			e.entities["core:panel"] = x
		}
		dev, asleep := e.dev, e.asleep
		e.mu.Unlock()
		e.saveBrightness(int(v))
		if dev != nil && !asleep {
			return dev.SetBrightness(int(v))
		}
		return nil
	}
	e.mu.Lock()
	p := e.providers[module]
	e.mu.Unlock()
	if p == nil {
		return fmt.Errorf("moduł %q nie działa", module)
	}
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	return p.Level(ctx, id, level, v)
}

// brightness nie schodzi do zera, bo czarny panel wygląda na zepsuty. Do gaszenia służy „Wygaś ekrany”.
func brightness(v int) Level {
	return Level{ID: "brightness", Label: "Jasność panelu", Value: float64(v), Min: 5, Max: 100, Unit: "%"}
}

// saveBrightness zapisuje jasność dopiero po chwili spokoju, żeby kręcenie nie męczyło karty.
func (e *Engine) saveBrightness(v int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.bright != nil {
		e.bright.Stop()
	}
	var t *time.Timer
	t = time.AfterFunc(5*time.Second, func() {
		if err := e.Cfg.Update(func(c *config.Config) error { c.Panel.Brightness = v; return nil }); err != nil {
			log.Printf("zapis jasności: %v", err)
		}
		e.mu.Lock()
		if e.bright == t {
			e.bright = nil
		}
		e.mu.Unlock()
	})
	e.bright = t
}

// Zone zwraca strefę czasową użytkownika.
func (e *Engine) Zone() *time.Location { e.mu.Lock(); defer e.mu.Unlock(); return e.loc }
