package ble

import (
	"encoding/hex"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	// Dwa raporty: czujnik LYWSD03MMC i telefon bez danych usługi.
	b, _ := hex.DecodeString("043e34" + "02" + "02" +
		"0000" + "f4830238c1a4" + "17" + "1616" + "95fe" + "58585b0550f4830238c1a4" + "95ef58763c26000097e2abb5"[:16] + "c4" +
		"0001" + "010203040506" + "03" + "02011a" + "b0")
	got := parse(b)
	if len(got) != 1 || got[0].Addr != "a4c1380283f4" || got[0].UUID != 0xFE95 || got[0].RSSI != -60 || hex.EncodeToString(got[0].Data) != "58585b0550f4830238c1a495ef58763c260000" {
		t.Fatalf("%+v %x", got, got[0].Data)
	}
	for i := range b { // ucięte i losowe dane nie mogą wywrócić programu
		parse(b[:i])
		c := append([]byte(nil), b...)
		c[i] = 0xFF
		parse(c)
	}
}

// Nowy nasłuch zaczyna się dopiero, gdy poprzedni skończy, bo ten na koniec wyłącza odbiornik.
func TestRestart(t *testing.T) {
	old := receive
	defer func() { receive = old }()
	log := make(chan string, 10)
	receive = func(stop <-chan struct{}, _ func([]byte), _ func() bool) error {
		log <- "włącz"
		<-stop
		time.Sleep(50 * time.Millisecond)
		log <- "wyłącz"
		return nil
	}
	s := &Scanner{}
	stop := s.Listen(func(Advert) {})
	if x := <-log; x != "włącz" {
		t.Fatal(x)
	}
	stop()
	stop = s.Listen(func(Advert) {})
	if a, b := <-log, <-log; a != "wyłącz" || b != "włącz" {
		t.Errorf("%s, %s", a, b)
	}
	stop()
	<-log
}

func TestEager(t *testing.T) {
	s := &Scanner{}
	if s.eager() {
		t.Error("długi nasłuch bez prośby")
	}
	s.Eager(time.Hour)
	s.Eager(time.Nanosecond) // krótsza prośba nie skraca dłuższej
	if !s.eager() {
		t.Error("krótki nasłuch mimo prośby")
	}
}
