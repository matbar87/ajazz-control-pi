package core

import (
	"cmp"
	"strconv"
	"time"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/lang"
	"github.com/matbar87/klikaros/internal/panel"
	"github.com/matbar87/klikaros/internal/render"
)

// Ustawianie czasu, np. minutnika: zajmuje cały ekran i wszystkie pokrętła, dopóki ktoś nie zatwierdzi albo nie zrezygnuje.

const dialIdle = time.Minute

type dial struct {
	name, icon    string
	min, sec, top int
	secs          bool      // pokrętło zmienia sekundy
	run           func(int) // dostaje sekundy; wołane pod mu
}

func newDial(name, icon string, secs int, run func(int)) *dial {
	return &dial{name: name, icon: cmp.Or(icon, "timer"), min: secs / 60, sec: secs % 60, top: max(180, secs/60), run: run}
}

// dials mówi, czy polecenie „step” ma teraz otworzyć ustawianie; w trakcie odliczania trafia do modułu. Wymaga trzymania mu.
func (e *Engine) dials(entity string) bool {
	x, ok := e.entity(entity)
	return ok && x.Dial > 0 && x.State != "on" && x.State != "offline"
}

// openDial otwiera ustawianie minutnika; wymaga trzymania mu.
func (e *Engine) openDial(entity string) error {
	if err := e.free(); err != nil {
		return err
	}
	x, _ := e.entity(entity)
	e.dropBrowse()
	e.wake()
	e.overlay, e.follow, e.control, e.saver = nil, nil, nil, false
	e.dial = newDial(cmp.Or(x.Label, x.Name), x.Icon, x.Dial, func(n int) {
		go e.runFor(config.Action{Entity: entity, Do: "start", Value: strconv.Itoa(n)}, "", -1)
	})
	e.touch()
	return nil
}

// nudge zmienia czas klawiszem: im dłuższy czas, tym większy krok.
func (d *dial) nudge(up bool) {
	step, delta := 1, -1
	if up {
		delta = 1
	}
	switch {
	case d.secs:
		step = 10
	case d.min > 30 || d.min == 30 && up:
		step = 10
	case d.min > 10 || d.min == 10 && up:
		step = 5
	}
	d.turn(step * delta)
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
		switch slot := e.shape.Slot(ev.Index); slot {
		case 1, 2:
			d.secs = slot == 2
		case 0, 4:
			if e.plain() {
				d.nudge(slot == 4)
			}
		case backKey:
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
	d.run(n)
}

func (e *Engine) dialLooks() []render.Look {
	d := e.dial
	sec := strconv.Itoa(d.sec)
	if d.sec < 10 {
		sec = "0" + sec
	}
	o := Looks{{State: "info", Icon: d.icon, Label: d.name}, {State: "info", Big: strconv.Itoa(d.min), Label: lang.T("minuty"), Frame: !d.secs}, {State: "info", Big: sec, Label: lang.T("sekundy"), Frame: d.secs},
		back(lang.T("Anuluj")), {State: "info", Text: lang.T("kręć i naciśnij"), Label: lang.T("Pokrętło")}, {State: "info", Icon: "play", Label: "Start", Bg: "#1E7B34", Fg: "#FFFFFF"}}
	m := map[int]render.Look{}
	if e.plain() {
		if free := 3; e.shape.Cols > free {
			m[free] = o[0]
		}
		o[0], o[4] = render.Look{State: "info", Icon: "minus", Label: lang.T("mniej")}, render.Look{State: "info", Icon: "plus", Label: lang.T("więcej")}
	}
	for i := range o {
		o[i].Theme = e.pcfg.Theme
		m[e.shape.Corner(i)] = o[i]
	}
	return e.fill(m)
}
