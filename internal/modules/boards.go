package modules

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"image/png"
	"math"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/matbar87/klikaros/internal/render"
)

// Boards przechowuje plansze, które moduły udostępniają telewizorom.
// Telewizor nie umie się zalogować, więc adres zawiera losowy klucz.
type Boards struct {
	mu   sync.Mutex
	key  string
	Port int
	list map[string]board
}

type board struct {
	name string
	data render.Board
}

type BoardInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func NewBoards(port int) *Boards {
	return &Boards{key: strings.ToLower(rand.Text()), Port: port, list: map[string]board{}}
}

func (b *Boards) Set(id, name string, data render.Board) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.list) < 100 || b.list[id].name != "" {
		b.list[id] = board{name, data}
	}
}

func (b *Boards) Drop(module string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for id := range b.list {
		if strings.HasPrefix(id, module+".") {
			delete(b.list, id)
		}
	}
}

func (b *Boards) List() []BoardInfo {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := []BoardInfo{}
	for id, x := range b.list {
		out = append(out, BoardInfo{id, x.name})
	}
	slices.SortFunc(out, func(a, b BoardInfo) int { return strings.Compare(a.ID, b.ID) })
	return out
}

// URL zwraca adres planszy widoczny dla urządzenia peer.
func (b *Boards) URL(id, peer string) string {
	ip := "127.0.0.1"
	if c, err := net.Dial("udp4", net.JoinHostPort(peer, "9")); err == nil {
		ip = c.LocalAddr().(*net.UDPAddr).IP.String()
		c.Close()
	}
	return fmt.Sprintf("http://%s:%d/tv/%s/%s.png", ip, b.Port, b.key, id)
}

// ChimeURL to adres sygnału dla głośnika, który nie ma własnego.
func (b *Boards) ChimeURL(peer string) string {
	return strings.TrimSuffix(b.URL("", peer), ".png") + "sygnal.wav"
}

// chime to dwa uderzenia dzwonka: 16 bitów, mono, 22 050 próbek na sekundę.
var chime = sync.OnceValue(func() []byte {
	const rate = 22050
	n := rate * 9 / 5
	w := make([]int16, n)
	for _, tone := range []struct{ at, hz float64 }{{0, 1046.5}, {0.28, 784}} {
		for i := int(tone.at * rate); i < n; i++ {
			t := float64(i)/rate - tone.at
			v := 0.0
			for _, h := range []struct{ k, loud, fade float64 }{{1, 1, 3.2}, {2, 0.35, 5}, {3.01, 0.15, 8}} {
				v += h.loud * math.Exp(-h.fade*t) * math.Sin(2*math.Pi*tone.hz*h.k*t)
			}
			fade := min(t/0.004, 1) * min(float64(n-i)/(rate/20), 1) // bez trzasku na początku i końcu
			w[i] += int16(v * fade * 11000)
		}
	}
	var b bytes.Buffer
	size := uint32(2 * n)
	for _, x := range []any{[]byte("RIFF"), 36 + size, []byte("WAVEfmt "), uint32(16), uint16(1), uint16(1), uint32(rate), uint32(2 * rate), uint16(2), uint16(16), []byte("data"), size, w} {
		_ = binary.Write(&b, binary.LittleEndian, x)
	}
	return b.Bytes()
})

// Chime oddaje sygnał głośnikowi.
func (b *Boards) Chime(w http.ResponseWriter, r *http.Request) {
	if r.PathValue("key") != b.key {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "audio/wav")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	http.ServeContent(w, r, "sygnal.wav", time.Time{}, bytes.NewReader(chime()))
}

func (b *Boards) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	x, ok := b.list[strings.TrimSuffix(r.PathValue("id"), ".png")]
	ok = ok && r.PathValue("key") == b.key
	b.mu.Unlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, render.DrawBoard(x.data)); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	_, _ = w.Write(buf.Bytes())
}
