package panel

import (
	"bytes"
	_ "embed"
	"errors"
	"image"
	"image/draw"
	"image/png"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/matbar87/klikaros/internal/lang"
)

// LogoPNG to logo startowe KlikarOS, rozłożone na sześć klawiszy.
//
//go:embed logo.png
var LogoPNG []byte

// Odstępy przy zapisie logo. Sprawdzone na panelu tej samej rodziny: zapis udaje się, gdy na klawiszach coś już jest,
// a między ostatnią porcją obrazka i potwierdzeniem nic innego nie idzie do panelu.
var LogoTimes = struct{ After, Pause, Reply time.Duration }{10 * time.Second, time.Second, 10 * time.Second} // After liczy się od otwarcia panelu

// waiting to panele po nieudanym zapisie logo: miejsce w USB z numerem, który zmienia się po włożeniu wtyczki.
// Ponowne otwarcie takiego panelu niczego nie naprawia, a wysłanie mu obrazków zostawiłoby czarne logo.
var waiting sync.Map

func plug(usb string) string {
	if usb == "" {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(usbDevices, usb, "devnum"))
	if err != nil {
		return ""
	}
	return usb + "/" + strings.TrimSpace(string(b))
}

// Waiting mówi, że panel w tym miejscu USB po nieudanym zapisie logo czeka na wyjęcie wtyczki.
func Waiting(usb string) bool { _, ok := waiting.Load(plug(usb)); return ok }

func (p *Panel) mute() {
	p.muted.Store(true)
	if p.plug != "" {
		waiting.Store(p.plug, true)
	}
}

var errNoReply error = lang.Err("panel nie potwierdził zapisu logo. Wyjmij jego wtyczkę USB i włóż ponownie, a zobaczysz, czy logo się zmieniło")

// CanLogo mówi, czy znamy sposób zapisu logo w tej odmianie panelu.
func (p *Panel) CanLogo() bool { return p.Rev.Screen != nil }

// Muted mówi, że po nieudanym zapisie logo panel czeka na wyjęcie wtyczki.
func (p *Panel) Muted() bool { return p.muted.Load() }

// SetLogo zapisuje w pamięci panelu obraz, który pokazuje on po włączeniu. Poprzedniego nie da się odczytać.
func (p *Panel) SetLogo() error {
	if !p.CanLogo() {
		return errors.New(lang.T("w tym panelu nie umiem zmienić logo"))
	}
	im, err := png.Decode(bytes.NewReader(LogoPNG))
	if err != nil {
		return err
	}
	all := image.Rectangle{Max: p.Rev.Screen.Size}
	rgba := image.NewRGBA(all)
	draw.Draw(rgba, all, im, im.Bounds().Min, draw.Src)
	jpg, _, err := p.Rev.Screen.Encode(rgba, all)
	if err != nil {
		return err
	}
	select {
	case <-time.After(time.Until(p.born.Add(LogoTimes.After))):
	case <-p.closed:
		return errors.New(lang.T("panel nie jest podłączony"))
	}
	p.mu.Lock() // do końca zapisu nikt inny nie może nic wysłać, nawet podtrzymania
	defer p.mu.Unlock()
	if p.Muted() {
		return errNoReply
	}
	time.Sleep(LogoTimes.Pause)
	n := len(jpg)
	err = p.commandLocked("LOG", byte(n>>24), byte(n>>16), byte(n>>8), byte(n), 1)
	for len(jpg) > 0 && err == nil {
		k := min(len(jpg), p.Rev.Packet)
		if k == len(jpg) { // wcześniejsze odpowiedzi nie dotyczą całego obrazu
			select {
			case <-p.ack:
			default:
			}
		}
		err, jpg = p.writePacket(jpg[:k]), jpg[k:]
	}
	if err != nil {
		p.mute() // panel czeka na resztę obrazu i każde polecenie wziąłby za jego część
		log.Printf(lang.T("panel: zapis logo nie powiódł się (%v)"), err)
		return errNoReply
	}
	select {
	case <-p.ack:
		time.Sleep(LogoTimes.Pause) // gdyby to była jeszcze odpowiedź na samo polecenie; zapis trwa do 0,3 s
	case <-p.closed:
		p.mute()
		return errNoReply
	case <-time.After(LogoTimes.Reply):
		// Odświeżenie ekranu po niepotwierdzonym zapisie zostawia w panelu czarne logo, więc aż do wyjęcia wtyczki
		// nie dostanie już żadnego obrazka.
		p.mute()
		return errNoReply
	}
	err = p.commandLocked("STP")
	time.Sleep(LogoTimes.Pause)
	return err
}

// logoReplied rozpoznaje potwierdzenie zapisu: raport z kodem 0 albo z nazwą polecenia.
func logoReplied(b []byte) bool {
	if len(b) < 16 || !bytes.HasPrefix(b, []byte("ACK\x00\x00OK")) {
		return false
	}
	return b[9] == 0 && b[10] == 0 || bytes.Contains(b[7:16], []byte("LOG"))
}
