package core

import (
	"cmp"
	"errors"
	"strconv"
	"time"

	"github.com/matbar87/ajazz-control-pi/internal/config"
	"github.com/matbar87/ajazz-control-pi/internal/panel"
)

// Ustawianie czasu minutnika: zajmuje cały ekran i wszystkie pokrętła, dopóki ktoś nie uruchomi odliczania albo nie zrezygnuje.

const dialIdle = time.Minute

type dial struct {
	entity, name, icon string
	min, sec, top      int
	secs               bool // pokrętło zmienia sekundy
}

// dials mówi, czy polecenie „step” ma teraz otworzyć ustawianie; w trakcie odliczania trafia do modułu. Wymaga trzymania mu.
func (e *Engine) dials(entity string) bool {
	x, ok := e.entity(entity)
	return ok && x.Dial > 0 && x.State != "on" && x.State != "offline"
}

// openDial otwiera ustawianie; wymaga trzymania mu.
func (e *Engine) openDial(entity string) error {
	switch {
	case e.takeover != nil:
		return errors.New("panel pokazuje teraz coś innego")
	case e.edit != nil:
		return errors.New("na panelu trwa ustawianie klawiszy")
	}
	x, _ := e.entity(entity)
	e.dropBrowse()
	e.wake()
	e.overlay, e.follow, e.saver = nil, nil, false
	e.dial = &dial{entity: entity, name: cmp.Or(x.Label, x.Name), icon: x.Icon, min: x.Dial / 60, sec: x.Dial % 60, top: max(180, x.Dial/60)}
	e.touch()
	return nil
}

func (d *dial) turn(delta int) {
	if d.secs {
		d.sec = wrap(d.sec, delta, 60)
	} else {
		d.min = min(max(d.min+delta, 0), d.top)
	}
}

// dialInput obsługuje panel podczas ustawiania czasu; wymaga trzymania mu.
func (e *Engine) dialInput(ev panel.Event) {
	d := e.dial
	defer e.touch()
	switch ev.Kind {
	case panel.Turn:
		d.turn(ev.Delta)
	case panel.Knob: // minuty, potem sekundy, potem start
		if d.secs {
			e.startDial()
		} else {
			d.secs = true
		}
	case panel.Round:
		e.dial = nil
	case panel.Key:
		switch ev.Index {
		case 1, 2:
			d.secs = ev.Index == 2
		case 3:
			e.dial = nil
		case 5:
			e.startDial()
		}
	}
}

func (e *Engine) startDial() {
	d := e.dial
	n := d.min*60 + d.sec
	if n == 0 { // nie ma czego odliczać
		d.secs = false
		return
	}
	e.dial = nil
	go e.runFor(config.Action{Entity: d.entity, Do: "start", Value: strconv.Itoa(n)}, "", -1)
}

func (e *Engine) dialLooks() Looks {
	d := e.dial
	sec := strconv.Itoa(d.sec)
	if d.sec < 10 {
		sec = "0" + sec
	}
	o := Looks{{State: "info", Icon: cmp.Or(d.icon, "timer"), Label: d.name}, {State: "info", Big: strconv.Itoa(d.min), Label: "minuty", Frame: !d.secs}, {State: "info", Big: sec, Label: "sekundy", Frame: d.secs},
		{State: "nav", Icon: "back", Label: "Anuluj"}, {State: "info", Text: "kręć i naciśnij", Label: "Pokrętło"}, {State: "info", Icon: "play", Label: "Start", Bg: "#1E7B34", Fg: "#FFFFFF"}}
	for i := range o {
		o[i].Theme = e.pcfg.Theme
	}
	return o
}
