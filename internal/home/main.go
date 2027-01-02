package home

import (
	"cmp"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/core"
	"github.com/matbar87/klikaros/internal/lang"
	"github.com/matbar87/klikaros/internal/modules"
	"github.com/matbar87/klikaros/internal/render"
)

// message idzie z panelu głównego do dołączonego, po jednym w wierszu.
type message struct {
	Hello   *hello      `json:"hello,omitempty"`
	List    *moduleList `json:"list,omitempty"`
	Gone    []string    `json:"gone,omitempty"` // moduły, których już nie ma
	Alert   *core.Alert `json:"alert,omitempty"`
	Hush    bool        `json:"hush,omitempty"`
	Seen    string      `json:"seen,omitempty"`    // ktoś nacisnął migający klawisz tego urządzenia
	Modules []string    `json:"modules,omitempty"` // zawsze z „core”, żeby pusta lista też doszła; wszystkie włączone, także te, które jeszcze nie ruszyły; idzie na początku połączenia
	Do      string      `json:"do,omitempty"`      // update, copy, unlink
	To      string      `json:"to,omitempty"`      // ekran dla copy
}

type hello struct {
	Name     string `json:"name"`
	Lang     string `json:"lang"`
	TimeZone string `json:"timeZone"`
}

type moduleList struct {
	Module   string        `json:"module"`
	Title    string        `json:"title"`
	Entities []core.Entity `json:"entities"`
}

// command to polecenie z dołączonego panelu.
type command struct {
	Module string   `json:"module,omitempty"`
	ID     string   `json:"id,omitempty"`
	Action string   `json:"action,omitempty"`
	Value  string   `json:"value,omitempty"`
	Level  string   `json:"level,omitempty"`
	To     *float64 `json:"to,omitempty"`
	Hush   bool     `json:"hush,omitempty"`
	Seen   string   `json:"seen,omitempty"`
	Error  *string  `json:"error,omitempty"` // nie udała się aktualizacja
	Leave  bool     `json:"leave,omitempty"`
}

// share to układ jednego ekranu panelu głównego, do skopiowania.
type share struct {
	ID     string        `json:"id"`
	Name   string        `json:"name"`
	Shape  config.Shape  `json:"shape"`
	Layout config.Layout `json:"layout"`
}

const ping = 10 * time.Second

// Handler obsługuje dołączone panele; adresy zaczynają się od /api/link/.
func (h *Home) Handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("POST /api/link/join", func(w http.ResponseWriter, r *http.Request) {
		var q struct{ Secret, ID, Name string }
		if json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&q) != nil {
			fail(w, 400, lang.T("niezrozumiałe dane"))
			return
		}
		token, err := h.admit(q.Secret, q.ID, q.Name, host(r.RemoteAddr))
		if err != nil {
			fail(w, 403, err.Error())
			return
		}
		c := h.Cfg.Get()
		_ = json.NewEncoder(w).Encode(map[string]string{"id": c.Home.ID, "name": c.Home.Name, "token": token, "lang": lang.Get(), "timeZone": c.TimeZone})
	})
	auth := func(p string, f func(w http.ResponseWriter, r *http.Request, id string)) {
		m.HandleFunc(p, func(w http.ResponseWriter, r *http.Request) {
			t := hash(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
			for _, x := range h.Cfg.Get().Home.Members {
				if subtle.ConstantTimeCompare([]byte(t), []byte(x.Token)) == 1 {
					f(w, r, x.ID)
					return
				}
			}
			fail(w, 401, lang.T("ten panel nie jest już dołączony"))
		})
	}
	m.HandleFunc("GET /api/link/prove", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		for _, x := range h.Cfg.Get().Home.Members {
			if a, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok && x.ID == q.Get("id") && len(q.Get("nonce")) >= 20 {
				_ = json.NewEncoder(w).Encode(map[string]string{"proof": proof(x.Token, q.Get("nonce"), hostOf(a.String()))})
				return
			}
		}
		fail(w, 401, lang.T("ten panel nie jest już dołączony"))
	})
	auth("GET /api/link/stream", h.stream)
	auth("POST /api/link/do", func(w http.ResponseWriter, r *http.Request, id string) {
		var c command
		if json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&c) != nil {
			fail(w, 400, lang.T("niezrozumiałe dane"))
			return
		}
		if err := h.obey(r.Context(), id, c); err != nil {
			fail(w, 400, err.Error())
			return
		}
		_, _ = io.WriteString(w, "{}")
	})
	auth("GET /api/link/picture", func(w http.ResponseWriter, r *http.Request, _ string) {
		q := r.URL.Query()
		for range 60 { // pobranie może chwilę potrwać
			if h.Picture(q.Get("module"), q.Get("url")) != "" {
				if b, ok := render.Covers.PNG(q.Get("url")); ok {
					w.Header().Set("Content-Type", "image/png")
					_, _ = w.Write(b)
					return
				}
			}
			select {
			case <-r.Context().Done():
				return
			case <-time.After(250 * time.Millisecond):
			}
		}
		fail(w, 404, lang.T("nie ma tej okładki"))
	})
	auth("GET /api/link/layouts", func(w http.ResponseWriter, _ *http.Request, _ string) {
		c := h.Cfg.Get()
		out := []share{{Name: "AKP03E", Shape: config.Main, Layout: c.Layout}}
		for i := range c.Screens {
			s := &c.Screens[i]
			s.Layout.Scenes = c.Scenes
			out = append(out, share{s.ID, s.Name, s.Shape(), s.Layout})
		}
		if len(out) > 1 && !c.Layout.Used() { // układ panelu, którego nigdy nie podłączono
			out = out[1:]
		}
		_ = json.NewEncoder(w).Encode(out)
	})
	auth("GET /api/link/icon/{name}", func(w http.ResponseWriter, r *http.Request, _ string) {
		b, err := render.Custom.File(r.PathValue("name"))
		if err != nil {
			fail(w, 404, err.Error())
			return
		}
		_, _ = w.Write(b)
	})
	return m
}

func fail(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func host(addr string) string {
	if a, _, err := net.SplitHostPort(addr); err == nil {
		return a
	}
	return addr
}

// admit dołącza panel, który podał kod z ekranu albo hasło do konfiguratora.
func (h *Home) admit(secret, id, name, addr string) (string, error) {
	c := h.Cfg.Get()
	switch {
	case c.Password == "":
		return "", errors.New(lang.T("najpierw ustaw hasło na tamtym panelu"))
	case c.Home.Main != nil:
		return "", fmt.Errorf(lang.T("tamten panel sam jest dołączony do panelu %s"), cmp.Or(c.Home.Main.Name, c.Home.Main.ID))
	case id == "" || id == c.Home.ID || len(id) > 40 || len([]rune(name)) > 30:
		return "", errors.New(lang.T("niezrozumiałe dane"))
	}
	if err := h.Check(secret); err != nil {
		return "", fmt.Errorf(lang.T("tamten panel: %w"), err)
	}
	token := newToken()
	err := h.Cfg.Update(func(c *config.Config) error {
		c.Home.Members = slices.DeleteFunc(c.Home.Members, func(m config.Member) bool { return m.ID == id })
		if len(c.Home.Members) >= 16 {
			return errors.New(lang.T("za dużo dołączonych paneli"))
		}
		c.Home.Members = append(c.Home.Members, config.Member{ID: id, Name: name, Token: hash(token), Addr: addr})
		return nil
	})
	log.Printf(lang.T("dom: panel %s dołączony"), cmp.Or(name, id))
	return token, err
}

// obey wykonuje polecenie dołączonego panelu.
// Idle mówi, czy od czasu d nikt nie sterował niczym z dołączonych paneli.
func (h *Home) Idle(d time.Duration) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return time.Since(h.used) >= d
}

func (h *Home) obey(ctx context.Context, from string, c command) error {
	switch {
	case c.Hush:
		h.Engine.Hush()
		h.tell(message{Hush: true}, from)
		return nil
	case c.Seen != "":
		h.Engine.Calm(c.Seen)
		h.tell(message{Seen: c.Seen}, from)
		return nil
	case c.Leave:
		return h.Remove(from)
	case c.Error != nil:
		h.mu.Lock()
		if m := h.members[from]; m != nil {
			m.err = *c.Error
		}
		h.mu.Unlock()
		h.Engine.Touch()
		return nil
	}
	h.mu.Lock()
	h.used = time.Now()
	h.mu.Unlock()
	p := h.Engine.Provider(c.Module)
	if p == nil {
		return errors.New(lang.T("moduł nie działa"))
	}
	if c.To != nil {
		return p.Level(ctx, c.ID, c.Level, *c.To)
	}
	return p.Action(ctx, c.ID, c.Action, c.Value)
}

// stream wysyła dołączonemu panelowi urządzenia i przypomnienia, dopóki jest połączony.
func (h *Home) stream(w http.ResponseWriter, r *http.Request, id string) {
	f, ok := w.(http.Flusher)
	if !ok {
		fail(w, 500, lang.T("brak obsługi"))
		return
	}
	q := r.URL.Query()
	send := make(chan message, 16)
	h.mu.Lock()
	m := h.members[id]
	if m == nil {
		m = &member{}
		h.members[id] = m
	}
	m.on++
	m.ver, m.addr, m.send = q.Get("ver"), host(r.RemoteAddr), send
	if p := q.Get("port"); p != "" && p != "80" {
		m.addr = net.JoinHostPort(m.addr, p)
	}
	addr := m.addr
	h.mu.Unlock()
	h.Engine.Touch()
	defer func() {
		h.mu.Lock()
		m.on--
		m.last = time.Now()
		if m.send == send {
			m.send = nil
		}
		h.mu.Unlock()
		h.Engine.Touch()
	}()
	c := h.Cfg.Get()
	name := q.Get("name")
	for _, x := range c.Home.Members {
		if x.ID == id && (x.Name != name && name != "" && len([]rune(name)) <= 30 || x.Addr != addr) { // przyda się, gdy panelu nie będzie w sieci
			_ = h.Cfg.Update(func(c *config.Config) error {
				for i := range c.Home.Members {
					if y := &c.Home.Members[i]; y.ID == id {
						y.Addr = addr
						if name != "" && len([]rune(name)) <= 30 {
							y.Name = name
						}
					}
				}
				return nil
			})
		}
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	enc := json.NewEncoder(w)
	rc := http.NewResponseController(w)
	out := func(x message) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(20 * time.Second)) // panel bez prądu nie zamyka połączenia
		if enc.Encode(x) != nil {
			return false
		}
		f.Flush()
		return true
	}
	dirty, stop := h.Engine.Subscribe()
	defer stop()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	if h.Modules != nil && !out(message{Modules: append(h.Modules(), "core")}) {
		return
	}
	seen, sent, said, last := map[string]int{}, map[string]bool{}, hello{}, time.Now()
	for first := true; ; first = false {
		now := h.hello()
		if now != said {
			if said = now; !out(message{Hello: &now}) {
				return
			}
			last = time.Now()
		}
		var gone []string
		for mod, list := range h.Engine.Changed(seen) {
			if h.Engine.Provider(mod) == nil {
				if sent[mod] || first {
					gone = append(gone, mod)
				}
				delete(sent, mod)
				continue
			}
			sent[mod] = true
			if !out(message{List: &moduleList{mod, h.Engine.Title(mod), list}}) {
				return
			}
			last = time.Now()
		}
		if gone != nil && !out(message{Gone: gone}) {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case x := <-send:
			if !out(x) || x.Do == "unlink" {
				return
			}
		case <-dirty:
			time.Sleep(50 * time.Millisecond) // łączy serie zmian w jedną
		case <-tick.C:
			if time.Since(last) > ping {
				if last = time.Now(); !out(message{}) {
					return
				}
			}
		}
	}
}

func (h *Home) hello() hello {
	c := h.Cfg.Get()
	return hello{c.Home.Name, lang.Get(), c.TimeZone}
}

// relay przekazuje przypomnienie pozostałym panelom; nil je zdejmuje.
func (h *Home) relay(a *core.Alert) {
	if h.Joined() {
		if a == nil {
			go func() { _ = h.post(command{Hush: true}) }()
		}
		return
	}
	h.tell(message{Alert: a, Hush: a == nil}, "")
}

// seen mówi pozostałym panelom, że klawisz tego urządzenia nie musi już migać.
func (h *Home) seen(entity string) {
	if h.Joined() {
		go func() { _ = h.post(command{Seen: entity}) }()
		return
	}
	h.tell(message{Seen: entity}, "")
}

func (h *Home) tell(x message, except string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, m := range h.members {
		if id != except && m.send != nil {
			select {
			case m.send <- x:
			default:
			}
		}
	}
}

// order wysyła polecenie jednemu panelowi.
func (h *Home) order(id string, x message) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if m := h.members[id]; m != nil && m.send != nil {
		select {
		case m.send <- x:
			m.err = ""
			return nil
		default:
		}
	}
	return errors.New(lang.T("tego panelu nie ma teraz w sieci"))
}

// CopyTo każe dołączonemu panelowi wziąć układ stąd.
func (h *Home) CopyTo(id, screen string) error { return h.order(id, message{Do: "copy", To: screen}) }

// Remove odłącza panel od tego domu.
func (h *Home) Remove(id string) error {
	_ = h.order(id, message{Do: "unlink"})
	h.mu.Lock()
	delete(h.members, id)
	h.mu.Unlock()
	return h.Cfg.Update(func(c *config.Config) error {
		c.Home.Members = slices.DeleteFunc(c.Home.Members, func(m config.Member) bool { return m.ID == id })
		return nil
	})
}

// job to aktualizacja wszystkich paneli po kolei.
type job struct {
	on       bool
	now, ver string
}

type JobInfo struct {
	Now string `json:"now"` // panel, który właśnie się aktualizuje
	Ver string `json:"ver"`
}

var updateTime = 12 * time.Minute // tyle czeka na powrót jednego panelu

// UpdateAll aktualizuje dołączone panele po kolei, a na końcu ten.
func (h *Home) UpdateAll(ctx context.Context, ver string) error {
	h.mu.Lock()
	if h.job.on {
		h.mu.Unlock()
		return errors.New(lang.T("aktualizacja już trwa"))
	}
	h.job = job{on: true, ver: ver}
	h.mu.Unlock()
	go func() {
		defer func() { h.mu.Lock(); h.job = job{}; h.mu.Unlock(); h.Engine.Touch() }()
		for _, m := range h.Info().Members {
			if !m.Online || !modules.Newer(ver, m.Ver) {
				continue
			}
			h.mu.Lock()
			h.job.now = m.ID
			h.mu.Unlock()
			h.Engine.Touch()
			if h.order(m.ID, message{Do: "update"}) != nil {
				continue
			}
			for end := time.Now().Add(updateTime); ; time.Sleep(time.Second) {
				h.mu.Lock()
				x := h.members[m.ID]
				done := x == nil || x.on > 0 && !modules.Newer(ver, x.ver) || x.err != ""
				if !done && time.Now().After(end) {
					x.err, done = lang.T("panel nie wrócił po aktualizacji"), true
				}
				h.mu.Unlock()
				if done || ctx.Err() != nil {
					break
				}
			}
		}
		if ctx.Err() != nil || !modules.Newer(ver, h.Version) {
			return
		}
		h.mu.Lock()
		h.job.now = h.Cfg.Get().Home.ID
		h.mu.Unlock()
		if err := h.Update(); err != nil {
			log.Printf(lang.T("aktualizacja: %v"), err)
		}
	}()
	return nil
}
