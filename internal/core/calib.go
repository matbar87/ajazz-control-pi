package core

import (
	"errors"
	"fmt"
	"image"
	"log"
	"strconv"
	"time"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/lang"
	"github.com/matbar87/klikaros/internal/panel"
	"github.com/matbar87/klikaros/internal/render"
)

const calibIdle = 3 * time.Minute // po takiej ciszy kalibracja sama się zapisuje

// Calib to trwająca kalibracja: na klawiszach są ramki, a każdą można przesunąć i dopasować do klawisza.
type Calib struct {
	Key  int                     `json:"key"` // ustawiany klawisz, -1 to wszystkie naraz
	Fit  [config.Keys]config.Fit `json:"fit"`
	Size [config.Keys][2]int     `json:"size"` // wielkość po zmianie, tylko do pokazania
}

// Calibrate obsługuje przyciski kalibracji w przeglądarce.
func (e *Engine) Calibrate(do string, key int, d config.Fit) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if do == "start" {
		return e.startCalib()
	}
	c := e.calib
	if c == nil {
		return errors.New(lang.T("kalibracja już się skończyła, otwórz ją jeszcze raz"))
	}
	e.lastInput = time.Now()
	switch do {
	case "pick":
		if key < -1 || key >= config.Keys {
			return errors.New(lang.T("nie ma takiego klawisza"))
		}
		c.Key = key
		e.touch()
	case "move":
		e.moveCalib(d)
	case "reset":
		c.Fit = [config.Keys]config.Fit{}
		e.redraw()
	case "cancel":
		e.calib = nil
		e.redraw()
	case "save":
		return e.saveCalib()
	default:
		return errors.New(lang.T("nie ma takiego polecenia"))
	}
	return nil
}

// startCalib wymaga trzymania mu, tak jak pozostałe.
func (e *Engine) startCalib() error {
	if e.calib != nil {
		return nil
	}
	if err := e.free(); err != nil {
		return err
	}
	if e.dev == nil {
		return errors.New(lang.T("panel nie jest podłączony"))
	}
	usb, _ := e.dev.(*panel.Panel)
	if usb == nil || usb.Rev.Screen == nil || e.pcfg.Fill == config.FillOld || e.pcfg.Rotate != nil && *e.pcfg.Rotate != usb.Rev.Format.Rotate {
		return errors.New(lang.T("przy tym sposobie rysowania nie można przesuwać klawiszy"))
	}
	e.dropBrowse()
	e.wake()
	e.overlay, e.follow, e.dial, e.control, e.saver = nil, nil, nil, nil, false
	c := &Calib{}
	for i := range c.Fit {
		c.Fit[i] = e.pcfg.Fit(i)
	}
	e.calib, e.lastInput = c, time.Now()
	e.redraw()
	return nil
}

// redraw rysuje cały ekran od nowa, bo po przesunięciu zostałby ślad w starym miejscu.
func (e *Engine) redraw() {
	e.shown = nil
	e.touch()
}

func (e *Engine) moveCalib(d config.Fit) {
	c := e.calib
	for i := range c.Fit {
		if c.Key == i || c.Key < 0 {
			c.Fit[i] = c.Fit[i].Add(d)
		}
	}
	e.redraw()
}

func (e *Engine) saveCalib() error {
	set := func(p *config.Panel) { p.ShiftX, p.ShiftY, p.KeyFit = 0, 0, e.calib.Fit }
	if err := e.update(func(p config.Part) error { set(p.Panel); return nil }); err != nil {
		return err
	}
	set(&e.pcfg)
	e.calib = nil
	e.redraw()
	return nil
}

// endCalib zapisuje kalibrację zakończoną na panelu.
func (e *Engine) endCalib() {
	if err := e.saveCalib(); err != nil {
		log.Printf(lang.T("zapis kalibracji: %v"), err)
		e.calib = nil
		e.showError("core:panel")
		e.redraw()
	}
}

// calibInput: klawisz wybiera się naciśnięciem, a naciśnięty drugi raz wybiera wszystkie. Lewe pokrętło przesuwa
// w poziomie, prawe w pionie, duże zmienia wielkość, a okrągły przycisk zapisuje.
func (e *Engine) calibInput(ev panel.Event) {
	c := e.calib
	switch {
	case ev.Kind == panel.Key:
		if c.Key == ev.Index {
			c.Key = -1
		} else {
			c.Key = ev.Index
		}
		e.touch()
	case ev.Kind == panel.Turn && ev.Index == left:
		e.moveCalib(config.Fit{ev.Delta})
	case ev.Kind == panel.Turn && ev.Index == right:
		e.moveCalib(config.Fit{1: ev.Delta})
	case ev.Kind == panel.Turn:
		e.moveCalib(config.Fit{2: ev.Delta, 3: ev.Delta})
	case ev.Kind == panel.Round:
		e.endCalib()
	}
}

// calibSizes to wielkość okienka każdego klawisza po zmianie.
func (e *Engine) calibSizes() (o [config.Keys]image.Point) {
	usb, _ := e.dev.(*panel.Panel)
	if usb == nil || usb.Rev.Screen == nil { // panel odłączono w trakcie
		return
	}
	for i, w := range usb.Rev.Screen.Windows {
		o[i] = e.calib.Fit[i].Apply(w).Size()
	}
	return
}

func (e *Engine) calibLooks() []render.Look {
	var o Looks
	size := e.calibSizes()
	for i, f := range e.calib.Fit {
		o[i] = render.Look{State: "info", Text: fmt.Sprintf("x%d y%d %d×%d", f[0], f[1], size[i].X, size[i].Y), Label: lang.T("Klawisz ") + strconv.Itoa(i+1), Frame: true}
		if e.calib.Key == i || e.calib.Key < 0 {
			o[i].State = "nav"
		}
	}
	return e.near(o)
}
