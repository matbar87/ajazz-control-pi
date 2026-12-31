package core

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/matbar87/ajazz-control-pi/internal/config"
	"github.com/matbar87/ajazz-control-pi/internal/panel"
)

// module zapisuje polecenia, które dostał.
type module struct {
	mu    sync.Mutex
	calls []string
	slow  time.Duration
	fail  bool
}

func (m *module) add(s string) { m.mu.Lock(); m.calls = append(m.calls, s); m.mu.Unlock() }
func (m *module) set(f bool)   { m.mu.Lock(); m.fail = f; m.mu.Unlock() }
func (m *module) take() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.calls
	m.calls = nil
	return c
}
func (m *module) Action(_ context.Context, id, a, v string) error {
	m.add(id + " " + a + v)
	if a == "zle" {
		return errors.New("nie da się")
	}
	return nil
}
func (m *module) Level(_ context.Context, id, l string, v float64) error {
	time.Sleep(m.slow)
	m.add(fmt.Sprint(id, " ", l, "=", v))
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail {
		return errors.New("nie da się")
	}
	return nil
}

// usb udaje panel: Read czeka do zamknięcia, zapisy tylko zliczamy.
type usb struct {
	mu   sync.Mutex
	out  bytes.Buffer
	stop chan struct{}
	once sync.Once
}

func (u *usb) Read([]byte) (int, error)    { <-u.stop; return 0, io.EOF }
func (u *usb) Write(b []byte) (int, error) { u.mu.Lock(); defer u.mu.Unlock(); return u.out.Write(b) }
func (u *usb) Close() error                { u.once.Do(func() { close(u.stop) }); return nil }
func (u *usb) count(cmd string) int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return bytes.Count(u.out.Bytes(), []byte("CRT\x00\x00"+cmd))
}

func setup(t *testing.T, release bool) (*Engine, *module, *usb) {
	t.Helper()
	cfg, err := config.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	act := func(e, d string) *config.Action { return &config.Action{Entity: e, Do: d} }
	if err := cfg.Update(func(c *config.Config) error {
		c.Pages[0].Keys = [6]*config.Key{
			{Entity: "m:lampa", Press: act("m:lampa", "toggle"), Hold: act("m:lampa", "hold")},
			{Entity: "m:lampa", Press: act("m:lampa", "zle")},
			{Entity: "m:brak", Name: "Stara", Icon: "plug"},
		}
		c.Pages[0].Knobs[0] = &config.Control{Turn: &config.Turn{Entity: "m:klima", Level: "temp", Step: 1}}
		c.Pages[0].Knobs[1] = &config.Control{Turn: &config.Turn{Entity: "m:lampa", Level: "jasnosc", Step: 10}}
		c.Pages = append(c.Pages, config.Page{ID: "dwa", Name: "Dwa"}, config.Page{ID: "trzy", Name: "Trzy"})
		c.Scenes = []config.Scene{{ID: "s", Name: "Film", Steps: []config.Action{*act("m:lampa", "off"), {Entity: "m:klima", Do: "level:temp", Value: "50"}}},
			{ID: "petla", Name: "Pętla", Steps: []config.Action{*act("core:scene.petla", "run")}}}
		c.Names = map[string]string{"m:klima": "Salon"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e, m := New(cfg), &module{}
	e.SetProvider("m", m)
	e.SetEntities("m", []Entity{
		{ID: "lampa", Name: "Lampa", Kind: "light", State: "on", Big: "40%", Levels: []Level{{ID: "jasnosc", Label: "Jasność", Value: 40}}},
		{ID: "klima", Name: "Klimatyzacja", State: "on", Levels: []Level{{ID: "temp", Label: "Temperatura", Value: 22, Min: 16, Max: 30, Unit: "°"}}}})
	ctx, cancel := context.WithCancel(context.Background())
	u := &usb{stop: make(chan struct{})}
	go e.Run(ctx)
	go e.Attach(panel.New(u, panel.Revision{Name: "test", SendsRelease: release, Format: panel.ImageFormat{Size: 32}}))
	t.Cleanup(func() { cancel(); u.Close() })
	until(t, "panel", func() bool { return e.View().Panel != "" && u.count("STP") > 0 })
	return e, m, u
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("nie doczekałem się: %s", what)
}

func (e *Engine) press(k panel.Kind, i int, d time.Duration) {
	e.Input(panel.Event{Kind: k, Index: i, Down: true})
	time.Sleep(d)
	e.Input(panel.Event{Kind: k, Index: i})
}

func expect(t *testing.T, m *module, want string) {
	t.Helper()
	var got []string
	until(t, want, func() bool { got = append(got, m.take()...); return len(got) > 0 })
	time.Sleep(30 * time.Millisecond)
	if got = append(got, m.take()...); len(got) != 1 || got[0] != want {
		t.Errorf("polecenia %q, oczekiwano %q", got, want)
	}
}

func TestPress(t *testing.T) {
	e, m, _ := setup(t, true)
	e.press(panel.Key, 0, 20*time.Millisecond)
	expect(t, m, "lampa toggle")
	e.press(panel.Key, 0, holdTime+100*time.Millisecond)
	expect(t, m, "lampa hold")
	e.press(panel.Key, 1, 0)
	expect(t, m, "lampa zle")
	until(t, "błąd na klawiszu", func() bool { return e.View().Looks[1].Label == "Błąd" })
	if l := e.View().Looks; l[0].Big != "40%" || l[2].State != "offline" || l[2].Label != "Stara" || l[3].State != "empty" {
		t.Errorf("klawisze: %+v", l)
	}
	e.press(panel.Key, 5, 0) // pusty klawisz

	for _, w := range []struct {
		i    int
		page string
	}{{2, "dwa"}, {2, "trzy"}, {2, "dom"}, {0, "trzy"}, {1, "dom"}} {
		e.press(panel.Round, w.i, 0)
		until(t, w.page, func() bool { return e.View().Page == w.page })
	}
}

// Starsza rewizja nie zgłasza puszczenia, więc naciśnięcie działa od razu.
func TestPressWithoutRelease(t *testing.T) {
	e, m, _ := setup(t, false)
	e.Input(panel.Event{Kind: panel.Key, Index: 0, Down: true})
	expect(t, m, "lampa toggle")
}

func TestKnobs(t *testing.T) {
	e, m, _ := setup(t, true)
	turn := func(i, d int) { e.Input(panel.Event{Kind: panel.Turn, Index: i, Delta: d}) }
	turn(0, 1)
	expect(t, m, "klima temp=23") // krok to co najmniej jeden stopień
	if l := e.View().Looks; l[0].Label != "Salon" || l[1].Big != "23°" || l[3].Bar == nil || l[3].Bar.Fill != 1 || l[4].Bar.Fill != 0.5 {
		t.Errorf("podgląd poziomu: %+v %+v %+v", l[0], l[1], l[3].Bar)
	}
	for range 20 {
		turn(0, 1)
	}
	until(t, "góra zakresu", func() bool { c := m.take(); return len(c) > 0 && c[len(c)-1] == "klima temp=30" })

	// Szybkie kręcenie nie może zalać wolnego urządzenia: liczy się ostatnia wartość.
	m.slow = 50 * time.Millisecond
	for range 5 {
		turn(1, 1)
		time.Sleep(5 * time.Millisecond)
	}
	var all []string
	until(t, "koniec kręcenia", func() bool {
		all = append(all, m.take()...)
		return len(all) > 0 && all[len(all)-1] == "lampa jasnosc=90"
	})
	if len(all) > 3 {
		t.Errorf("za dużo poleceń: %q", all)
	}
}

func TestScenes(t *testing.T) {
	e, m, _ := setup(t, true)
	if err := e.Do(config.Action{Entity: "core:scene.s", Do: "run"}); err != nil {
		t.Fatal(err)
	}
	if c := m.take(); len(c) != 2 || c[0] == c[1] || c[0] != "klima temp=30" && c[1] != "klima temp=30" {
		t.Errorf("scena: %q", c)
	}
	if e.Do(config.Action{Entity: "core:scene.petla", Do: "run"}) == nil {
		t.Error("scena wywołuje sama siebie bez końca")
	}
	if err := e.Do(config.Action{Entity: "core:lights", Do: "run"}); err != nil || fmt.Sprint(m.take()) != "[lampa off]" {
		t.Error("gaszenie świateł")
	}
	if e.Do(config.Action{Entity: "inny:x", Do: "on"}) == nil {
		t.Error("nieznany moduł")
	}
}

func TestSleep(t *testing.T) {
	e, m, u := setup(t, true)
	if err := e.Do(config.Action{Entity: "core:panel", Do: "sleep"}); err != nil {
		t.Fatal(err)
	}
	until(t, "wygaszenie", func() bool { return e.View().Asleep })
	time.Sleep(50 * time.Millisecond)
	n := u.count("LIG")
	if err := e.Do(config.Action{Entity: "core:panel", Do: "level:brightness", Value: "80"}); err != nil {
		t.Fatal(err)
	}
	if u.count("LIG") != n {
		t.Error("zmiana jasności rozświetliła uśpiony panel")
	}
	e.press(panel.Key, 0, 10*time.Millisecond) // pierwsze naciśnięcie tylko budzi
	until(t, "obudzenie", func() bool { return !e.View().Asleep })
	time.Sleep(50 * time.Millisecond)
	if c := m.take(); len(c) != 0 {
		t.Errorf("budzenie wykonało %q", c)
	}
	e.press(panel.Key, 0, 10*time.Millisecond)
	expect(t, m, "lampa toggle")

	// Przypomnienie budzi panel i znika po naciśnięciu, które nic poza tym nie robi.
	e.sleep()
	e.Alert(Alert{Icon: "timer", Big: "0:00", Text: "Makaron gotowy"})
	if v := e.View(); v.Asleep || v.Looks[1].Big != "0:00" || v.Looks[3].Big != "Makaron" || v.Looks[4].Big != "gotowy" {
		t.Errorf("przypomnienie: %+v", v)
	}
	e.press(panel.Key, 0, 10*time.Millisecond)
	if v := e.View(); v.Looks[0].Big != "40%" || len(m.take()) != 0 {
		t.Error("przypomnienie nie zniknęło albo naciśnięcie zadziałało")
	}
}

// Kod dostępu z panelu nie może trafić do przeglądarki, a przyciski w tym czasie nie działają.
func TestTakeover(t *testing.T) {
	e, m, _ := setup(t, true)
	e.Takeover(&Looks{{Big: "1"}, {Big: "2"}})
	if v := e.View(); !v.Takeover || v.Looks != (Looks{}) {
		t.Errorf("%+v", v)
	}
	e.press(panel.Key, 0, 0)
	time.Sleep(30 * time.Millisecond)
	if len(m.take()) != 0 {
		t.Error("klawisz zadziałał pod komunikatem")
	}
	e.Takeover(nil)
	if e.View().Looks[0].Big != "40%" {
		t.Error("strona nie wróciła")
	}
}

// Rysujemy tylko to, co się zmieniło, i nadążamy po odłączeniu panelu.
func TestDraw(t *testing.T) {
	e, _, u := setup(t, true)
	time.Sleep(350 * time.Millisecond)
	n := u.count("BAT")
	e.SetEntities("m", []Entity{{ID: "lampa", Name: "Lampa", Kind: "light", State: "off"}})
	until(t, "nowy stan", func() bool { return u.count("BAT") >= n+2 })
	time.Sleep(100 * time.Millisecond)
	if d := u.count("BAT") - n; d != 2 {
		t.Errorf("wysłano %d obrazków zamiast 2", d)
	}
	u.Close()
	until(t, "odłączenie", func() bool { return e.View().Panel == "" })
}

// Pokrętło może przewijać utwór, a obrót w lewo i w prawo może wykonywać dwa różne polecenia.
func TestKnobMusic(t *testing.T) {
	e, m, _ := setup(t, true)
	act := func(d string) *config.Action { return &config.Action{Entity: "m:radio", Do: d} }
	if err := e.Cfg.Update(func(c *config.Config) error {
		c.Pages[0].Knobs = [3]*config.Control{
			{Turn: &config.Turn{Level: "@do", Left: act("prev"), Right: act("next")}, Press: act("toggle"), Hold: act("mute")},
			{Turn: &config.Turn{Entity: "m:radio", Level: "position"}, Press: act("zle")},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e.Reload()
	track := func(length float64, at time.Time) {
		e.SetEntities("m", []Entity{{ID: "radio", Name: "Radio", State: "on", Icon: "speaker", Actions: []Choice{{"next", "Następny utwór"}},
			Levels: []Level{{ID: "position", Label: "Przewijanie", Unit: Time, Value: 50, Max: length, At: at.UnixMilli()}}}})
	}
	track(200, time.Now().Add(-10*time.Second))
	turn := func(i, d int) { e.Input(panel.Event{Kind: panel.Turn, Index: i, Delta: d}) }

	for range 4 { // jeden ruch dłonią to kilka ząbków, ale jeden utwór
		turn(0, 1)
	}
	expect(t, m, "radio next")
	if l := e.View().Looks; l[0].Label != "Radio" || l[1].Icon != "skip" {
		t.Errorf("podgląd: %+v", l)
	}
	turn(0, -1) // zmiana kierunku działa od razu
	expect(t, m, "radio prev")
	for range 6 { // powolny, ale jeden ruch
		time.Sleep(stepTime / 3)
		turn(0, -1)
	}
	turn(0, 0)
	if c := m.take(); len(c) != 0 {
		t.Errorf("jeden ruch, wiele utworów: %q", c)
	}
	e.press(panel.Knob, 0, 0)
	expect(t, m, "radio toggle")
	e.press(panel.Knob, 0, holdTime+50*time.Millisecond)
	expect(t, m, "radio mute")

	// Od odczytu minęło 10 s, a utwór gra dalej. Trzy ząbki po 10 s to jedno przewinięcie.
	track(200, time.Now().Add(-9700*time.Millisecond))
	for range 3 {
		turn(1, 1)
		time.Sleep(20 * time.Millisecond)
	}
	if l := e.View().Looks; l[1].Big != "1:30" {
		t.Errorf("czas: %+v", l[1])
	}
	var got []string
	until(t, "przewinięcie", func() bool { got = append(got, m.take()...); return len(got) > 0 })
	time.Sleep(400 * time.Millisecond)
	if got = append(got, m.take()...); len(got) != 1 || !strings.HasPrefix(got[0], "radio position=90") {
		t.Errorf("przewijanie: %q", got)
	}

	// Po zmianie utworu przewijanie zaczyna od miejsca w nowym utworze, a nie w poprzednim.
	turn(1, 1)
	next := func() {
		if err := e.Do(config.Action{Entity: "m:inny", Do: "next"}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(700 * time.Millisecond)
	}
	next()
	if c := m.take(); len(c) != 1 || c[0] != "inny next" {
		t.Errorf("przewijanie trafiło w nowy utwór: %q", c)
	}
	track(200, time.Now())
	turn(1, 1)
	if l := e.View().Looks; l[1].Big != "1:00" {
		t.Errorf("nowy utwór: %+v", l[1])
	}
	m.set(true)
	until(t, "odmowa przewinięcia", func() bool { return e.View().Looks[0].Label == "Błąd" })
	m.set(false)
	m.take()

	// Radio nie ma długości, więc obrót nic nie robi. Samo upływanie czasu nie budzi przeglądarki.
	v := e.View().Version
	track(200, time.Now())
	if e.View().Version != v {
		t.Error("upływ czasu uznany za zmianę stanu")
	}
	track(0, time.Now())
	time.Sleep(3100 * time.Millisecond)
	turn(1, 1)
	time.Sleep(700 * time.Millisecond)
	if c := m.take(); len(c) != 0 {
		t.Errorf("przewijanie radia: %q", c)
	}
	e.press(panel.Knob, 1, 0)
	until(t, "błąd pokrętła", func() bool { return e.View().Looks[0].Label == "Błąd" })
}

// Zmiana strony ani komunikat na panelu nie mogą zamienić krótkiego naciśnięcia w przytrzymanie.
func TestHoldInterrupted(t *testing.T) {
	e, m, _ := setup(t, true)
	key := panel.Event{Kind: panel.Key, Index: 0, Down: true}
	up := panel.Event{Kind: panel.Key, Index: 0}
	e.Input(key)
	e.press(panel.Round, 2, 0)
	until(t, "druga strona", func() bool { return e.View().Page == "dwa" })
	e.Input(up)
	time.Sleep(holdTime + 50*time.Millisecond)
	expect(t, m, "lampa toggle")

	e.press(panel.Round, 1, 0)
	until(t, "pierwsza strona", func() bool { return e.View().Page == "dom" })
	gone := make(chan bool, 5)
	e.Dismiss = func() { gone <- true }
	e.Input(key)
	e.Takeover(&Looks{{Big: "1"}})
	e.Input(up)
	time.Sleep(holdTime + 50*time.Millisecond)
	if c := m.take(); len(c) != 0 || len(gone) != 0 {
		t.Errorf("pod komunikatem: %q", c)
	}
	e.press(panel.Knob, 0, 0)
	<-gone
	e.Takeover(nil)

	// Błąd polecenia z poprzedniej strony nie może trafić na inny klawisz.
	e.runFor(config.Action{Entity: "m:lampa", Do: "zle"}, "dwa", 0)
	if l := e.View().Looks[0]; l.Label == "Błąd" {
		t.Error("błąd na klawiszu z innej strony")
	}
}

// slow to moduł, który potrzebuje chwili na przyjęcie poziomu.
type slow struct {
	module
	mu  sync.Mutex
	log []string
}

func (s *slow) add(x string) { s.mu.Lock(); s.log = append(s.log, x); s.mu.Unlock() }
func (s *slow) Action(_ context.Context, id, a, _ string) error {
	s.add(id + " " + a)
	return nil
}
func (s *slow) Level(_ context.Context, id, l string, v float64) error {
	time.Sleep(60 * time.Millisecond)
	s.add(fmt.Sprintf("%s %s=%v", id, l, v))
	return nil
}

// Naciśnięcie pokrętła zaraz po obrocie czeka na ustawiony czas, a minutnik pokazuje się na klawiszach.
func TestKnobTimer(t *testing.T) {
	e, _, _ := setup(t, true)
	s := &slow{}
	e.SetProvider("t", s)
	e.SetEntities("t", []Entity{{ID: "own", Name: "Minutnik", Kind: "timer", Icon: "timer", State: "info", Big: "5:00", Label: "Sekundy", Levels: []Level{{ID: "set", Label: "Minuty", Value: 5, Max: 180, Unit: " min", Step: 1}}}})
	if err := e.Cfg.Update(func(c *config.Config) error {
		c.Layout.Pages[0].Knobs[2] = &config.Control{Turn: &config.Turn{Entity: "t:own", Level: "set", Step: 10}, Press: &config.Action{Entity: "t:own", Do: "step"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e.Reload()
	for range 3 {
		e.Input(panel.Event{Kind: panel.Turn, Index: 2, Delta: 1})
	}
	if l := e.View().Looks[1]; l.Big != "8 min" {
		t.Errorf("obrót: %+v", l)
	}
	e.press(panel.Knob, 2, 0)
	until(t, "naciśnięcie", func() bool { s.mu.Lock(); defer s.mu.Unlock(); return slices.Contains(s.log, "own step") })
	s.mu.Lock()
	if n := len(s.log); s.log[n-1] != "own step" || s.log[n-2] != "own set=8" {
		t.Errorf("kolejność: %q", s.log)
	}
	s.mu.Unlock()
	until(t, "minutnik na klawiszach", func() bool { l := e.View().Looks; return l[0].Label == "Minutnik" && l[1].Label == "Sekundy" })
	// Naciśnięcie zmienia znaczenie poziomu, więc następny obrót liczy od wartości z modułu, a nie od poprzedniego celu.
	e.Input(panel.Event{Kind: panel.Turn, Index: 2, Delta: 1})
	if l := e.View().Looks[1]; l.Big != "6 min" {
		t.Errorf("obrót po naciśnięciu: %+v", l)
	}
	// Własna nazwa nie ukrywa tego, co się teraz ustawia.
	if err := e.Cfg.Update(func(c *config.Config) error { c.Names = map[string]string{"t:own": "Kuchnia"}; return nil }); err != nil {
		t.Fatal(err)
	}
	e.Reload()
	e.press(panel.Knob, 2, 0)
	until(t, "nazwa i pole", func() bool { l := e.View().Looks; return l[0].Label == "Kuchnia" && l[1].Label == "Sekundy" })
}

// Po zmianie rozmiaru obrazków panel jest czyszczony i rysowany od nowa w nowej wielkości.
func TestImageSize(t *testing.T) {
	e, _, u := setup(t, true)
	time.Sleep(50 * time.Millisecond)
	clears := u.count("CLE")
	sizes := func() int { // ile obrazków JPEG ma wymiar 76 × 76
		u.mu.Lock()
		defer u.mu.Unlock()
		return bytes.Count(u.out.Bytes(), []byte{0xFF, 0xC0, 0, 17, 8, 0, 76, 0, 76})
	}
	if sizes() != 0 {
		t.Fatal("76 px przed zmianą")
	}
	if err := e.Cfg.Update(func(c *config.Config) error { c.Panel.ImageSize = 76; return nil }); err != nil {
		t.Fatal(err)
	}
	e.Reload()
	until(t, "sześć nowych obrazków", func() bool { return sizes() == 6 })
	if n := u.count("CLE"); n != clears+1 {
		t.Errorf("czyszczenie: %d, było %d", n, clears)
	}
}
