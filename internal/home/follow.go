package home

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/core"
	"github.com/matbar87/klikaros/internal/lang"
	"github.com/matbar87/klikaros/internal/modules"
	"github.com/matbar87/klikaros/internal/render"
)

// linkState to połączenie dołączonego panelu z głównym.
type linkState struct {
	on     bool
	err    string
	lists  map[string][]core.Entity
	titles map[string]string
	saved  map[string][]core.Entity
	proved string // adres, pod którym panel główny udowodnił, że to on
}

// Join dołącza ten panel do innego. secret to kod z ekranu tamtego panelu albo hasło do jego konfiguratora.
func (h *Home) Join(ctx context.Context, id, addr, secret string) error {
	c := h.Cfg.Get()
	if len(c.Home.Members) > 0 {
		return errors.New(lang.T("najpierw odłącz panele, które są dołączone do tego"))
	}
	for _, p := range h.Others() {
		if p.ID == id {
			addr = p.Addr
		}
	}
	if addr = strings.TrimSpace(addr); !local(addr) {
		return errors.New(lang.T("nie widzę tego panelu w sieci"))
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var out struct{ ID, Name, Token, Lang, TimeZone string }
	if err := h.call(ctx, addr, "", "POST", "/api/link/join", map[string]string{"secret": secret, "id": c.Home.ID, "name": c.Home.Name}, &out); err != nil {
		return err
	}
	if out.Token == "" || out.ID == "" {
		return errors.New(lang.T("tamten panel ma starszy system, najpierw go zaktualizuj"))
	}
	if err := h.Cfg.Update(func(c *config.Config) error {
		c.Home.Main = &config.Link{ID: out.ID, Name: out.Name, Addr: addr, Token: out.Token}
		if _, err := time.LoadLocation(out.TimeZone); err == nil && out.TimeZone != "" {
			c.TimeZone = out.TimeZone
		}
		return nil
	}); err != nil {
		return err
	}
	if h.Lang != nil && lang.OK(out.Lang) {
		_ = h.Lang(out.Lang)
	}
	return nil
}

// local przepuszcza tylko adresy z sieci domowej.
func local(addr string) bool {
	a, err := netip.ParseAddrPort(addr)
	ip := a.Addr()
	if err != nil {
		if ip, err = netip.ParseAddr(addr); err != nil {
			return false
		}
	}
	if ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLoopback() {
		return true
	}
	list, _ := net.InterfaceAddrs() // niektóre domowe sieci mają adresy spoza zakresów prywatnych
	return slices.ContainsFunc(list, func(a net.Addr) bool {
		n, err := netip.ParsePrefix(a.String())
		return err == nil && n.Bits() > 0 && n.Contains(ip)
	})
}

// Leave sprawia, że panel znowu działa samodzielnie.
func (h *Home) Leave() error {
	if !h.Joined() {
		return nil
	}
	_ = h.post(command{Leave: true}) // główny może być wyłączony
	return h.unlink()
}

func (h *Home) unlink() error {
	_ = os.Remove(h.File)
	return h.Cfg.Update(func(c *config.Config) error { c.Home.Main = nil; return nil })
}

func (h *Home) call(ctx context.Context, addr, token, method, path string, in, out any) error {
	var b io.Reader
	if in != nil {
		j, err := json.Marshal(in)
		if err != nil {
			return err
		}
		b = bytes.NewReader(j)
	}
	q, err := http.NewRequestWithContext(ctx, method, "http://"+addr+path, b)
	if err != nil {
		return err
	}
	q.Header.Set("X-Ajazz", "1")
	if token != "" {
		q.Header.Set("Authorization", "Bearer "+token)
	}
	r, err := h.Client.Do(q)
	if err != nil {
		return errors.New(lang.T("panel główny nie odpowiada"))
	}
	defer r.Body.Close()
	body, err := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	if err != nil {
		return errors.New(lang.T("panel główny nie odpowiada"))
	}
	if r.StatusCode != 200 {
		var e struct{ Error string }
		if json.Unmarshal(body, &e) != nil || e.Error == "" {
			return fmt.Errorf(lang.T("serwer odpowiedział kodem %d"), r.StatusCode)
		}
		return errors.New(e.Error)
	}
	if raw, ok := out.(*[]byte); ok {
		*raw = body
		return nil
	}
	if out == nil {
		return nil
	}
	if json.Unmarshal(body, out) != nil {
		return errors.New(lang.T("niezrozumiałe dane"))
	}
	return nil
}

// addr to sprawdzony adres panelu głównego: teraz widoczny w sieci albo ostatni znany. Ogłosić się jako panel główny może
// każdy w sieci, więc klucz dostępu idzie dopiero tam, gdzie znają jego skrót.
func (h *Home) addr(ctx context.Context, l *config.Link) (string, error) {
	h.mu.Lock()
	proved, list := h.link.proved, []string{l.Addr}
	if p, ok := h.panels[l.ID]; ok && time.Since(p.seen) < fresh && p.Addr != l.Addr {
		list = []string{p.Addr, l.Addr}
	}
	h.mu.Unlock()
	if proved != "" {
		return proved, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	type answer struct {
		addr string
		err  error
	}
	ch := make(chan answer, len(list))
	for _, a := range list {
		go func() {
			nonce := rand.Text()
			var out struct{ Proof string }
			err := h.call(ctx, a, "", "GET", "/api/link/prove?"+url.Values{"id": {h.me().ID}, "nonce": {nonce}}.Encode(), nil, &out)
			if err == nil && !hmac.Equal([]byte(out.Proof), []byte(proof(hash(l.Token), nonce, hostOf(a)))) {
				err = errors.New(lang.T("pod tym adresem jest inne urządzenie"))
			}
			ch <- answer{a, err}
		}()
	}
	var err error
	for range list {
		x := <-ch
		if x.err == nil {
			h.mu.Lock()
			h.link.proved = x.addr
			h.mu.Unlock()
			return x.addr, nil
		}
		err = x.err
	}
	return "", err
}

// proof to dowód, że ktoś zna skrót klucza. Zawiera adres, więc podstawione urządzenie nie może go wziąć od prawdziwego panelu.
func proof(key, nonce, ip string) string {
	m := hmac.New(sha256.New, []byte(key))
	m.Write([]byte("panel\n" + nonce + "\n" + ip))
	return hex.EncodeToString(m.Sum(nil))
}

// hostOf wyjmuje z adresu samo IP, zawsze w takim samym zapisie.
func hostOf(addr string) string {
	ip, err := netip.ParseAddr(host(addr))
	if err != nil {
		return addr
	}
	return ip.Unmap().WithZone("").String()
}

func (h *Home) ask(ctx context.Context, method, path string, in, out any) error {
	l := h.Cfg.Get().Home.Main
	if l == nil {
		return errors.New(lang.T("ten panel nie jest już dołączony"))
	}
	a, err := h.addr(ctx, l)
	if err != nil {
		return err
	}
	return h.call(ctx, a, l.Token, method, path, in, out)
}

func (h *Home) post(c command) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return h.ask(ctx, "POST", "/api/link/do", c, nil)
}

// remote to moduł, który działa na panelu głównym.
type remote struct {
	h      *Home
	module string
}

func (r remote) Action(ctx context.Context, id, action, value string) error {
	return r.h.ask(ctx, "POST", "/api/link/do", command{Module: r.module, ID: id, Action: action, Value: value}, nil)
}

func (r remote) Level(ctx context.Context, id, level string, value float64) error {
	return r.h.ask(ctx, "POST", "/api/link/do", command{Module: r.module, ID: id, Level: level, To: &value}, nil)
}

// Cover pobiera okładkę z panelu głównego.
func (h *Home) Cover(ctx context.Context, module, addr string) ([]byte, error) {
	var b []byte
	err := h.ask(ctx, "GET", "/api/link/picture?"+url.Values{"module": {module}, "url": {addr}}.Encode(), nil, &b)
	return b, err
}

// follow trzyma połączenie z panelem głównym aż do zakończenia ctx.
func (h *Home) follow(ctx context.Context) {
	if b, err := os.ReadFile(h.File); err == nil {
		var l []moduleList
		if json.Unmarshal(b, &l) == nil {
			for i := range l {
				h.take(&l[i])
			}
		}
	}
	said, pause := "", time.Second
	for ctx.Err() == nil {
		start := time.Now()
		err := h.listen(ctx)
		if ctx.Err() != nil {
			return
		}
		h.mu.Lock()
		h.link.on, h.link.err = false, err.Error()
		h.mu.Unlock()
		if err.Error() != said {
			said = err.Error()
			log.Printf(lang.T("dom: %v"), err)
		}
		if time.Since(start) > time.Minute {
			pause = time.Second
			said = ""
		}
		select { // krótka przerwa, np. po ponownym uruchomieniu programu, nie powinna nic zmieniać na klawiszach
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
		if pause = min(pause*2, 20*time.Second); pause > 2*time.Second {
			h.offline()
		}
	}
}

// offline pokazuje, że z urządzeniami panelu głównego nie ma teraz połączenia.
func (h *Home) offline() {
	h.mu.Lock()
	lists := h.link.lists
	h.mu.Unlock()
	for m, l := range lists {
		h.Engine.SetEntities(m, gone(l))
	}
	h.Engine.Touch()
}

func gone(l []core.Entity) []core.Entity {
	out := slices.Clone(l)
	for i := range out {
		if k := out[i].Kind; k != "button" && k != "scene" {
			out[i].Big, out[i].Color = "", ""
		}
		out[i].State, out[i].Status, out[i].Card, out[i].Media = "offline", lang.T("Panel główny nie odpowiada"), nil, ""
	}
	return out
}

func (h *Home) listen(ctx context.Context) error {
	l := h.Cfg.Get().Home.Main
	if l == nil {
		return errors.New(lang.T("ten panel nie jest już dołączony"))
	}
	h.mu.Lock()
	h.link.proved = "" // po przerwie pod tym adresem może być już coś innego
	h.mu.Unlock()
	addr, err := h.addr(ctx, l)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	silence := time.AfterFunc(3*ping, cancel)
	defer silence.Stop()
	me := h.me()
	q, err := http.NewRequestWithContext(ctx, "GET", "http://"+addr+"/api/link/stream?"+url.Values{"ver": {h.Version}, "name": {me.Name}, "port": {h.port()}}.Encode(), nil)
	if err != nil {
		return err
	}
	q.Header.Set("Authorization", "Bearer "+l.Token)
	r, err := h.Client.Do(q)
	if err != nil {
		return errors.New(lang.T("panel główny nie odpowiada"))
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		var e struct{ Error string }
		_ = json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&e)
		return errors.New(cmp.Or(e.Error, fmt.Sprintf(lang.T("serwer odpowiedział kodem %d"), r.StatusCode)))
	}
	if addr != l.Addr {
		_ = h.Cfg.Update(func(c *config.Config) error {
			if c.Home.Main != nil {
				c.Home.Main.Addr = addr
			}
			return nil
		})
	}
	h.mu.Lock()
	h.link.on, h.link.err = true, ""
	h.mu.Unlock()
	log.Printf(lang.T("dom: połączony z panelem głównym (%s)"), addr)
	in := json.NewDecoder(bufio.NewReader(r.Body))
	for {
		var x message
		if err := in.Decode(&x); err != nil {
			return errors.New(lang.T("przerwane połączenie z panelem głównym"))
		}
		silence.Reset(3 * ping)
		if err := h.receive(x); err != nil {
			return err
		}
	}
}

func (h *Home) port() string { return strconv.Itoa(h.MDNS.Port()) }

func (h *Home) receive(x message) error {
	switch {
	case x.Hello != nil:
		c := h.Cfg.Get()
		if l := c.Home.Main; l != nil && l.Name != x.Hello.Name || x.Hello.TimeZone != c.TimeZone {
			_ = h.Cfg.Update(func(c *config.Config) error {
				if c.Home.Main != nil {
					c.Home.Main.Name = x.Hello.Name
				}
				if _, err := time.LoadLocation(x.Hello.TimeZone); err == nil && x.Hello.TimeZone != "" {
					c.TimeZone = x.Hello.TimeZone
				}
				return nil
			})
			h.Engine.Reload()
		}
		if h.Lang != nil && lang.OK(x.Hello.Lang) && x.Hello.Lang != lang.Get() {
			if err := h.Lang(x.Hello.Lang); err != nil {
				log.Print(err)
			}
		}
	case x.List != nil:
		if x.List.Module == "core" || x.List.Module == "" {
			break
		}
		h.take(x.List)
		h.Engine.SetEntities(x.List.Module, x.List.Entities)
		h.save()
	case x.Gone != nil:
		for _, m := range x.Gone {
			h.mu.Lock()
			delete(h.link.lists, m)
			h.mu.Unlock()
			h.Engine.SetProvider(m, nil)
		}
		h.save()
	case x.Modules != nil: // moduł usunięty, gdy nie było połączenia, został na liście
		gone := []string{}
		h.mu.Lock()
		for m := range h.link.lists {
			if !slices.Contains(x.Modules, m) {
				gone = append(gone, m)
			}
		}
		h.mu.Unlock()
		return h.receive(message{Gone: gone})
	case x.Alert != nil:
		h.Engine.Alert(*x.Alert)
	case x.Seen != "":
		h.Engine.Calm(x.Seen)
	case x.Hush:
		h.Engine.Hush()
	case x.Do == "unlink":
		log.Print(lang.T("dom: panel główny odłączył ten panel"))
		if err := h.unlink(); err != nil {
			log.Print(err)
		}
		go func() {
			for h.Trial != nil && h.Trial() {
				time.Sleep(time.Second)
			}
			h.Restart()
		}()
	case x.Do == "update":
		go func() {
			if err := h.Update(); err != nil {
				s := err.Error()
				_ = h.post(command{Error: &s})
			}
		}()
	case x.Do == "copy":
		go func() {
			if err := h.CopyFrom(context.Background(), "", x.To); err != nil {
				log.Printf(lang.T("kopiowanie układu: %v"), err)
			}
		}()
	}
	return nil
}

// take zapamiętuje urządzenia modułu z panelu głównego i rejestruje ten moduł.
func (h *Home) take(l *moduleList) {
	h.mu.Lock()
	_, known := h.link.lists[l.Module]
	h.link.lists[l.Module], h.link.titles[l.Module] = l.Entities, l.Title
	h.mu.Unlock()
	if !known {
		h.Engine.SetProvider(l.Module, remote{h, l.Module})
		h.Engine.SetEntities(l.Module, gone(l.Entities))
	}
}

// save zapisuje listę urządzeń, żeby po włączeniu prądu klawisze miały nazwy i ikony, zanim odezwie się panel główny.
func (h *Home) save() {
	h.mu.Lock()
	defer h.mu.Unlock()
	same := len(h.link.saved) == len(h.link.lists)
	now := map[string][]core.Entity{}
	for m, x := range h.link.lists {
		now[m] = modules.Remember(x)
		was, ok := h.link.saved[m]
		same = same && ok && modules.Alike(now[m], was)
	}
	if same {
		return
	}
	h.link.saved = now
	var l []moduleList
	for m, x := range now {
		l = append(l, moduleList{Module: m, Title: h.link.titles[m], Entities: x})
	}
	b, err := json.Marshal(l)
	if err == nil {
		err = config.WriteFile(h.File, b)
	}
	if err != nil {
		log.Print(err)
	}
}

var iconName = regexp.MustCompile(`"u:[0-9a-f]{12}"`)

// icons wymienia własne ikony użyte w układzie.
func icons(l config.Layout) []string {
	b, _ := json.Marshal(l)
	out := iconName.FindAllString(string(b), -1)
	for i := range out {
		out[i] = strings.Trim(out[i], `"`)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// Share to ekran panelu głównego, z którego można skopiować układ.
type Share struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (h *Home) layouts(ctx context.Context) ([]share, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var l []share
	err := h.ask(ctx, "GET", "/api/link/layouts", nil, &l)
	return l, err
}

// Shares wymienia ekrany panelu głównego.
func (h *Home) Shares(ctx context.Context) ([]Share, error) {
	l, err := h.layouts(ctx)
	out := []Share{}
	for _, s := range l {
		out = append(out, Share{s.ID, s.Name})
	}
	return out, err
}

// CopyFrom bierze układ z ekranu panelu głównego razem z własnymi ikonami; pusty from to pierwszy ekran.
func (h *Home) CopyFrom(ctx context.Context, from, to string) error {
	l, err := h.layouts(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(l, func(s share) bool { return s.ID == from })
	if i < 0 && from == "" && len(l) > 0 {
		i = 0
	}
	if i < 0 {
		return errors.New(lang.T("nie ma takiego ekranu"))
	}
	have := render.Custom.List()
	for _, n := range icons(l[i].Layout) {
		if slices.Contains(have, n) {
			continue
		}
		var b []byte
		c, cancel := context.WithTimeout(ctx, 20*time.Second)
		err := h.ask(c, "GET", "/api/link/icon/"+url.PathEscape(n), nil, &b)
		cancel()
		if err == nil {
			err = render.Custom.Restore(n, b)
		}
		if err != nil {
			log.Printf(lang.T("ikona %s: %v"), n, err)
		}
	}
	return h.Copy(l[i].Shape, l[i].Layout, to)
}
