package panel

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type pipe struct {
	in  *bytes.Buffer
	out bytes.Buffer
}

func (p *pipe) Read(b []byte) (int, error) {
	if p.in.Len() == 0 {
		return 0, io.EOF
	}
	return p.in.Read(b[:min(len(b), inputSize)])
}
func (p *pipe) Write(b []byte) (int, error) { return p.out.Write(b) }
func (p *pipe) Close() error                { return nil }

func report(code, state byte) []byte {
	b := make([]byte, inputSize)
	copy(b, "ACK\x00\x00OK\x00\x00")
	b[9], b[10] = code, state
	return b
}

func TestEvents(t *testing.T) {
	codes := map[byte]Event{
		1: {Kind: Key, Index: 0}, 6: {Kind: Key, Index: 5}, 0x25: {Kind: Round, Index: 0}, 0x30: {Kind: Round, Index: 1}, 0x31: {Kind: Round, Index: 2},
		0x33: {Kind: Knob, Index: 0}, 0x35: {Kind: Knob, Index: 1}, 0x34: {Kind: Knob, Index: 2},
		0x90: {Kind: Turn, Index: 0, Delta: -1}, 0x91: {Kind: Turn, Index: 0, Delta: 1}, 0x50: {Kind: Turn, Index: 1, Delta: -1}, 0x51: {Kind: Turn, Index: 1, Delta: 1},
		0x60: {Kind: Turn, Index: 2, Delta: -1}, 0x61: {Kind: Turn, Index: 2, Delta: 1}, 0x77: {Kind: Unknown},
	}
	for c, want := range codes {
		e, ok := (&Revision{}).parse(report(c, 1), true)
		if !ok || e.Kind != want.Kind || e.Index != want.Index || e.Delta != want.Delta || !e.Down {
			t.Errorf("0x%02x: %+v", c, e)
		}
	}
	if e, _ := (&Revision{}).parse(report(1, 0), true); e.Down {
		t.Error("rewizja 2: puszczenie odczytane jako naciśnięcie")
	}
	if e, _ := (&Revision{}).parse(report(1, 0), false); !e.Down {
		t.Error("rewizja 1: każde zdarzenie to naciśnięcie")
	}
	for _, b := range [][]byte{nil, make([]byte, 5), make([]byte, inputSize), report(0, 0)} {
		if _, ok := (&Revision{}).parse(b, true); ok {
			t.Errorf("śmieci uznane za zdarzenie: % x", b[:min(len(b), 12)])
		}
	}

	p := New(&pipe{in: bytes.NewBuffer(append(report(2, 1), report(2, 0)...))}, Revision{SendsRelease: true})
	defer p.Close()
	var got []bool
	for e := range p.Events() {
		got = append(got, e.Down)
	}
	if len(got) != 2 || !got[0] || got[1] {
		t.Errorf("zdarzenia: %v", got)
	}
}

func TestShow(t *testing.T) {
	io := &pipe{in: &bytes.Buffer{}}
	p := New(io, Revision{})
	defer p.Close()
	jpg := bytes.Repeat([]byte{7}, 1500)
	if err := p.Show(map[int][]byte{2: jpg}); err != nil {
		t.Fatal(err)
	}
	b := io.out.Bytes()
	if len(b) != 4*(1+packetSize) { // nagłówek, dwa pakiety obrazka, wyświetlenie
		t.Fatalf("wysłano %d B", len(b))
	}
	pk := func(i int) []byte { return b[i*(1+packetSize)+1 : (i+1)*(1+packetSize)] }
	if want := []byte{'C', 'R', 'T', 0, 0, 'B', 'A', 'T', 0, 0, 1500 >> 8, 1500 & 0xFF, 3}; !bytes.Equal(pk(0)[:13], want) {
		t.Errorf("nagłówek % x", pk(0)[:13])
	}
	if pk(2)[475] != 7 || pk(2)[476] != 0 || string(pk(3)[5:8]) != "STP" {
		t.Error("zła treść pakietów")
	}
	for k, j := range map[int][]byte{6: {1}, -1: {1}, 0: {}, 1: make([]byte, 70000)} {
		if p.Show(map[int][]byte{k: j}) == nil {
			t.Errorf("przyjęto klawisz %d z obrazkiem %d B", k, len(j))
		}
	}
}

// Obrót o 90° w prawo przenosi lewy górny róg do prawego górnego.
func TestRotate(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := range 32 {
		for x := range 32 {
			src.Set(x, y, color.White)
		}
	}
	for rot, corner := range map[int]image.Point{0: {8, 8}, 90: {56, 8}, 180: {56, 56}, 270: {8, 56}} {
		b, err := ImageFormat{Size: 64, Rotate: rot}.Encode(src)
		if err != nil {
			t.Fatal(err)
		}
		im, err := jpeg.Decode(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range []image.Point{{8, 8}, {56, 8}, {56, 56}, {8, 56}} {
			if r, _, _, _ := im.At(p.X, p.Y).RGBA(); (r > 0x8000) != (p == corner) {
				t.Errorf("obrót %d: jasny róg nie jest w %v", rot, corner)
			}
		}
	}
}

func TestFind(t *testing.T) {
	sys := t.TempDir()
	add := func(name, id string, desc []byte) {
		d := filepath.Join(sys, name, "device")
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(d, "uevent"), []byte("DRIVER=hid-generic\nHID_ID=0003:"+id+"\n"), 0o644)
		_ = os.WriteFile(filepath.Join(d, "report_descriptor"), desc, 0o644)
	}
	vendor := []byte{0x06, 0xA0, 0xFF, 0x09, 0x01}
	add("hidraw0", "00000300:00003002", []byte{0x05, 0x01, 0x09, 0x06}) // klawiatura tego samego panelu
	add("hidraw1", "00000300:00003002", vendor)
	add("hidraw2", "0000046D:0000C52B", []byte{0x06, 0x00, 0xFF, 0x09, 0x01}) // obcy odbiornik
	add("hidraw3", "00000300:00009999", vendor)
	add("hidraw4", "00005548:00001001", vendor) // ten sam sprzęt pod inną marką
	got, err := findIn(sys, "/dev")
	if err != nil || len(got) != 3 || !got[2].Known || got[0].Dev != "/dev/hidraw1" || !got[0].Known || !got[0].Rev.SendsRelease || got[1].Known {
		t.Errorf("%+v %v", got, err)
	}
}

func TestPacketSize(t *testing.T) {
	desc := func(in, out byte) []byte {
		return []byte{0x06, 0xA0, 0xFF, 0x09, 0x01, 0xA1, 0x01, 0x75, 0x08, 0x96, 0, in, 0x09, 1, 0x81, 2, 0x96, 0, out, 0x09, 2, 0x91, 2, 0xC0}
	}
	for want, d := range map[int][]byte{512: desc(2, 2), 1024: desc(2, 4)} {
		if n := packetFrom(d); n != want {
			t.Errorf("%d, powinno być %d", n, want)
		}
	}
	if n := packetFrom([]byte{0x06, 0xA0}); n != packetSize {
		t.Error(n)
	}
}

// feed podaje kolejne raporty wejściowe.
type feed struct{ in chan []byte }

func (f feed) Read(b []byte) (int, error) {
	x, ok := <-f.in
	if !ok {
		return 0, io.EOF
	}
	return copy(b, x), nil
}
func (feed) Write(b []byte) (int, error) { return len(b), nil }
func (feed) Close() error                { return nil }

// Nieznana odmiana musi działać i wtedy, gdy zgłasza puszczenie klawisza, i wtedy, gdy nie.
func TestUnknownRevision(t *testing.T) {
	rev, known := RevisionFor(0x0300, 0x1004)
	if known || rev.Name == "" || rev.Format.Size == 0 {
		t.Fatalf("%+v", rev)
	}
	for _, c := range []struct {
		state []byte
		want  string
	}{{[]byte{0, 0}, "[true true]"}, {[]byte{1, 0, 1, 0}, "[true false true false]"}} {
		f := feed{make(chan []byte, 9)}
		for _, s := range c.state {
			b := make([]byte, inputSize)
			copy(b, "ACK")
			b[9], b[10] = 1, s
			f.in <- b
		}
		close(f.in)
		var got []bool
		p := New(f, rev)
		for e := range p.Events() {
			got = append(got, e.Down)
		}
		p.Close()
		if fmt.Sprint(got) != c.want {
			t.Errorf("%v: %v", c.state, got)
		}
	}
}

// Nawet szum na całym ekranie musi się zmieścić w jednym obrazku.
func TestScreenSize(t *testing.T) {
	im := image.NewRGBA(image.Rectangle{Max: screen2.Size})
	x := uint32(1)
	for i := range im.Pix {
		x = x*1664525 + 1013904223
		im.Pix[i] = byte(x >> 24)
	}
	b, _, err := screen2.Encode(im, im.Rect)
	if err != nil || len(b) == 0 || len(b) > MaxImage {
		t.Fatalf("%d B, %v", len(b), err)
	}
	c, err := jpeg.DecodeConfig(bytes.NewReader(b))
	if err != nil || c.Width != 240 || c.Height != 320 {
		t.Errorf("%+v %v", c, err)
	}
	for k := range screen2.Windows {
		if r := screen2.Tile(k); !r.In(im.Rect) || r.Min.X+(r.Dx()+15)&^15 > 320 || r.Dy()%16 != 0 || r.Max.X < screen2.Windows[k].Max.X {
			t.Errorf("klawisz %d: %v", k, r)
		}
		// Obrazek musi zakrywać okienko w pionie, także przesunięte kalibracją, a górny nie może ruszać dolnego.
		r, w := screen2.Strip(k), screen2.Windows[k]
		if !r.In(im.Rect) || r.Dx()%16 != 0 || r.Dy()%16 != 0 || r.Min.Y > w.Min.Y-12 || r.Max.Y < w.Max.Y+12 || r.Max.X < w.Max.X ||
			r.Min.X > w.Min.X+4 || r.Dy() < screen2.Origins[k].Y+8 || k < 3 && r.Overlaps(screen2.Windows[k+3]) {
			t.Errorf("klawisz %d: %v nie zakrywa %v", k, r, w)
		}
	}
}

// Okienka dopasowane przez użytkownika na prawdziwym panelu: równe, w równych odstępach.
func TestWindows(t *testing.T) {
	for i, w := range screen2.Windows {
		want := image.Rect(0, 0, 76, 76).Add(image.Pt([]int{16, 120, 226}[i%3], []int{21, 127}[i/3]))
		if w != want {
			t.Errorf("klawisz %d: %v, z kalibracji wyszło %v", i+1, w, want)
		}
	}
}

// AKP153 liczy klawisze od prawej, kolumnami, a małe ekraniki mają własny rozmiar obrazka.
func Test153(t *testing.T) {
	r, ok := RevisionFor(0x0300, 0x3010)
	if !ok || r.Keys() != 18 || !r.SendsRelease || r.SizeOf(14) != 95 || r.SizeOf(15) != 82 {
		t.Fatalf("%+v", r)
	}
	for code, want := range map[byte]int{13: 0, 1: 4, 15: 10, 3: 14, 16: 15, 18: 17} {
		if e, _ := r.parse(report(code, 1), true); e.Kind != Key || e.Index != want || r.code(want) != code {
			t.Errorf("kod %d: %+v", code, e)
		}
	}
	if e, _ := r.parse(report(0x25, 1), true); e.Kind != Unknown {
		t.Errorf("nieznany kod: %+v", e)
	}
	old, _ := RevisionFor(0x0300, 0x1010)
	old.Packet = 512
	if old.SendsRelease || old.SizeOf(0) != 85 || old.SizeOf(17) != 85 {
		t.Errorf("%+v", old)
	}
	io := &pipe{in: &bytes.Buffer{}}
	p := New(io, old)
	defer p.Close()
	if err := p.Show(map[int][]byte{17: bytes.Repeat([]byte{7}, 600)}); err != nil {
		t.Fatal(err)
	}
	if b := io.out.Bytes(); len(b) != 4*513 || !bytes.HasPrefix(b, []byte("\x00CRT\x00\x00BAT\x00\x00\x02\x58\x12")) {
		t.Errorf("pakiety: %d % x", len(b), b[:20])
	}
	if p.Show(map[int][]byte{18: {1}}) == nil {
		t.Error("przyjęto klawisz nr 18")
	}
}

// Po zerwaniu połączenia dziennik mówi, co działo się przed pierwszym błędem, a podświetlenie rozjaśnia się stopniowo.
func TestTrace(t *testing.T) {
	io := &pipe{in: bytes.NewBuffer(report(0x33, 1))}
	p := New(io, Revision{SendsRelease: true})
	defer p.Close()
	if err := p.SetBrightness(35); err != nil {
		t.Fatal(err)
	}
	if err := p.SetBrightness(5); err != nil {
		t.Fatal(err)
	}
	var got []byte
	for b := io.out.Bytes(); len(b) > 0; b = b[1+p.Rev.Packet:] {
		got = append(got, b[11])
	}
	if !bytes.Equal(got, []byte{10, 20, 30, 35, 5}) {
		t.Errorf("jasność: %v", got)
	}
	if err := p.Show(map[int][]byte{0: make([]byte, 3<<10)}); err != nil {
		t.Fatal(err)
	}
	for range p.Events() {
	}
	p.trace.fail(os.ErrClosed) // liczy się pierwszy błąd
	s := p.Trace()
	for _, want := range []string{"3 kB", "0x33", "EOF"} {
		if !strings.Contains(s, want) {
			t.Errorf("brak %q: %s", want, s)
		}
	}
}
