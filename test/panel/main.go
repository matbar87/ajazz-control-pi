// Program panel udaje AKP03E w systemie uruchomionym w QEMU: tworzy urządzenie HID przez /dev/uhid,
// a stan ekranów i naciskanie klawiszy udostępnia przez HTTP na porcie 9000.
package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"log"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

type state struct {
	Keys       [6][]byte `json:"keys"` // ostatnio wyświetlone obrazki JPEG
	Brightness int       `json:"brightness"`
	Shows      int       `json:"shows"`
	Beats      int       `json:"beats"`
	Errors     []string  `json:"errors"`
}

func main() {
	switch {
	case len(os.Args) == 5 && os.Args[1] == "api":
		api(os.Args[2], os.Args[3], os.Args[4])
		return
	case len(os.Args) == 4 && os.Args[1] == "modul": // insmod w obrazie nie przyjmuje parametrów
		f, err := os.Open(os.Args[2])
		if err == nil {
			err = unix.FinitModule(int(f.Fd()), os.Args[3], 0)
		}
		if err != nil {
			log.Fatal(err)
		}
		return
	case len(os.Args) == 3 && os.Args[1] == "bt":
		bluetooth(os.Args[2])
		return
	}
	f, err := os.OpenFile("/dev/uhid", os.O_RDWR, 0)
	if err != nil {
		log.Fatal(err)
	}
	pid, _ := strconv.ParseUint(os.Args[1], 16, 16)
	// Strona użycia 0xFFA0, wejście 512 B, wyjście 1024 B, bez numerów raportów.
	desc := []byte{0x06, 0xA0, 0xFF, 0x09, 0x01, 0xA1, 0x01, 0x15, 0x00, 0x26, 0xFF, 0x00, 0x75, 0x08,
		0x09, 0x02, 0x96, 0x00, 0x02, 0x81, 0x02, 0x09, 0x03, 0x96, 0x00, 0x04, 0x91, 0x02, 0xC0}
	b := make([]byte, 4376+4)
	le := binary.LittleEndian
	le.PutUint32(b, 11) // UHID_CREATE2
	copy(b[4:], "Ajazz AKP03E")
	le.PutUint16(b[4+256:], uint16(len(desc)))
	le.PutUint16(b[4+258:], 3) // USB
	le.PutUint32(b[4+260:], 0x0300)
	le.PutUint32(b[4+264:], uint32(pid))
	copy(b[4+276:], desc)
	if _, err := f.Write(b); err != nil {
		log.Fatal(err)
	}
	var mu sync.Mutex
	var s state
	screen := image.NewRGBA(image.Rect(0, 0, 240, 320))
	fail := func(m string, a ...any) { s.Errors = append(s.Errors, fmt.Sprintf(m, a...)) }
	go func() {
		pend := map[int][]byte{}
		key, left := -1, 0
		buf := make([]byte, 8192)
		for {
			n, err := f.Read(buf)
			if err != nil {
				log.Fatal(err)
			}
			if n < 4+4098 || le.Uint32(buf) != 6 { // UHID_OUTPUT
				continue
			}
			d := buf[4 : 4+int(le.Uint16(buf[4+4096:]))]
			mu.Lock()
			if len(d) != 1025 || d[0] != 0 {
				fail("pakiet %d B, raport %d", len(d), d[0])
			}
			d = d[1:]
			switch {
			case left > 0:
				k := min(left, len(d))
				pend[key] = append(pend[key], d[:k]...)
				left -= k
			case string(d[:5]) != "CRT\x00\x00":
				fail("obcy pakiet %x", d[:12])
			case string(d[5:8]) == "BAT":
				key, left = int(d[12])-1, int(d[10])<<8|int(d[11])
				if left > 8192 { // prawdziwy panel gubi resztę i pokazuje barwne pasy
					fail("obrazek ma %d B", left)
				}
				pend[key] = nil
			case string(d[5:8]) == "LIG":
				s.Brightness = int(d[10])
			case string(d[5:8]) == "CLE":
				s.Keys = [6][]byte{}
				clear(screen.Pix)
			case string(d[5:8]) == "STP":
				for k, v := range pend {
					if k < 0 || k > 5 {
						fail("klawisz %d", k)
						continue
					}
					s.Keys[k] = v
					if pid>>12 == 3 {
						if err := paint(screen, k, v); err != nil {
							fail("obrazek klawisza %d: %v", k, err)
						}
					}
				}
				if pid>>12 == 3 && len(pend) > 0 {
					s.Keys = windows(screen)
				}
				clear(pend)
				s.Shows++
			case string(d[5:12]) == "CONNECT":
				s.Beats++
			case string(d[5:8]) == "DIS":
			default:
				fail("polecenie %q", d[5:12])
			}
			mu.Unlock()
		}
	}()
	http.HandleFunc("/state", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		_ = json.NewEncoder(w).Encode(s)
	})
	send := func(code, st byte) {
		ev := make([]byte, 4+2+4096)
		le.PutUint32(ev, 12) // UHID_INPUT2
		le.PutUint16(ev[4:], 512)
		copy(ev[6:], "ACK\x00\x00OK\x00\x00")
		ev[6+9], ev[6+10] = code, st
		if _, err := f.Write(ev); err != nil {
			log.Print(err)
		}
	}
	// /press?code=1&ms=50 naciska i puszcza, /press?code=91&ms=0 wysyła samo zdarzenie obrotu.
	http.HandleFunc("/press", func(w http.ResponseWriter, r *http.Request) {
		c, _ := strconv.ParseUint(r.FormValue("code"), 16, 8)
		ms, _ := strconv.Atoi(r.FormValue("ms"))
		if ms == 0 {
			send(byte(c), 0)
			return
		}
		send(byte(c), 1)
		if pid>>12 == 3 { // rewizja 1 nie zgłasza puszczenia
			time.Sleep(time.Duration(ms) * time.Millisecond)
			send(byte(c), 0)
		}
	})
	http.HandleFunc("/sh", func(w http.ResponseWriter, r *http.Request) { shell(w, r) })
	log.Print("PANEL-ATRAPA gotowa")
	log.Fatal(http.ListenAndServe(":9000", nil))
}

// paint rysuje obrazek tak jak prawdziwa rewizja 2: bez skalowania, od stałego punktu klawisza, a za duży przesuwa,
// żeby zmieścił się na ekranie 240 × 320. Obraz jest obrócony o 90° w prawo.
func paint(screen *image.RGBA, key int, jpg []byte) error {
	im, err := jpeg.Decode(bytes.NewReader(jpg))
	if err != nil {
		return err
	}
	at := image.Pt([]int{148, 45}[key/3], []int{20, 124, 228}[key%3])
	if im.Bounds().Dx() > 240 || im.Bounds().Dy() > 320 {
		return fmt.Errorf("za duży: %v", im.Bounds())
	}
	up := func(n int) int { return (n + 15) &^ 15 } // prawdziwy panel liczy miejsce całymi blokami JPEG
	at.X, at.Y = min(at.X, 240-up(im.Bounds().Dx())), min(at.Y, 320-up(im.Bounds().Dy()))
	draw.Draw(screen, im.Bounds().Add(at), im, image.Point{}, draw.Src)
	return nil
}

// windows to widok przez sześć okienek obudowy.
func windows(screen *image.RGBA) (out [6][]byte) {
	for k := range out {
		x, y := []int{143, 37}[k/3], []int{16, 120, 226}[k%3]
		im := image.NewRGBA(image.Rect(0, 0, 76, 76))
		draw.Draw(im, im.Rect, screen, image.Pt(x, y), draw.Src)
		var b bytes.Buffer
		_ = jpeg.Encode(&b, im, &jpeg.Options{Quality: 95})
		out[k] = b.Bytes()
	}
	return
}
