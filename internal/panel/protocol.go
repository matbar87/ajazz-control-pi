// Package panel obsługuje panele Ajazz AKP03E, AKP153E i ich odmiany przez USB HID (hidraw).
//
// Protokół nie jest udokumentowany przez producenta. Stałe pochodzą z projektów
// 4ndv/mirajazz, 4ndv/opendeck-akp03, 4ndv/opendeck-akp153 i tomekceszke/ajazz-akp03e.
package panel

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/lang"
)

const (
	packetSize = 1024 // dane pakietu, bez bajtu z numerem raportu; najstarsze oprogramowanie ma 512
	inputSize  = 512

	keys03 = 6 // klawisze LCD w AKP03E
)

// Revision opisuje różnice między odmianami AKP03E.
type Revision struct {
	Name         string
	VID, PID     uint16
	SendsRelease bool // panel zgłasza też puszczenie klawisza
	Format       ImageFormat
	Screen       *Screen // nil: położenia klawiszy na ekranie nie są znane
	Packet       int     // wielkość pakietu; 0 to packetSize
	Kind         string  // rodzaj panelu, np. config.AKP153; pusty to AKP03E
	Side         int     // bok obrazka na małych ekranikach AKP153
}

// codes153 to numery klawiszy AKP153 w kolejności wierszami, a po nich trzech małych ekraników.
var codes153 = []byte{13, 10, 7, 4, 1, 14, 11, 8, 5, 2, 15, 12, 9, 6, 3, 16, 17, 18}

// Keys to liczba obrazków, które pokazuje panel.
func (r *Revision) Keys() int {
	if r.Kind == config.AKP153 {
		return len(codes153)
	}
	return keys03
}

// code to numer klawisza w protokole.
func (r *Revision) code(key int) byte {
	if r.Kind == config.AKP153 {
		return codes153[key]
	}
	return byte(key + 1)
}

// SizeOf to bok obrazka klawisza.
func (r *Revision) SizeOf(key int) int {
	if r.Side > 0 && key >= len(codes153)-3 {
		return r.Side
	}
	return r.Format.Size
}

// RevisionFor dobiera ustawienia po identyfikatorze USB. Nowsza, nieznana odmiana dostaje ustawienia
// rewizji 2; rozmiar i obrót obrazków można poprawić w konfiguratorze.
func RevisionFor(vid, pid uint16) (Revision, bool) {
	r := Revision{VID: vid, PID: pid, Name: fmt.Sprintf(lang.T("nieznana rewizja %04x:%04x"), vid, pid), Format: ImageFormat{Size: 64, Rotate: 90}}
	switch uint32(vid)<<16 | uint32(pid) {
	case 0x0300_1001, 0x0300_1002, 0x0300_1003, 0x6602_1000, 0x6602_1002, 0x0B00_1001:
		r.Name, r.Format = "rewizja 1", ImageFormat{Size: 60, Rotate: 0}
	case 0x0300_3002, 0x0300_3003, 0x6603_1002, 0x6603_1003, 0x1500_3001, 0x5548_1001, 0x0200_2000:
		r.Name, r.Format, r.SendsRelease, r.Screen = "rewizja 2", ImageFormat{Size: 64, Rotate: 90}, true, screen2
	case 0x0300_1010, 0x0300_1020, 0x5548_6674, 0x5548_6670, 0x0B00_1000, 0x0C00_1000, 0x0A00_1001, 0x0500_1001, 0x0600_1000, 0x0400_1000:
		r.Name, r.Kind, r.Format, r.Side = "AKP153", config.AKP153, ImageFormat{Size: 85, Rotate: 270}, 85
	case 0x0300_3010, 0x0300_3011, 0x6603_1014, 0x6603_1005, 0x0B00_1005, 0x1500_3003, 0x1500_3004, 0x1500_3005, 0x0100_1008, 0x1200_2014, 0x1200_2026:
		r.Name, r.Kind, r.Format, r.Side, r.SendsRelease = "AKP153 rew. 2", config.AKP153, ImageFormat{Size: 95, Rotate: 270}, 82, true
	default:
		return r, false
	}
	return r, true
}

// Kind to rodzaj elementu, który zgłosił zdarzenie.
type Kind int

const (
	Key   Kind = iota // klawisz LCD
	Round             // okrągły przycisk
	Knob              // wciśnięcie pokrętła
	Turn              // obrót pokrętła
	Swipe             // przesunięcie palcem: Index 0 w bok, 1 w pionie, a Delta +1 to następna strona
	Unknown
)

// Event to jedno zdarzenie z panelu.
type Event struct {
	Kind  Kind
	Index int  // od zera; pokrętła: 0 lewe, 1 duże, 2 prawe
	Down  bool // dla Key, Round i Knob
	Delta int  // dla Turn i Swipe: -1 w lewo, +1 w prawo
	Code  byte
	At    time.Time
}

// parse zamienia raport wejściowy na zdarzenie.
func (r *Revision) parse(b []byte, sendsRelease bool) (Event, bool) {
	if len(b) < 11 || !bytes.HasPrefix(b, []byte("ACK")) || b[9] == 0 {
		return Event{}, false
	}
	e := Event{Code: b[9], Down: b[10] != 0 || !sendsRelease}
	if r.Kind == config.AKP153 {
		if e.Index = bytes.IndexByte(codes153, b[9]); e.Index < 0 {
			e.Kind = Unknown
		}
		return e, true
	}
	switch c := b[9]; {
	case c >= 1 && c <= keys03:
		e.Kind, e.Index = Key, int(c)-1
	case c == 0x25:
		e.Kind, e.Index = Round, 0
	case c == 0x30:
		e.Kind, e.Index = Round, 1
	case c == 0x31:
		e.Kind, e.Index = Round, 2
	case c == 0x33:
		e.Kind, e.Index = Knob, 0
	case c == 0x35:
		e.Kind, e.Index = Knob, 1
	case c == 0x34:
		e.Kind, e.Index = Knob, 2
	case c == 0x90 || c == 0x91:
		e.Kind, e.Index, e.Delta = Turn, 0, int(c&1)*2-1
	case c == 0x50 || c == 0x51:
		e.Kind, e.Index, e.Delta = Turn, 1, int(c&1)*2-1
	case c == 0x60 || c == 0x61:
		e.Kind, e.Index, e.Delta = Turn, 2, int(c&1)*2-1
	default:
		e.Kind = Unknown
	}
	return e, true
}

// Panel to otwarte połączenie z panelem. Metody zapisu są bezpieczne współbieżnie.
type Panel struct {
	Rev Revision

	mu     sync.Mutex
	rw     io.ReadWriteCloser
	closed chan struct{}
	once   sync.Once
	light  int // ostatnio ustawiona jasność
	born   time.Time
	ack    chan struct{} // panel potwierdził zapis obrazu
	plug   string        // patrz waiting
	muted  atomic.Bool   // po nieudanym zapisie logo idzie już tylko podtrzymanie
	trace  trace
}

// trace to ostatnie zdarzenia na łączu. Gdy panel zniknie, widać w dzienniku, co działo się tuż przedtem.
type trace struct {
	mu         sync.Mutex
	input      Event
	sent       time.Time // ostatni udany zapis
	bytes, all int       // wielkość ostatniej porcji obrazków i wszystkich razem
	err        error     // pierwszy błąd
	failed     time.Time
}

func (t *trace) fail(err error) {
	t.mu.Lock()
	if t.err == nil {
		t.err, t.failed = err, time.Now()
	}
	t.mu.Unlock()
}

// Trace opisuje po zerwaniu połączenia, co działo się przed pierwszym błędem.
func (p *Panel) Trace() string {
	t := &p.trace
	t.mu.Lock()
	defer t.mu.Unlock()
	at := t.failed
	if t.err == nil {
		at = time.Now()
	}
	ago := func(x time.Time) string { return fmt.Sprintf("%.1f s", at.Sub(x).Seconds()) }
	out := []string{fmt.Sprintf(lang.T("wysłano %d kB"), t.all>>10)}
	if !t.input.At.IsZero() {
		out = append(out, fmt.Sprintf(lang.T("kod 0x%02x %s wcześniej"), t.input.Code, ago(t.input.At)))
	}
	if !t.sent.IsZero() {
		out = append(out, fmt.Sprintf(lang.T("ostatni zapis %s wcześniej, obrazki %d kB"), ago(t.sent), t.bytes>>10))
	}
	if t.err != nil {
		out = append(out, t.err.Error())
	}
	return strings.Join(out, ", ")
}

// New przejmuje połączenie i co 10 s wysyła sygnał podtrzymania.
func New(rw io.ReadWriteCloser, rev Revision) *Panel {
	if rev.Packet == 0 {
		rev.Packet = packetSize
	}
	p := &Panel{Rev: rev, rw: rw, closed: make(chan struct{}), born: time.Now(), ack: make(chan struct{}, 1)}
	go func() {
		t := time.NewTicker(10 * time.Second)
		defer t.Stop()
		bad := 0
		for {
			select {
			case <-t.C:
				if bad++; p.command("CONNECT") == nil {
					bad = 0
				}
				if bad == 2 { // panel nie odpowiada, więc trzeba go otworzyć od nowa
					p.Close()
				}
			case <-p.closed:
				return
			}
		}
	}()
	return p
}

func (p *Panel) Close() error {
	var err error
	p.once.Do(func() { close(p.closed); err = p.rw.Close() })
	return err
}

// writePacket wysyła jeden pakiet; pierwszy bajt to numer raportu HID (0).
func (p *Panel) writePacket(data []byte) error {
	if len(data) > p.Rev.Packet {
		return fmt.Errorf(lang.T("pakiet ma %d bajtów, limit to %d"), len(data), p.Rev.Packet)
	}
	buf := make([]byte, 1+p.Rev.Packet)
	copy(buf[1:], data)
	_, err := p.rw.Write(buf)
	if err != nil {
		p.trace.fail(err)
		return err
	}
	p.trace.mu.Lock()
	p.trace.sent = time.Now()
	p.trace.mu.Unlock()
	return nil
}

func (p *Panel) commandLocked(name string, args ...byte) error {
	if p.Muted() && name != "CONNECT" {
		return nil
	}
	return p.writePacket(append(append([]byte{'C', 'R', 'T', 0, 0}, name...), args...))
}

func (p *Panel) command(name string, args ...byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.commandLocked(name, args...)
}

// Init budzi panel, czyści ekrany i ustawia jasność. Panel bywa uśpiony, a wtedy
// pierwsza sekwencja tylko go budzi, dlatego jest wysyłana dwa razy.
func (p *Panel) Init(brightness int) error {
	for i := range 2 {
		if i > 0 {
			time.Sleep(500 * time.Millisecond)
		}
		p.mu.Lock()
		p.light = 0 // za pierwszym razem uśpiony panel mógł nie posłuchać
		p.mu.Unlock()
		for _, do := range []func() error{func() error { return p.command("DIS") }, func() error { return p.SetBrightness(brightness) }, p.Clear} {
			if err := do(); err != nil { // zawieszony panel odpowiada błędem dopiero po kilku sekundach, więc dalej nie ma sensu
				return err
			}
		}
	}
	return nil
}

// SetBrightness ustawia jasność w zakresie 0–100. Rozjaśnia stopniowo, żeby podświetlenie nie pobrało nagle dużo prądu:
// panel jest zasilany przez Raspberry Pi, a po spadku napięcia potrafi zawiesić się aż do wyjęcia wtyczki.
func (p *Panel) SetBrightness(v int) error {
	v = min(max(v, 0), 100)
	p.mu.Lock()
	defer p.mu.Unlock()
	for p.light+lightStep < v {
		if err := p.commandLocked("LIG", 0, 0, byte(p.light+lightStep)); err != nil {
			return err
		}
		p.light += lightStep
		time.Sleep(lightPause)
	}
	p.light = v
	return p.commandLocked("LIG", 0, 0, byte(v))
}

const (
	lightStep  = 10
	lightPause = 30 * time.Millisecond
)

// Clear czyści wszystkie ekrany.
func (p *Panel) Clear() error {
	return errors.Join(p.command("CLE", 0, 0, 0, 0xFF), p.command("STP"))
}

// Show wysyła obrazki JPEG (indeks klawisza → dane) i wyświetla je naraz.
func (p *Panel) Show(images map[int][]byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.Muted() {
		return nil
	}
	size := 0
	for _, jpg := range images {
		size += len(jpg)
	}
	p.trace.mu.Lock()
	p.trace.bytes = size
	p.trace.all += size
	p.trace.mu.Unlock()
	for key, jpg := range images {
		if key < 0 || key >= p.Rev.Keys() {
			return fmt.Errorf(lang.T("nie ma klawisza LCD nr %d"), key)
		}
		if len(jpg) == 0 || len(jpg) > MaxImage {
			return fmt.Errorf(lang.T("obrazek klawisza %d ma niedozwolony rozmiar %d B"), key, len(jpg))
		}
		if err := p.commandLocked("BAT", 0, 0, byte(len(jpg)>>8), byte(len(jpg)), p.Rev.code(key)); err != nil {
			return err
		}
		for len(jpg) > 0 {
			n := min(len(jpg), p.Rev.Packet)
			if err := p.writePacket(jpg[:n]); err != nil {
				return err
			}
			jpg = jpg[n:]
		}
	}
	return p.commandLocked("STP")
}

// Events czyta zdarzenia aż do błędu lub zamknięcia panelu, po czym zamyka kanał.
func (p *Panel) Events() <-chan Event {
	ch := make(chan Event, 64)
	go func() {
		defer close(ch)
		buf := make([]byte, inputSize)
		release := p.Rev.SendsRelease
		for {
			n, err := p.rw.Read(buf)
			if err != nil {
				select {
				case <-p.closed: // zamknęliśmy sami
				default:
					p.trace.fail(err)
				}
				return
			}
			if logoReplied(buf[:n]) {
				select {
				case p.ack <- struct{}{}:
				default:
				}
				continue
			}
			// Nieznana odmiana: niezerowy bajt stanu zdradza, że zgłasza też puszczenie.
			release = release || n > 10 && buf[9] != 0 && buf[10] != 0
			e, ok := p.Rev.parse(buf[:n], release)
			if !ok {
				continue
			}
			e.At = time.Now()
			p.trace.mu.Lock()
			p.trace.input = e
			p.trace.mu.Unlock()
			select {
			case ch <- e:
			case <-p.closed:
				return
			}
		}
	}()
	return ch
}
