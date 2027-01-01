package core

import (
	"cmp"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/lang"
	"github.com/matbar87/klikaros/internal/render"
)

// Wszystko, co robi obrót pokrętła, można też dać klawiszowi: „@up:<poziom>” i „@down:<poziom>” zmieniają poziom o krok,
// a „@next:<lista>” i „@prev:<lista>” przechodzą po liście. Polecenia powstają z poziomów i list, więc moduły nic o nich nie wiedzą.

// turned rozkłada takie polecenie na części.
func turned(do string) (what string, list bool, delta int, ok bool) {
	kind, what, found := strings.Cut(do, ":")
	if !found || what == "" {
		return
	}
	switch kind {
	case "@up":
		return what, false, 1, true
	case "@down":
		return what, false, -1, true
	case "@next":
		return what, true, 1, true
	case "@prev":
		return what, true, -1, true
	}
	return "", false, 0, false
}

// has mówi, że moduł ma już własne polecenie, które robi to samo.
var has = map[string]string{"volume": "volup", "temp": "warmer", "songs": "next"}

// turns to polecenia klawiszy, które robią to samo co obrót.
func (x Entity) turns() (out []Choice) {
	if x.Kind == "timer" { // ma własne „ustaw czas”
		return nil
	}
	for _, l := range x.Levels {
		if strings.HasPrefix(l.ID, "@") || x.can(has[l.ID]) {
			continue
		}
		up, down := l.Label+" +", l.Label+" −"
		if l.Unit == Time {
			up, down = lang.T("Przewiń do przodu"), lang.T("Przewiń do tyłu")
		}
		out = append(out, Choice{ID: "@up:" + l.ID, Label: up}, Choice{ID: "@down:" + l.ID, Label: down})
	}
	for _, l := range x.Lists {
		if x.can(has[l.ID]) {
			continue
		}
		next, prev := l.Label+" +", l.Label+" −"
		switch l.ID {
		case "albums":
			next, prev = lang.T("Następny album"), lang.T("Poprzedni album")
		case "playlists":
			next, prev = lang.T("Następna playlista"), lang.T("Poprzednia playlista")
		case "favs":
			next, prev = lang.T("Następne z ulubionych"), lang.T("Poprzednie z ulubionych")
		}
		out = append(out, Choice{ID: "@next:" + l.ID, Label: next}, Choice{ID: "@prev:" + l.ID, Label: prev})
	}
	return
}

func (x Entity) withTurns() Entity { x.Actions = append(x.Actions, x.turns()...); return x }

// playingTurns to polecenia urządzenia „Co teraz gra”. Są zawsze te same, bo odtwarzacz zmienia się, a klawisz zostaje.
func playingTurns() []Choice {
	return Entity{Levels: []Level{{ID: "volume", Label: lang.T("Głośność")}, {ID: "position", Unit: Time}}, Lists: []List{{ID: "albums"}, {ID: "playlists"}}}.turns()
}

// turning znajduje urządzenie, które ma ten poziom albo listę; okładka oddaje je swojemu odtwarzaczowi. Wymaga trzymania mu.
func (e *Engine) turning(entity, what string, list bool) (Entity, bool) {
	x, ok := e.entity(entity)
	if x.level(what) == nil && !list || x.list(what) == nil && list {
		x, ok = e.entity(e.target(entity))
	}
	return x, ok && (!list && x.level(what) != nil || list && x.list(what) != nil)
}

// stepOf to zmiana na jedno naciśnięcie: w procentach zakresu, a dla czasu w sekundach.
func stepOf(a config.Action, l *Level) float64 {
	if v, err := strconv.ParseFloat(strings.Replace(a.Value, ",", ".", 1), 64); err == nil && v > 0 {
		return v
	}
	switch {
	case l.Unit == Time:
		return 15
	case l.ID == "volume":
		return 5
	}
	return 10
}

// doTurn wykonuje polecenie z klawisza tak, jakby ktoś obrócił pokrętło. Scena włącza pozycję z listy od razu, bez podglądu,
// bo jej kroki idą jednocześnie, a podgląd jest jeden na cały panel.
func (e *Engine) doTurn(a config.Action, quiet, scene bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	what, list, delta, _ := turned(a.Do)
	x, ok := e.turning(a.Entity, what, list)
	switch {
	case !ok && a.Entity == playing && e.target(playing) == "":
		return errors.New(lang.T("nic teraz nie gra"))
	case !ok || x.State == "offline":
		return errors.New(lang.T("urządzenie jest niedostępne"))
	case list && scene && len(x.list(what).Items) > 0:
		l := x.list(what)
		at := l.At + delta
		if l.At < 0 && delta < 0 {
			at = -1
		}
		item := l.Items[wrap(at, 0, len(l.Items))].ID
		e.mu.Unlock()
		defer e.mu.Lock() // zwalnia ją defer na początku
		return e.Do(config.Action{Entity: x.ID, Do: "pick:" + what, Value: item})
	case list:
		e.scroll(-1, x.ID, what, delta)
		return nil
	}
	l := x.level(what)
	if lo, hi, _ := l.bounds(); hi <= lo {
		return errors.New(lang.T("nic teraz nie gra"))
	}
	e.turn(-1, config.Turn{Entity: x.ID, Level: what, Step: stepOf(a, l), Quiet: quiet}, delta)
	return nil
}

// showsTurn mówi, że naciśnięty klawisz sam pokazuje poziom, więc nie trzeba zasłaniać pozostałych.
func (e *Engine) showsTurn(a config.Action, page string, key int) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if key < 0 || e.layout.Pages[e.page].ID != page {
		return false
	}
	k := e.layout.Pages[e.page].Keys[key]
	what, _, _, _ := turned(a.Do)
	return k != nil && k.Entity == a.Entity && k.Label == nil && turnIcons[what] != "" && sameAction(k.Press, &a)
}

var turnIcons = map[string]string{"volume": "volume", "brightness": "sun", "temp": "temp"}

// turnLook rysuje klawisz, który zmienia poziom albo pozycję na liście; wymaga trzymania mu.
func (e *Engine) turnLook(k *config.Key, l *render.Look) bool {
	if k.Press == nil || k.Press.Entity != k.Entity {
		return false
	}
	what, list, delta, ok := turned(k.Press.Do)
	if !ok {
		return false
	}
	pick := func(up, down string) string {
		if delta > 0 {
			return up
		}
		return down
	}
	l.Big = ""
	if list {
		kind := "list"
		if what == "albums" {
			kind = "album"
		}
		l.Icon, l.Label = pick(kind+"-next", kind+"-prev"), lang.T(cmp.Or(listNames[what], "Następny"))
		return true
	}
	x, ok := e.turning(k.Entity, what, false)
	if !ok {
		l.Icon, l.Label = pick("plus", "minus"), ""
		return true
	}
	lv := x.level(what)
	lo, hi, unit := lv.bounds()
	if unit == Time {
		l.Icon, l.Label = pick("forward", "rewind"), pick("+", "−")+strconv.Itoa(int(stepOf(*k.Press, lv)))+" s"
		return true
	}
	v := lv.Value
	if j := e.jobs[x.ID+"/"+what]; j != nil && j.max == hi && time.Now().Before(j.expires) {
		v = j.target
	}
	value := measure(fmt.Sprint(int(min(max(v, lo), hi))), unit)
	if n := turnIcons[what]; n != "" {
		l.Icon, l.Label = pick(n+"-up", n+"-down"), value
	} else {
		name := lv.Label
		if short := levelNames[what]; short != "" {
			name = lang.T(short)
			r, n := utf8.DecodeRuneInString(name)
			name = string(unicode.ToUpper(r)) + name[n:]
		}
		l.Icon, l.Label = pick("plus", "minus"), name
	}
	return true
}
