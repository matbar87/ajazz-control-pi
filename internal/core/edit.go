package core

import (
	"cmp"
	"errors"
	"log"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/matbar87/ajazz-control-pi/internal/config"
	"github.com/matbar87/ajazz-control-pi/internal/panel"
	"github.com/matbar87/ajazz-control-pi/internal/render"
)

// Ustawianie klawiszy bez przeglądarki. Najpierw wybiera się klawisz na zwykłym widoku strony,
// a potem widać jego podgląd i to, co zmienia każde pokrętło.

const (
	editHold = 2 * time.Second // przytrzymanie środkowego przycisku
	editIdle = 2 * time.Minute // po takiej ciszy panel wraca do pracy bez zapisywania klawisza
)

const (
	left  = 0 // lewe pokrętło i lewy przycisk
	big   = 1 // duże pokrętło i środkowy przycisk
	right = 2
)

type editor struct {
	help   bool                     // pierwszy ekran z opisem
	key    int                      // wybrany klawisz
	saver  bool                     // zamiast strony widać klawisze wygaszacza
	moved  bool                     // klawisze zamieniły się miejscami, a zapis czeka
	before [config.Keys]*config.Key // klawisze strony sprzed zamiany

	open   bool // edycja jednego klawisza; niżej jej stan
	looks  bool // pokrętła zmieniają wygląd
	orig   *config.Key
	draft  *config.Key
	groups []editGroup
	group  int
	item   int
	press  int
	hold   int
	icon   int
	bg     int
}

type editGroup struct {
	name string
	ids  []string
}

// colors to te same tła, które proponuje konfigurator w przeglądarce.
var colors = []struct{ bg, fg, name string }{{"", "", "Tło z motywu"}, {"#000000", "#EEF1F3", "Czarne"}, {"#FFB020", "#1A1300", "Bursztyn"}, {"#262C31", "#C3CCD2", "Grafit"},
	{"#1F5FD0", "#FFFFFF", "Niebieskie"}, {"#0E6B5C", "#FFFFFF", "Morskie"}, {"#A3211B", "#FFFFFF", "Czerwone"}, {"#EEF1F3", "#14181B", "Białe"}}

// startEdit włącza ustawianie; wymaga trzymania mu.
func (e *Engine) startEdit() {
	if e.takeover != nil || e.edit != nil {
		return
	}
	e.dropBrowse()
	e.overlay, e.follow, e.dial, e.saver = nil, nil, nil, false
	e.wake()
	e.edit = &editor{help: true}
	e.touch()
}

// stopEdit wraca do pracy; niezapisany klawisz zostaje po staremu. Wymaga trzymania mu.
func (e *Engine) stopEdit() {
	e.saveMoved()
	e.edit = nil
	e.touch()
}

func (e *Engine) saveMoved() {
	if e.edit.moved {
		e.edit.moved = false
		if err := e.saveKeys(); err != nil {
			log.Printf("zapis klawiszy: %v", err)
		}
	}
}

// saveKeys zapisuje klawisze bieżącej strony; wymaga trzymania mu.
func (e *Engine) saveKeys() error {
	pg := *e.editPage()
	err := e.Cfg.Update(func(c *config.Config) error {
		if pg.ID == config.SaverID {
			c.Saver.Keys = pg.Keys
			return nil
		}
		for i := range c.Pages {
			if c.Pages[i].ID == pg.ID {
				c.Pages[i].Keys = pg.Keys
				return nil
			}
		}
		return errors.New("tej strony już nie ma")
	})
	if err == nil {
		e.layoutRev++
	}
	return err
}

// editPage to ustawiana strona albo wygaszacz.
func (e *Engine) editPage() *config.Page {
	if e.edit.saver {
		return e.layout.Saver
	}
	return &e.layout.Pages[e.page]
}

func wrap(i, d, n int) int { return ((i+d)%n + n) % n }

// editInput obsługuje panel podczas ustawiania; wymaga trzymania mu.
func (e *Engine) editInput(ev panel.Event) {
	ed := e.edit
	defer e.touch()
	switch {
	case ed.help:
		ed.help = false
	case ed.open:
		e.editKey(ev)
	case ev.Kind == panel.Key:
		ed.key = ev.Index
		e.openKey()
	case ev.Kind == panel.Round && ev.Index != right:
		e.stopEdit()
	case ev.Kind != panel.Turn:
		e.openKey()
	case ev.Index == big:
		ed.key = wrap(ed.key, ev.Delta, config.Keys)
	case ev.Index == left:
		to := min(max(ed.key+ev.Delta, 0), config.Keys-1)
		if to != ed.key {
			k := &e.editPage().Keys
			if !ed.moved {
				ed.before = *k
			}
			k[ed.key], k[to] = k[to], k[ed.key]
			ed.key, ed.moved = to, true
		}
	default:
		e.saveMoved()
		// Wygaszacz jest za ostatnią stroną.
		n, at := len(e.layout.Pages), e.page
		if ed.saver {
			at = n
		}
		at = wrap(at, ev.Delta, n+1)
		if ed.saver = at == n; !ed.saver {
			e.page = at // nie goTo, bo ono kończy ustawianie
		}
		e.failed = [config.Keys]time.Time{}
	}
}

// openKey otwiera edycję wybranego klawisza.
func (e *Engine) openKey() {
	e.saveMoved()
	ed := e.edit
	k := e.editPage().Keys[ed.key]
	ed.open, ed.looks, ed.orig, ed.draft, ed.groups, ed.group, ed.item = true, false, k, k, []editGroup{{"Pusty klawisz", []string{""}}}, 0, 0
	byName := map[string][]string{}
	for id := range e.entities {
		module, _, _ := strings.Cut(id, ":")
		if id == "core:nav" || id == "core:panel" {
			continue
		}
		name := module
		if module == "core" {
			name = "Panel"
		} else if e.Title != nil {
			name = cmp.Or(e.Title(module), module)
		}
		byName[name] = append(byName[name], id)
	}
	for name, ids := range byName {
		slices.SortFunc(ids, func(a, b string) int {
			return cmp.Or(strings.Compare(e.editName(a), e.editName(b)), strings.Compare(a, b))
		})
		ed.groups = append(ed.groups, editGroup{name, ids})
	}
	slices.SortFunc(ed.groups[1:], func(a, b editGroup) int { // moduły po kolei, a zegar, strony i sceny na końcu
		return cmp.Or(cmp.Compare(b2i(a.name == "Panel"), b2i(b.name == "Panel")), strings.Compare(a.name, b.name))
	})
	if k != nil {
		found := false
		for g, x := range ed.groups {
			if i := slices.Index(x.ids, k.Entity); i >= 0 {
				ed.group, ed.item, found = g, i, true
			}
		}
		if !found { // urządzenia nie ma teraz w sieci, ale klawisz nie może go zgubić
			ed.groups = append(ed.groups, editGroup{"Niedostępne", []string{k.Entity}})
			ed.group = len(ed.groups) - 1
		}
	}
	ed.reset(e)
}

// relayout sprawdza po zmianie ustawień, na przykład w przeglądarce, czy jest jeszcze co ustawiać; wymaga trzymania mu.
func (e *Engine) relayout(page string, keys [config.Keys]*config.Key) {
	ed := e.edit
	if ed == nil {
		return
	}
	if !ed.saver && e.layout.Pages[e.page].ID != page {
		e.edit = nil // tej strony już nie ma
		return
	}
	if ed.moved {
		if now := &e.editPage().Keys; reflect.DeepEqual(*now, ed.before) {
			*now = keys
		} else {
			ed.moved = false // ważniejsze jest to, co zapisano w przeglądarce
		}
	}
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (e *Engine) editName(id string) string {
	x, ok := e.entity(id)
	switch {
	case id == "":
		return "Nic"
	case !ok:
		return cmp.Or(e.names[id], "Niedostępne")
	case x.Kind == "page":
		return "Strona " + x.Name
	}
	return x.Name
}

func sameAction(a, b *config.Action) bool { return a == b || a != nil && b != nil && *a == *b }

// choices to polecenia do wyboru: nic, polecenia urządzenia i dotychczasowe, jeśli jest inne.
func (e *Engine) choices(now *config.Action) (list []*config.Action, names []string) {
	ed := e.edit
	list, names = []*config.Action{nil}, []string{"Nic"}
	if ed.draft == nil {
		return
	}
	for _, a := range e.entities[ed.draft.Entity].Actions {
		list, names = append(list, &config.Action{Entity: ed.draft.Entity, Do: a.ID}), append(names, a.Label)
	}
	if now != nil && !slices.ContainsFunc(list, func(a *config.Action) bool { return sameAction(a, now) }) {
		list, names = append(list, now), append(names, "Bez zmian")
	}
	return
}

// actionName opisuje polecenie; urządzenie mogło w tym czasie zniknąć.
func (e *Engine) actionName(now, was *config.Action) string {
	list, names := e.choices(was)
	if i := slices.IndexFunc(list, func(a *config.Action) bool { return sameAction(a, now) }); i >= 0 {
		return names[i]
	}
	return "Bez zmian"
}

// was zwraca dotychczasowe polecenie klawisza, o ile nadal chodzi o to samo urządzenie.
func (ed *editor) was(hold bool) *config.Action {
	if ed.orig == nil || ed.draft == nil || ed.orig.Entity != ed.draft.Entity {
		return nil
	}
	if hold {
		return ed.orig.Hold
	}
	return ed.orig.Press
}

func editIcons() []string {
	var out []string
	for n := range render.Icons {
		out = append(out, n)
	}
	slices.Sort(out)
	return append([]string{""}, append(render.Custom.List(), out...)...)
}

// reset ustawia pokrętła na to, co ma teraz klawisz.
func (ed *editor) reset(e *Engine) {
	ed.press, ed.hold, ed.icon, ed.bg = 0, 0, 0, 0
	if ed.draft == nil {
		return
	}
	find := func(now, was *config.Action) int {
		list, _ := e.choices(was)
		return max(slices.IndexFunc(list, func(a *config.Action) bool { return sameAction(a, now) }), 0)
	}
	ed.press, ed.hold = find(ed.draft.Press, ed.was(false)), find(ed.draft.Hold, ed.was(true))
	o := ed.draft.Looks[e.editState()]
	ed.icon = max(slices.Index(editIcons(), o.Icon), 0)
	for i, c := range colors {
		if c.bg == o.Bg {
			ed.bg = i
		}
	}
}

// editState to stan, w którym widać własne tło: włączony albo zwykły.
func (e *Engine) editState() string {
	x, _ := e.entity(e.edit.draft.Entity)
	switch {
	case x.State == "nav":
		return "nav"
	case x.State == "info" || x.Kind == "cover":
		return "info"
	}
	return "on"
}

// choose przypisuje klawiszowi urządzenie wskazane pokrętłami.
func (e *Engine) choose() {
	ed := e.edit
	id := ed.groups[ed.group].ids[ed.item]
	x := e.entities[id]
	switch {
	case id == "":
		ed.draft = nil
	case ed.orig != nil && ed.orig.Entity == id:
		ed.draft = ed.orig
	default:
		ed.draft = &config.Key{Entity: id, Name: x.Name, Icon: x.Icon}
		if len(x.Actions) > 0 {
			ed.draft.Press = &config.Action{Entity: id, Do: x.Actions[0].ID}
		}
	}
	ed.reset(e)
}

// change zmienia kopię klawisza, bo ten sam jest jeszcze na stronie.
func (ed *editor) change(f func(k *config.Key)) {
	if ed.draft == nil {
		return
	}
	k := *ed.draft
	looks := map[string]config.Override{}
	for s, o := range k.Looks {
		looks[s] = o
	}
	k.Looks = looks
	f(&k)
	for s, o := range k.Looks {
		if o == (config.Override{}) {
			delete(k.Looks, s)
		}
	}
	ed.draft = &k
}

func (e *Engine) editKey(ev panel.Event) {
	ed := e.edit
	knob, d := ev.Index, ev.Delta
	switch ev.Kind {
	case panel.Round:
		if ev.Index != right {
			ed.open = false
			return
		}
		e.saveKey()
		return
	case panel.Knob:
		e.saveKey()
		return
	case panel.Key:
		switch ev.Index {
		case 0:
			return
		case 4:
			ed.looks = !ed.looks && ed.draft != nil
			return
		case 5:
			e.saveKey()
			return
		}
		knob, d = [...]int{0, left, big, right}[ev.Index], 1 // dotknięcie opisu robi to samo co jeden ząbek
	}
	switch {
	case !ed.looks && knob == left:
		ed.group, ed.item = wrap(ed.group, d, len(ed.groups)), 0
		e.choose()
	case !ed.looks && knob == big:
		ed.item = wrap(ed.item, d, len(ed.groups[ed.group].ids))
		e.choose()
	case !ed.looks:
		list, _ := e.choices(ed.was(false))
		ed.press = wrap(ed.press, d, len(list))
		ed.change(func(k *config.Key) { k.Press = list[ed.press] })
	case knob == left:
		icons := editIcons()
		ed.icon = wrap(ed.icon, d, len(icons))
		ed.change(func(k *config.Key) {
			for _, s := range e.editStates() {
				o := k.Looks[s]
				o.Icon, o.Big, o.Full = icons[ed.icon], "", false
				k.Looks[s] = o
			}
		})
	case knob == big:
		ed.bg = wrap(ed.bg, d, len(colors))
		ed.change(func(k *config.Key) {
			for _, s := range e.editStates()[:2] {
				o := k.Looks[s]
				o.Bg, o.Fg = colors[ed.bg].bg, colors[ed.bg].fg
				k.Looks[s] = o
			}
		})
	default:
		list, _ := e.choices(ed.was(true))
		ed.hold = wrap(ed.hold, d, len(list))
		ed.change(func(k *config.Key) { k.Hold = list[ed.hold] })
	}
}

// editStates to stany, w których widać wybraną ikonę; tło tylko w dwóch pierwszych, bo reszta ma być przygaszona.
func (e *Engine) editStates() []string {
	if e.editState() == "nav" {
		return []string{"nav", "nav", "offline"}
	}
	return []string{"on", "info", "off", "offline"}
}

func (e *Engine) saveKey() {
	ed := e.edit
	k := &e.editPage().Keys[ed.key]
	old := *k
	*k = ed.draft
	if err := e.saveKeys(); err != nil {
		log.Printf("zapis klawisza: %v", err)
		*k = old
		e.failed[ed.key] = time.Now().Add(overlayTime)
	}
	ed.open = false
}

func (e *Engine) editLooks(now time.Time) Looks {
	ed := e.edit
	var o Looks
	words := func(s, knob string) render.Look { return render.Look{State: "info", Text: s, Label: knob} }
	switch {
	case ed.help:
		o = Looks{{State: "nav", Icon: "key", Label: "Ustawianie"}, words("wybór klawisza", "Duże pokr."), words("przesuń klawisz", "Lewe pokr."),
			words("zmień stronę", "Prawe pokr."), words("zmień klawisz", "Naciśnij go"), words("zakończ", "Lewy przyc.")}
	case !ed.open:
		for i, k := range e.editPage().Keys {
			if o[i] = e.resolve(k, ""); k == nil {
				o[i] = render.Look{State: "empty", Big: "+"}
			}
			if now.Before(e.failed[i]) {
				o[i] = render.Look{State: "offline", Icon: "alert", Label: "Błąd"}
			}
			o[i].Frame = i == ed.key
		}
	default:
		if o[0] = e.resolve(ed.draft, ""); ed.draft == nil {
			o[0] = render.Look{State: "empty", Big: "+"}
		} else if ed.looks {
			o[0] = e.resolve(ed.draft, e.editState())
		}
		o[0].Frame = true
		o[4], o[5] = render.Look{State: "nav", Icon: "sun", Label: "Wygląd"}, render.Look{State: "info", Icon: "check", Label: "Zapisz", Bg: "#1E7B34", Fg: "#FFFFFF"}
		if ed.looks {
			o[4].Icon, o[4].Label = "back", "Działanie"
			o[1] = render.Look{State: "info", Icon: cmp.Or(ed.draft.Looks[e.editState()].Icon, e.entities[ed.draft.Entity].Icon), Label: "Lewe: ikona"}
			o[2] = render.Look{State: "info", Text: colors[ed.bg].name, Label: "Duże pokr.", Bg: colors[ed.bg].bg, Fg: colors[ed.bg].fg}
			o[3] = words("Trzymanie: "+e.actionName(ed.draft.Hold, ed.was(true)), "Prawe pokr.")
			break
		}
		press := "Nic"
		if ed.draft != nil {
			press = e.actionName(ed.draft.Press, ed.was(false))
		}
		o[1], o[2], o[3] = words(ed.groups[ed.group].name, "Lewe pokr."), words(e.editName(ed.groups[ed.group].ids[ed.item]), "Duże pokr."), words(press, "Prawe pokr.")
	}
	for i := range o {
		o[i].Theme = e.pcfg.Theme
	}
	return o
}
