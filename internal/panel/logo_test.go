package panel

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// deck udaje panel, który po odebraniu całego logo wysyła potwierdzenie.
type deck struct {
	mu    sync.Mutex
	names []string
	logo  []byte
	left  int
	mute  bool
	fail  bool  // zapis obrazu kończy się błędem
	dead  error // panel nie przyjmuje już niczego
	in    chan []byte
	once  sync.Once
}

func (d *deck) Read(b []byte) (int, error) {
	r, ok := <-d.in
	if !ok {
		return 0, io.EOF
	}
	return copy(b, r), nil
}
func (d *deck) Close() error { d.once.Do(func() { close(d.in) }); return nil }
func (d *deck) Write(b []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	p := b[1:]
	if d.dead != nil {
		return 0, d.dead
	}
	if d.left > 0 {
		if d.fail {
			return 0, io.ErrClosedPipe
		}
		n := min(d.left, len(p))
		d.logo = append(d.logo, p[:n]...)
		if d.left -= n; d.left == 0 && !d.mute {
			d.in <- report(0, 0)
		}
		return len(b), nil
	}
	name := strings.TrimRight(string(p[5:8]), "\x00")
	d.names = append(d.names, name)
	if name == "LOG" {
		if !d.mute {
			d.in <- report(0, 0) // dodatkowa odpowiedź na samo polecenie niczego nie psuje
		}
		d.left = int(p[8])<<24 | int(p[9])<<16 | int(p[10])<<8 | int(p[11])
		if p[12] != 1 {
			d.names = append(d.names, "zły nagłówek")
		}
	}
	return len(b), nil
}
func (d *deck) sent() string { d.mu.Lock(); defer d.mu.Unlock(); return strings.Join(d.names, " ") }

func TestLogo(t *testing.T) {
	LogoTimes.After, LogoTimes.Pause, LogoTimes.Reply = 0, time.Millisecond, 50*time.Millisecond
	rev, _ := RevisionFor(0x0300, 0x3002)
	ours, err := LogoPNG("klikaros")
	if err != nil {
		t.Fatal(err)
	}
	open := func(mute bool) (*deck, *Panel) {
		d := &deck{in: make(chan []byte, 4), mute: mute}
		p := New(d, rev)
		go func() {
			for range p.Events() {
			}
		}()
		t.Cleanup(func() { p.Close() })
		return d, p
	}
	d, p := open(false)
	if err := p.SetLogo(ours); err != nil {
		t.Fatal(err)
	}
	if got := d.sent(); got != "LOG STP" {
		t.Errorf("wysłano %s", got)
	}
	if c, err := jpeg.DecodeConfig(bytes.NewReader(d.logo)); err != nil || c.Width != 240 || c.Height != 320 {
		t.Errorf("logo %+v %v", c, err)
	}
	if err := p.SetBrightness(5); err != nil || p.Muted() || d.sent() != "LOG STP LIG" {
		t.Errorf("po zapisie %s %v", d.sent(), err)
	}

	d, p = open(true)
	if err := p.SetLogo(ours); err != ErrNoReply || !p.Muted() {
		t.Errorf("bez potwierdzenia: %v", err)
	}
	_, _, _ = p.Show(map[int][]byte{0: {1}}), p.Clear(), p.SetBrightness(50)
	if err := p.SetLogo(ours); err != ErrNoReply {
		t.Error(err)
	}
	_ = p.command("CONNECT")
	if got := d.sent(); got != "LOG CON" { // odświeżenie zostawiłoby czarne logo
		t.Errorf("po nieudanym zapisie %s", got)
	}

	// Po ponownym otwarciu ten sam panel nadal czeka, a po włożeniu wtyczki numer w USB jest już inny.
	old := usbDevices
	defer func() { usbDevices = old; waiting.Clear() }()
	usbDevices = t.TempDir()
	num := func(n string) {
		if err := os.MkdirAll(filepath.Join(usbDevices, "1-1"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(usbDevices, "1-1", "devnum"), []byte(n+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	num("5")
	d, p = open(false)
	d.fail, p.plug = true, plug("1-1")
	if err := p.SetLogo(ours); err != ErrNoReply || !Waiting("1-1") || !AnyWaiting() {
		t.Errorf("po błędzie zapisu: %v", err)
	}
	if num("6"); Waiting("1-1") || Waiting("") || AnyWaiting() {
		t.Error("po włożeniu wtyczki panel nadal czeka")
	}

	// Panel, do którego nie doszło nawet polecenie, ma stare logo i wystarczy go otworzyć ponownie.
	d, p = open(false)
	d.dead, p.plug = os.ErrClosed, plug("1-1")
	if err := p.SetLogo(ours); err == nil || err == ErrNoReply || p.Muted() || AnyWaiting() {
		t.Errorf("bez polecenia: %v", err)
	}
	d.dead = io.ErrNoProgress // a tu mogło dojść
	if err := p.SetLogo(ours); err == nil || !p.Muted() || !AnyWaiting() {
		t.Errorf("polecenie z błędem: %v", err)
	}

	rev, _ = RevisionFor(0x0300, 0x3010)
	d, p = open(false)
	if err := p.SetLogo(ours); err == nil || d.sent() != "" {
		t.Errorf("nieznany sposób zapisu: %v, %s", err, d.sent())
	}
}

func TestLogoImage(t *testing.T) {
	for _, n := range []string{"klikaros", "ajazz"} {
		b, err := LogoPNG(n)
		if err != nil {
			t.Fatal(err)
		}
		if jpg, err := screen2.logoImage(b); err != nil || len(jpg) > maxLogo {
			t.Errorf("%s: %d B, %v", n, len(jpg), err)
		}
	}
	if _, err := LogoPNG("../logo/ajazz"); err == nil {
		t.Error("ścieżka w nazwie")
	}
	file := func(w, h int, at func(x, y int) color.Color) []byte {
		im := image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				im.Set(x, y, at(x, y))
			}
		}
		var b bytes.Buffer
		if err := png.Encode(&b, im); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	red, green := color.NRGBA{255, 0, 0, 255}, color.NRGBA{0, 255, 0, 255}
	// Z szerokiego obrazka zostaje środek, a przezroczyste miejsca są czarne. Panel dostaje go obróconego w prawo.
	jpg, err := screen2.logoImage(file(1000, 240, func(x, y int) color.Color {
		switch {
		case x < 330 || x > 670:
			return red
		case y > 120:
			return color.NRGBA{}
		}
		return green
	}))
	if err != nil {
		t.Fatal(err)
	}
	im, err := jpeg.Decode(bytes.NewReader(jpg))
	if err != nil || im.Bounds().Size() != image.Pt(240, 320) {
		t.Fatalf("%v %v", im.Bounds(), err)
	}
	for p, want := range map[image.Point]color.NRGBA{{230, 5}: green, {230, 315}: green, {10, 160}: {A: 255}} {
		r, g, b, _ := im.At(p.X, p.Y).RGBA()
		if max(int(r>>8)-int(want.R), int(g>>8)-int(want.G), int(b>>8)-int(want.B), int(want.G)-int(g>>8)) > 40 {
			t.Errorf("%v: %d %d %d", p, r>>8, g>>8, b>>8)
		}
	}
	// Szum to najgorszy przypadek dla JPEG, a mimo to ma się zmieścić.
	k := uint32(1)
	noise := file(320, 240, func(int, int) color.Color {
		k = k*1664525 + 1013904223
		return color.NRGBA{uint8(k >> 24), uint8(k >> 16), uint8(k >> 8), 255}
	})
	if jpg, err := screen2.logoImage(noise); err != nil || len(jpg) > maxLogo {
		t.Errorf("szum: %d B, %v", len(jpg), err)
	}
	for _, b := range [][]byte{nil, []byte("nie"), file(2000, 10, func(int, int) color.Color { return red })} {
		if _, err := screen2.logoImage(b); err == nil {
			t.Error("przyjęty zły plik")
		}
	}
}
