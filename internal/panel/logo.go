package panel

import (
	"bytes"
	"embed"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/matbar87/klikaros/internal/lang"
	"github.com/matbar87/klikaros/internal/render"
)

// Gotowe loga startowe, rozłożone na sześć klawiszy. Ajazz jest narysowany od nowa według zdjęcia fabrycznego,
// bo panel nie pozwala go odczytać. To znak towarowy tej firmy: służy tylko do cofnięcia zmiany i nie obejmuje go licencja projektu.
//
//go:embed logo/*.png
var logos embed.FS

// LogoPNG zwraca gotowe logo o podanej nazwie: klikaros albo ajazz.
func LogoPNG(name string) ([]byte, error) {
	b, err := logos.ReadFile("logo/" + name + ".png")
	if err != nil {
		return nil, errors.New(lang.T("nie ma takiego logo"))
	}
	return b, nil
}

// maxLogo to największy plik logo. Panel tej samej rodziny przyjął 22 kB.
const maxLogo = 20 << 10

// logoImage przygotowuje obrazek PNG do zapisu: wypełnia nim ekran, a to, co wystaje, przycina.
func (s *Screen) logoImage(b []byte) ([]byte, error) {
	dst, err := render.Picture(b, s.Size, false)
	if err != nil {
		return nil, err
	}
	jpg, _, err := s.encode(dst, dst.Rect, maxLogo)
	return jpg, err
}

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

// AnyWaiting mówi, że na wyjęcie wtyczki czeka którykolwiek panel, także chwilowo zamknięty.
func AnyWaiting() (yes bool) {
	waiting.Range(func(k, _ any) bool {
		usb, _, _ := strings.Cut(k.(string), "/")
		yes = plug(usb) == k
		return !yes
	})
	return yes
}

func (p *Panel) mute() {
	p.muted.Store(true)
	if p.plug != "" {
		waiting.Store(p.plug, true)
	}
}

// ErrNoReply znaczy, że nie wiadomo, które logo jest teraz w panelu.
var ErrNoReply error = lang.Err("panel nie potwierdził zapisu logo. Wyjmij jego wtyczkę USB i włóż ponownie, a zobaczysz, czy logo się zmieniło")

// CanLogo mówi, czy znamy sposób zapisu logo w tej odmianie panelu.
func (p *Panel) CanLogo() bool { return p.Rev.Screen != nil }

// Muted mówi, że po nieudanym zapisie logo panel czeka na wyjęcie wtyczki.
func (p *Panel) Muted() bool { return p.muted.Load() }

// SetLogo zapisuje w pamięci panelu obrazek PNG, który pokazuje on po włączeniu. Poprzedniego nie da się odczytać.
func (p *Panel) SetLogo(picture []byte) error {
	if !p.CanLogo() {
		return errors.New(lang.T("w tym panelu nie umiem zmienić logo"))
	}
	jpg, err := p.Rev.Screen.logoImage(picture)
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
		return ErrNoReply
	}
	time.Sleep(LogoTimes.Pause)
	n := len(jpg)
	if err := p.commandLocked("LOG", byte(n>>24), byte(n>>16), byte(n>>8), byte(n), 1); err != nil {
		if !errors.Is(err, os.ErrClosed) { // mimo błędu polecenie mogło dojść
			p.mute()
		}
		return err
	}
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
		return ErrNoReply
	}
	select {
	case <-p.ack:
		time.Sleep(LogoTimes.Pause) // gdyby to była jeszcze odpowiedź na samo polecenie; zapis trwa do 0,3 s
	case <-p.closed:
		p.mute()
		return ErrNoReply
	case <-time.After(LogoTimes.Reply):
		// Odświeżenie ekranu po niepotwierdzonym zapisie zostawia w panelu czarne logo, więc aż do wyjęcia wtyczki
		// nie dostanie już żadnego obrazka.
		p.mute()
		return ErrNoReply
	}
	if err := p.commandLocked("STP"); err != nil { // logo jest już zapisane, a połączenie naprawi się samo
		log.Printf("panel: %v", err)
	}
	time.Sleep(LogoTimes.Pause)
	return nil
}

// logoReplied rozpoznaje potwierdzenie zapisu: raport z kodem 0 albo z nazwą polecenia.
func logoReplied(b []byte) bool {
	if len(b) < 16 || !bytes.HasPrefix(b, []byte("ACK\x00\x00OK")) {
		return false
	}
	return b[9] == 0 && b[10] == 0 || bytes.Contains(b[7:16], []byte("LOG"))
}
