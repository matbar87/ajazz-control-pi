// Package ble odbiera komunikaty, które czujniki Bluetooth rozgłaszają same z siebie.
// Niczego nie wysyła i z niczym się nie paruje.
package ble

import (
	"encoding/binary"
	"fmt"
	"log"
	"sync"
	"time"
)

// Advert to dane usługi z jednego komunikatu.
type Advert struct {
	Addr string // mac małymi literami, bez dwukropków
	UUID uint16
	Data []byte
	RSSI int
}

// Scanner nasłuchuje tylko wtedy, gdy ktoś tego potrzebuje.
type Scanner struct {
	mu   sync.Mutex
	next int
	subs map[int]func(Advert)
	stop chan struct{}
	keen time.Time     // do kiedy słuchać przez większą część czasu
	done chan struct{} // zamyka się, gdy ostatni nasłuch naprawdę się skończył
}

// Eager na pewien czas wydłuża nasłuch. Czujniki nadają odczyt co kilka minut i krótko, więc inaczej na pierwszy czeka się
// nawet godzinę, ale stale dłuższy nasłuch spowalniałby Wi-Fi.
func (s *Scanner) Eager(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t := time.Now().Add(d); t.After(s.keen) {
		s.keen = t
	}
}

func (s *Scanner) eager() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return time.Now().Before(s.keen)
}

// Listen dodaje odbiorcę. Pierwszy uruchamia Bluetooth, odejście ostatniego kończy nasłuch.
func (s *Scanner) Listen(f func(Advert)) (stop func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.subs == nil {
		s.subs = map[int]func(Advert){}
	}
	id := s.next
	s.next++
	s.subs[id] = f
	if s.stop == nil {
		before := s.done
		s.stop, s.done = make(chan struct{}), make(chan struct{})
		go func(stop, done chan struct{}) {
			defer close(done)
			if before != nil {
				<-before // poprzedni nasłuch na koniec wyłącza odbiornik
			}
			s.run(stop)
		}(s.stop, s.done)
	}
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.subs, id)
		if len(s.subs) == 0 && s.stop != nil {
			close(s.stop)
			s.stop = nil
		}
	}
}

var receive = scan // podmieniane w testach

func (s *Scanner) run(stop chan struct{}) {
	var last string
	for {
		err := receive(stop, s.Packet, s.eager)
		if err != nil && err.Error() != last {
			last = err.Error()
			log.Printf("Bluetooth: %v", err)
		}
		select {
		case <-stop:
			return
		case <-time.After(30 * time.Second):
		}
	}
}

// Packet przyjmuje surowe zdarzenie HCI i rozdaje je odbiorcom.
func (s *Scanner) Packet(b []byte) {
	for _, a := range parse(b) {
		s.mu.Lock()
		fs := make([]func(Advert), 0, len(s.subs))
		for _, f := range s.subs {
			fs = append(fs, f)
		}
		s.mu.Unlock()
		for _, f := range fs {
			f(a)
		}
	}
}

// parse czyta zdarzenie HCI „LE Advertising Report”.
func parse(b []byte) (out []Advert) {
	if len(b) < 5 || b[0] != 0x04 || b[1] != 0x3E || b[3] != 0x02 {
		return nil
	}
	n, p := int(b[4]), b[5:]
	for ; n > 0 && len(p) >= 10; n-- { // typ, rodzaj adresu, adres, długość, dane, siła sygnału
		l := int(p[8])
		if len(p) < 10+l {
			return
		}
		a := p[2:8]
		addr := fmt.Sprintf("%02x%02x%02x%02x%02x%02x", a[5], a[4], a[3], a[2], a[1], a[0])
		for d := p[9 : 9+l]; len(d) > 1 && d[0] > 0 && len(d) > int(d[0]); d = d[1+int(d[0]):] {
			if x := d[1 : 1+int(d[0])]; x[0] == 0x16 && len(x) >= 3 {
				out = append(out, Advert{Addr: addr, UUID: binary.LittleEndian.Uint16(x[1:]), Data: append([]byte(nil), x[3:]...), RSSI: int(int8(p[9+l]))})
			}
		}
		p = p[10+l:]
	}
	return
}
