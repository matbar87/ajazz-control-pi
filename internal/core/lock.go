package core

import (
	"log"
	"math/rand/v2"
	"slices"
	"strconv"
	"time"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/lang"
	"github.com/matbar87/klikaros/internal/panel"
	"github.com/matbar87/klikaros/internal/render"
)

// Blokada panelu: widać wygaszacz, a naciśnięcia nic nie robią. Pierwsze z nich pokazuje, że panel jest zablokowany,
// i klawisz „Odblokuj”, za którym trzeba nacisnąć cztery klawisze po kolei: ponumerowane na panelu albo z własnego kodu.

const (
	lockIdle  = 10 * time.Second // po takiej ciszy wraca wygaszacz
	lockTries = 5                // tyle złych kodów pod rząd i trzeba poczekać
	lockWait  = 30 * time.Second
	unlockKey = nextKey
)

// lockView to ekran zablokowanego panelu. Bez order jest na nim tylko informacja i klawisz „Odblokuj”.
type lockView struct {
	code  string           // własny kod; pusty, gdy numery są na panelu
	order [config.Keys]int // która z kolei cyfra jest na klawiszu, od 1; 0 to klawisz bez cyfry
	open  bool             // trwa odblokowywanie
	done  int              // tyle klawiszy już trafiono, a przy kodzie: naciśnięto
	typed string
	bad   bool // ostatnia próba była zła
	hint  int  // klawisz z podpowiedzią
}

// lock blokuje panel i pokazuje wygaszacz; wymaga trzymania mu.
func (e *Engine) lock() error {
	if !e.locked {
		if err := e.free(); err != nil {
			return err
		}
	}
	e.dropBrowse()
	for id, h := range e.holds {
		h.timer.Stop()
		delete(e.holds, id)
	}
	e.overlay, e.follow, e.dial, e.control, e.unlocking = nil, nil, nil, nil, nil
	e.saver = true
	e.setLocked(true)
	return nil
}

// autoLock blokuje razem z wygaszaczem, jeśli tak jest ustawione; wymaga trzymania mu.
func (e *Engine) autoLock() {
	if e.pcfg.LockAuto && !e.locked {
		_ = e.lock() // podczas ustawiania na panelu nie blokuje
	}
}

func (e *Engine) unlock() {
	e.unlocking, e.saver, e.wrong, e.lockedOut = nil, false, 0, time.Time{}
	e.setLocked(false)
}

// setLocked zapamiętuje blokadę, żeby nie zdjęło jej wyjęcie wtyczki. Zapis na kartę nie wstrzymuje panelu.
func (e *Engine) setLocked(on bool) {
	if e.locked != on {
		e.locked = on
		go e.saveLocked()
		e.refreshCore()
	}
	e.touch()
}

func (e *Engine) saveLocked() {
	e.lockSave.Lock()
	defer e.lockSave.Unlock()
	e.mu.Lock()
	on := e.locked
	e.mu.Unlock()
	if err := e.update(func(p config.Part) error { *p.Locked = on; return nil }); err != nil {
		log.Printf(lang.T("zapis blokady: %v"), err)
	}
}

// lockInput obsługuje zablokowany panel; wymaga trzymania mu.
func (e *Engine) lockInput(ev panel.Event) {
	defer e.touch()
	asleep := e.asleep
	e.wake()
	v := e.unlocking
	if v == nil && !asleep && ev.Kind != panel.Turn && e.zoom(ev) {
		return
	}
	if v == nil {
		e.unlocking = &lockView{}
		return
	}
	slot := e.shape.Slot(ev.Index)
	if v.open && v.code != "" { // klawisze kodu leżą obok siebie
		slot = slices.IndexFunc([]int{0, 1, 2, 3, 4, 5}, func(i int) bool { return e.shape.Near(i) == ev.Index })
	}
	switch {
	case ev.Kind == panel.Round:
		e.unlocking = nil
	case ev.Kind != panel.Key || slot < 0:
	case !v.open:
		if slot == backKey {
			e.unlocking = nil
		}
		if slot == unlockKey && !time.Now().Before(e.lockedOut) {
			e.unlocking = newUnlock(e.pcfg.LockCode)
		}
	case v.code != "":
		if v.bad {
			v.bad, v.typed = false, ""
		}
		v.typed += strconv.Itoa(slot + 1)
		switch {
		case v.typed == v.code:
			e.unlock()
		case len(v.typed) >= len(v.code):
			v.bad = true
			if e.wrong++; e.wrong%lockTries == 0 {
				e.lockedOut, e.unlocking = time.Now().Add(lockWait), &lockView{}
			}
		}
	case slot == backKey:
		e.unlocking = nil
	case v.order[slot] == v.done+1:
		v.bad = false
		if v.done++; v.done == config.CodeLen {
			e.unlock()
		}
	case v.order[slot] > v.done:
		v.bad, v.done = true, 0
	}
}

// newUnlock losuje miejsca numerów. „Wróć” jest zawsze w tym samym miejscu, a na wolnym klawiszu jest podpowiedź.
func newUnlock(code string) *lockView {
	v := &lockView{code: code, open: true}
	if code == "" {
		keys := slices.DeleteFunc(rand.Perm(config.Keys), func(i int) bool { return i == backKey })
		for n, i := range keys[:config.CodeLen] {
			v.order[i] = n + 1
		}
		v.hint = keys[config.CodeLen]
	}
	return v
}

func (e *Engine) lockLooks(now time.Time) []render.Look {
	var o Looks
	const red, green, white = "#A3211B", "#1E7B34", "#FFFFFF"
	v := e.unlocking
	switch left := e.lockedOut.Sub(now); {
	case !v.open:
		o = Looks{{State: "info", Icon: "lock", Label: lang.T("Blokada")}, {State: "info", Text: lang.T("Klawisze nie działają")}, {}, back(lang.T("Wróć")), {}, {State: "info", Icon: "unlock", Label: lang.T("Odblokuj"), Bg: green, Fg: white}}
		if left > 0 {
			o[1] = render.Look{State: "info", Text: lang.T("Zły kod, poczekaj")}
			o[unlockKey] = render.Look{State: "info", Big: strconv.Itoa(int(left/time.Second) + 1), Label: lang.T("sekund")}
		}
	case v.code != "":
		for i := range o {
			o[i] = render.Look{State: "info", Big: strconv.Itoa(i + 1), Bar: &render.Bar{Fill: float64(len(v.typed)) / float64(len(v.code))}}
			if v.bad {
				o[i].Bg, o[i].Fg, o[i].Label, o[i].Bar = red, white, lang.T("Zły kod"), nil
			}
		}
	default:
		for i, n := range v.order {
			switch {
			case n > 0 && n <= v.done:
				o[i] = render.Look{State: "info", Icon: "check", Bg: green, Fg: white}
			case n > 0:
				o[i] = render.Look{State: "info", Big: strconv.Itoa(n)}
			}
		}
		o[backKey] = back(lang.T("Wróć"))
		o[v.hint] = render.Look{State: "info", Text: lang.T("naciśnij po kolei")}
		if v.bad {
			o[v.hint] = render.Look{State: "info", Text: lang.T("jeszcze raz od 1"), Bg: red, Fg: white}
		}
	}
	for i := range o {
		if o[i].State == "" {
			o[i].State = "empty"
		}
		o[i].Theme = e.pcfg.Theme
	}
	if v.open && v.code != "" {
		return e.near(o)
	}
	return e.corner(o)
}
