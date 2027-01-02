package panel

import (
	"bytes"
	"image/jpeg"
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
	fail  bool // zapis obrazu kończy się błędem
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
	if err := p.SetLogo(); err != nil {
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
	if err := p.SetLogo(); err != errNoReply || !p.Muted() {
		t.Errorf("bez potwierdzenia: %v", err)
	}
	_, _, _ = p.Show(map[int][]byte{0: {1}}), p.Clear(), p.SetBrightness(50)
	if err := p.SetLogo(); err != errNoReply {
		t.Error(err)
	}
	_ = p.command("CONNECT")
	if got := d.sent(); got != "LOG CON" { // odświeżenie zostawiłoby czarne logo
		t.Errorf("po nieudanym zapisie %s", got)
	}

	// Po ponownym otwarciu ten sam panel nadal czeka, a po włożeniu wtyczki numer w USB jest już inny.
	old := usbDevices
	defer func() { usbDevices = old }()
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
	if err := p.SetLogo(); err != errNoReply || !Waiting("1-1") {
		t.Errorf("po błędzie zapisu: %v", err)
	}
	if num("6"); Waiting("1-1") || Waiting("") {
		t.Error("po włożeniu wtyczki panel nadal czeka")
	}

	rev, _ = RevisionFor(0x0300, 0x3010)
	d, p = open(false)
	if err := p.SetLogo(); err == nil || d.sent() != "" {
		t.Errorf("nieznany sposób zapisu: %v, %s", err, d.sent())
	}
}
