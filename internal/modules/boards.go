package modules

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"image/png"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/matbar87/ajazz-control-pi/internal/render"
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
