package screens

import (
	"context"
	"errors"
	"image"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/core"
	"github.com/matbar87/klikaros/internal/panel"
)

type device struct {
	name string
	ev   chan panel.Event
	once sync.Once
	size image.Point
}

func (d *device) Name() string                                  { return d.name }
func (d *device) SendsRelease() bool                            { return true }
func (d *device) Events() <-chan panel.Event                    { return d.ev }
func (d *device) SetBrightness(int) error                       { return nil }
func (d *device) Close() error                                  { d.once.Do(func() { close(d.ev) }); return nil }
func (d *device) Size() image.Point                             { return image.Pt(480, 320) }
func (d *device) Draw(*image.RGBA, []image.Rectangle) error     { return nil }
func (d *device) Calibrate(context.Context) ([6]float64, error) { return [6]float64{1, 2, 3}, nil }

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(4 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("nie doczekałem się: " + what)
}

func TestScreens(t *testing.T) {
	cfg, err := config.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Update(func(c *config.Config) error { c.Pages[0].Keys[4] = &config.Key{Entity: "core:clock"}; return nil }); err != nil {
		t.Fatal(err)
	}
	e := core.New(cfg)
	m := New(cfg, e)
	var mu sync.Mutex
	var usb []panel.Found
	open := map[string]*device{}
	broken, opened := false, 0
	m.find = func() ([]panel.Found, error) { mu.Lock(); defer mu.Unlock(); return usb, nil }
	m.usb = func(f panel.Found, _ int) (panel.Device, error) {
		d := &device{name: f.Dev, ev: make(chan panel.Event)}
		mu.Lock()
		open[f.Dev] = d
		mu.Unlock()
		return d, nil
	}
	m.gpio = func(s config.Screen) (touchable, error) {
		mu.Lock()
		defer mu.Unlock()
		if broken {
			return nil, errors.New("brak SPI")
		}
		opened++
		d := &device{name: s.Model, ev: make(chan panel.Event)}
		open["gpio"] = d
		return d, nil
	}
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { m.Run(ctx); close(done) }()
	t.Cleanup(func() { stop(); <-done })
	plug := func(l ...panel.Found) { mu.Lock(); usb = l; mu.Unlock(); m.Kick() }
	r03, _ := panel.RevisionFor(0x0300, 0x3002)
	r153, _ := panel.RevisionFor(0x0300, 0x3010)
	a, b, c := panel.Found{Rev: r03, Known: true, Dev: "a"}, panel.Found{Rev: r153, Known: true, Dev: "b"}, panel.Found{Rev: r153, Known: true, Dev: "c"}
	name := func(id string) string {
		if x := e.Screen(id); x != nil {
			return x.View().Panel
		}
		return ""
	}

	// Sam AKP153E dostaje własny układ, dopasowany z tego, który już jest.
	plug(b)
	until(t, "153", func() bool { c := cfg.Get(); return len(c.Screens) == 1 && name(c.Screens[0].ID) == "b" })
	s := cfg.Get().Screens[0]
	if s.Name != "AKP153E" || s.Layout.Pages[0].Keys[6] == nil || e.View().Panel != "" {
		t.Errorf("%+v", s)
	}
	// AKP03E trafia na górę ustawień, a drugi AKP153E na nowe miejsce.
	plug(a, b, c)
	until(t, "trzy panele", func() bool {
		c := cfg.Get()
		return len(c.Screens) == 2 && e.View().Panel == "a" && name(c.Screens[1].ID) == "c"
	})
	// Po odłączeniu i podłączeniu wraca do swojego układu.
	mu.Lock()
	old := open["b"]
	mu.Unlock()
	plug(a, c)
	old.Close()
	until(t, "odłączony", func() bool { return name(s.ID) == "" })
	plug(a, c, b)
	until(t, "z powrotem", func() bool { return name(s.ID) == "b" })
	if len(cfg.Get().Screens) != 2 {
		t.Error("powstał zbędny ekran")
	}

	// Ekran na GPIO: błąd, potem działa, a po zmianie modelu otwiera się od nowa.
	broken = true
	g := config.Screen{Kind: config.GPIO, Name: "Dotykowy", Model: "ws35a", Grid: "4x3"}
	if err := m.Add(&g, ""); err != nil {
		t.Fatal(err)
	}
	m.Kick()
	until(t, "błąd", func() bool { return strings.Contains(m.Error(g.ID), "brak SPI") })
	if e.Visible() != true {
		t.Error("panele USB widać")
	}
	mu.Lock()
	broken = false
	mu.Unlock()
	m.Kick()
	until(t, "ekran", func() bool { return name(g.ID) == "ws35a" && m.Error(g.ID) == "" })
	edit := func(f func(*config.Screen)) {
		t.Helper()
		if err := cfg.Update(func(c *config.Config) error { p, _ := c.Of(g.ID); f(p.Screen); return nil }); err != nil {
			t.Fatal(err)
		}
		e.Reload()
		m.Kick()
	}
	edit(func(s *config.Screen) { s.Model, s.Grid = "ws32b", "3x2" })
	until(t, "inny model", func() bool { return name(g.ID) == "ws32b" && len(e.Screen(g.ID).View().Looks) == 6 })
	if err := m.StartTouch(g.ID); err != nil || !m.Touching(g.ID) && m.TouchError(g.ID) != "" {
		t.Fatal(err)
	}
	until(t, "ustawiony dotyk", func() bool { return !m.Touching(g.ID) })
	if p, _ := (func() (config.Part, bool) { c := cfg.Get(); return c.Of(g.ID) })(); p.Screen.Touch == nil || !p.Screen.Seen {
		t.Error("dotyk nie zapisany")
	}
	if m.StartTouch("") == nil {
		t.Error("ustawianie dotyku na panelu USB")
	}
	until(t, "otwarty z nowym dotykiem", func() bool { mu.Lock(); defer mu.Unlock(); return opened == 3 })
	if err := cfg.Update(func(c *config.Config) error { c.Screens = c.Screens[:2]; return nil }); err != nil {
		t.Fatal(err)
	}
	m.Kick()
	until(t, "usunięty", func() bool { return e.Screen(g.ID) == nil })
}
