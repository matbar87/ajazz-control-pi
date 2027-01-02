// Package home łączy panele w jednym domu. Każdy panel jest samodzielny albo dołączony do głównego: wtedy moduły działają
// tylko na głównym, a dołączony dostaje od niego urządzenia i odsyła mu polecenia.
package home

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/core"
	"github.com/matbar87/klikaros/internal/lang"
	"github.com/matbar87/klikaros/internal/mdns"
)

const (
	service = "_klikaros._tcp"
	Plain   = "klikaros" // ten adres ma zawsze jeden panel w sieci
	Old     = "ajazz"    // adres sprzed wersji 2.0
)

// fresh mówi, jak długo panel uchodzi za obecny w sieci; pytanie o niego idzie co pół minuty.
var fresh = 100 * time.Second

// Panel to inny panel znaleziony w sieci.
type Panel struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Addr  string `json:"addr"` // IP, a gdy trzeba, z portem
	Ver   string `json:"ver"`
	Main  string `json:"main,omitempty"` // do kogo jest dołączony
	First bool   `json:"first,omitempty"`
	born  int64
	seen  time.Time
}

type Home struct {
	Cfg     *config.Store
	Engine  *core.Engine
	MDNS    *mdns.Server
	Client  *http.Client
	Version string
	File    string                                                         // urządzenia panelu głównego z ostatniego razu
	Picture func(module, url string) string                                // zaczyna pobierać okładkę, jeśli jeszcze jej nie ma
	Check   func(secret string) error                                      // kod albo hasło do tego panelu
	Update  func() error                                                   // aktualizuje ten panel
	Rename  func(hosts []string)                                           // wywoływane po zmianie adresów
	Lang    func(code string) error                                        // zmienia język na ten z panelu głównego
	Copy    func(shape config.Shape, l config.Layout, screen string) error // przyjmuje układ z innego panelu
	Modules func() []string                                                // włączone moduły; nil pomija tę informację
	Restart func()
	Trial   func() bool // nowa wersja jest jeszcze na próbę i ponowne uruchomienie by ją wycofało

	mu      sync.Mutex
	panels  map[string]Panel
	members map[string]*member
	hosts   []string
	txt     string
	link    linkState
	job     job
	kick    chan struct{}
	used    time.Time // ostatnie polecenie z dołączonego panelu
}

// member to dołączony panel z punktu widzenia głównego.
type member struct {
	ver  string
	addr string
	on   int // otwarte połączenia
	last time.Time
	err  string // dlaczego nie udała się jego aktualizacja
	send chan message
}

func (h *Home) Init() {
	h.panels, h.members, h.kick = map[string]Panel{}, map[string]*member{}, make(chan struct{}, 1)
	if h.Cfg.Get().Home.ID == "" {
		if err := h.Cfg.Update(func(c *config.Config) error { c.Home.ID = config.NewID(); return nil }); err != nil {
			log.Printf(lang.T("zapis ustawień: %v"), err)
		}
	}
	h.Engine.Relay, h.Engine.Seen = h.relay, h.seen
	if h.Joined() {
		h.link.lists, h.link.titles = map[string][]core.Entity{}, map[string]string{}
		h.Engine.Title = func(module string) string { h.mu.Lock(); defer h.mu.Unlock(); return h.link.titles[module] }
	}
}

// Joined mówi, czy ten panel jest dołączony do innego.
func (h *Home) Joined() bool { return h.Cfg.Get().Home.Main != nil }

// Slug zamienia nazwę na część adresu: „Mała kuchnia” → „mala-kuchnia”.
func Slug(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if i := strings.IndexRune("ąćęłńóśźżäöüéè", r); i >= 0 {
			r = []rune("acelnoszzaouee")[slices.Index([]rune("ąćęłńóśźżäöüéè"), r)]
		}
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
		} else if b.Len() > 0 && !strings.HasSuffix(b.String(), "-") {
			b.WriteByte('-')
		}
	}
	s := b.String()
	if len(s) > 30 {
		s = s[:30]
	}
	return strings.Trim(s, "-")
}

// Run szuka innych paneli i pilnuje adresów; w dołączonym panelu trzyma też połączenie z głównym.
func (h *Home) Run(ctx context.Context) {
	stop := h.MDNS.Browse(service, h.found)
	defer stop()
	if h.Joined() {
		go h.follow(ctx)
	}
	for {
		h.address()
		select {
		case <-ctx.Done():
			return
		case <-h.kick:
		case <-time.After(10 * time.Second):
		}
	}
}

func (h *Home) found(s mdns.Service) {
	id := s.TXT["id"]
	if id == "" || len(id) > 40 || len(s.TXT["name"]) > 200 {
		return
	}
	if _, err := netip.ParseAddr(s.IP); err != nil || !local(s.IP) {
		return
	}
	addr := s.IP
	if s.Port != 80 {
		addr = fmt.Sprintf("%s:%d", addr, s.Port)
	}
	born, _ := strconv.ParseInt(s.TXT["born"], 10, 64)
	p := Panel{ID: id, Name: s.TXT["name"], Addr: addr, Ver: s.TXT["ver"], Main: s.TXT["main"], First: s.TXT["first"] == "1", born: born, seen: time.Now()}
	h.mu.Lock()
	was, known := h.panels[id]
	if known || len(h.panels) < 50 {
		h.panels[id] = p
	}
	h.mu.Unlock()
	was.seen = p.seen
	if !known || was != p {
		h.Kick()
	}
}

// Kick od razu sprawdza adresy, np. po zmianie nazwy albo ustawieniu hasła.
func (h *Home) Kick() {
	select {
	case h.kick <- struct{}{}:
	default:
	}
}

// before ustala, który panel dostaje zwykły adres klikaros.local: samodzielny przed dołączonym, skonfigurowany przed nowym,
// a z kilku takich najstarszy.
func before(a, b Panel) bool {
	rank := func(p Panel) int {
		switch {
		case p.First:
			return 1
		case p.Main != "":
			return 2
		}
		return 0
	}
	return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(a.born, b.born), strings.Compare(a.ID, b.ID)) < 0
}

func (h *Home) me() Panel {
	c := h.Cfg.Get()
	p := Panel{ID: c.Home.ID, Name: c.Home.Name, Ver: h.Version, First: c.Password == "", born: c.Home.Born}
	if c.Home.Main != nil {
		p.Main = c.Home.Main.ID
	}
	return p
}

// Own to stały adres panelu, np. „klikaros-salon”.
func Own(p Panel) string {
	if s := Slug(p.Name); s != "" {
		return Plain + "-" + s
	}
	return Plain + "-" + p.ID[:min(len(p.ID), 4)]
}

func (h *Home) address() {
	me := h.me()
	first, taken := true, false
	h.mu.Lock()
	for id, p := range h.panels {
		if id == me.ID || time.Since(p.seen) > fresh {
			continue
		}
		first = first && !before(p, me)
		taken = taken || Own(p) == Own(me) && p.ID < me.ID // dwa panele o tej samej nazwie
	}
	h.mu.Unlock()
	own := Own(me)
	if taken {
		own += "-" + me.ID[:min(len(me.ID), 4)]
	}
	hosts := []string{own}
	if first {
		hosts = append(hosts, Plain, Old)
	}
	txt := []string{"id=" + me.ID, "name=" + me.Name, "ver=" + me.Ver, "born=" + strconv.FormatInt(me.born, 10), "main=" + me.Main, "first=0"}
	if me.First {
		txt[5] = "first=1"
	}
	now := strings.Join(append(txt, hosts...), "\n")
	h.mu.Lock()
	same := now == h.txt
	h.hosts, h.txt = hosts, now
	h.mu.Unlock()
	if !same {
		h.MDNS.SetHosts(hosts...)
		h.MDNS.Announce(service, me.ID, txt...)
		if h.Rename != nil {
			h.Rename(hosts)
		}
	}
}

// Hosts to nazwy, pod którymi otwiera się konfigurator; pierwsza jest stała.
func (h *Home) Hosts() []string { h.mu.Lock(); defer h.mu.Unlock(); return slices.Clone(h.hosts) }

// Host to adres do pokazania: krótki, jeśli należy do tego panelu.
func (h *Home) Host() string {
	l := h.Hosts()
	if slices.Contains(l, Plain) || len(l) == 0 {
		return Plain
	}
	return l[0]
}

// Others to panele widoczne teraz w sieci.
func (h *Home) Others() []Panel {
	me := h.Cfg.Get().Home.ID
	h.mu.Lock()
	defer h.mu.Unlock()
	out := []Panel{}
	for id, p := range h.panels {
		if id != me && time.Since(p.seen) < fresh {
			out = append(out, p)
		}
	}
	slices.SortFunc(out, func(a, b Panel) int { return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.ID, b.ID)) })
	return out
}

// Info to dane dla konfiguratora.
type Info struct {
	ID      string       `json:"id"`
	Name    string       `json:"name"`
	Host    string       `json:"host"`
	Main    *MainInfo    `json:"main,omitempty"`
	Members []MemberInfo `json:"members"`
	Found   []Panel      `json:"found"`
	Job     *JobInfo     `json:"job,omitempty"`
}

type MainInfo struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Addr   string `json:"addr"`
	Online bool   `json:"online"`
	Error  string `json:"error,omitempty"`
}

type MemberInfo struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Addr   string `json:"addr"`
	Online bool   `json:"online"`
	Last   int64  `json:"last,omitempty"` // ostatnio w sieci, w sekundach
	Ver    string `json:"ver,omitempty"`
	Error  string `json:"error,omitempty"`
}

func (h *Home) Info() Info {
	c := h.Cfg.Get().Home
	out := Info{ID: c.ID, Name: c.Name, Host: h.Host(), Members: []MemberInfo{}, Found: h.Others()}
	h.mu.Lock()
	defer h.mu.Unlock()
	if c.Main != nil {
		out.Main = &MainInfo{c.Main.ID, c.Main.Name, c.Main.Addr, h.link.on, h.link.err}
	}
	for _, m := range c.Members {
		i := MemberInfo{ID: m.ID, Name: m.Name, Addr: m.Addr}
		if s := h.members[m.ID]; s != nil {
			i.Online, i.Ver, i.Error = s.on > 0, s.ver, s.err
			i.Addr = cmp.Or(s.addr, i.Addr)
			if !i.Online && !s.last.IsZero() {
				i.Last = s.last.Unix()
			}
		}
		if p, ok := h.panels[m.ID]; ok { // nazwę mógł ktoś zmienić na tamtym panelu
			i.Name = cmp.Or(p.Name, i.Name)
		}
		out.Members = append(out.Members, i)
	}
	if h.job.on {
		out.Job = &JobInfo{h.job.now, h.job.ver}
	}
	return out
}

// SetName nazywa ten panel.
func (h *Home) SetName(name string) error {
	name = strings.TrimSpace(name)
	if len([]rune(name)) > 30 {
		return errors.New(lang.T("nazwa może mieć najwyżej 30 znaków"))
	}
	defer h.Kick()
	return h.Cfg.Update(func(c *config.Config) error { c.Home.Name = name; return nil })
}

func hash(token string) string { s := sha256.Sum256([]byte(token)); return hex.EncodeToString(s[:]) }

func newToken() string { return rand.Text() + rand.Text() }
