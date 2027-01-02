package web

import (
	"archive/tar"
	"bytes"
	"cmp"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/matbar87/klikaros/internal/home"
	"github.com/matbar87/klikaros/internal/lang"
	"github.com/matbar87/klikaros/internal/render"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/core"
	"github.com/matbar87/klikaros/internal/mdns"
	"github.com/matbar87/klikaros/internal/modules"
	"github.com/matbar87/klikaros/internal/panel"
	"github.com/matbar87/klikaros/internal/screens"
	"github.com/matbar87/klikaros/internal/update"
	builtin "github.com/matbar87/klikaros/modules"
)

type rig struct {
	t       *testing.T
	s       *Server
	url     string
	dir     string
	gh      map[string][]byte // pliki udawanego GitHuba
	mu      sync.Mutex
	code    string
	reboots chan string
	key     ed25519.PrivateKey
}

func newRig(t *testing.T, addr string) *rig {
	r := &rig{t: t, dir: t.TempDir(), gh: map[string][]byte{}, reboots: make(chan string, 4)}
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		r.mu.Lock()
		b, ok := r.gh[q.URL.Path]
		r.mu.Unlock()
		if !ok {
			http.NotFound(w, q)
			return
		}
		_, _ = w.Write(b)
	}))
	t.Cleanup(gh.Close)
	client := &http.Client{Transport: &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		DialContext: func(ctx context.Context, n, a string) (net.Conn, error) {
			if strings.HasSuffix(a, ":443") {
				a = "127.0.0.1:9443"
			}
			return (&net.Dialer{}).DialContext(ctx, n, a)
		},
	}}
	cfg, err := config.Open(r.dir)
	if err != nil {
		t.Fatal(err)
	}
	render.Custom.Load(filepath.Join(r.dir, "ikony"))
	pub, priv, _ := ed25519.GenerateKey(nil)
	r.key = priv
	bootDir := filepath.Join(r.dir, "boot")
	for _, d := range []string{"a", "b"} {
		_ = os.MkdirAll(filepath.Join(bootDir, d), 0o755)
	}
	write := func(p, s string) { _ = os.WriteFile(filepath.Join(bootDir, p), []byte(s), 0o644) }
	write("config.txt", "[all]\nos_prefix=a/\narm_64bit=0\n")
	write("cmdline", "console=tty1 ajazz.slot=a\n")
	boot := update.NewBoot(bootDir)
	boot.Cmdline = filepath.Join(bootDir, "cmdline")
	boot.Remount = func(bool) error { return nil }
	boot.Reboot = func(a string) error { r.reboots <- a; return nil }

	ctx, cancel := context.WithCancel(context.Background())
	e := core.New(cfg)
	go e.Run(ctx)
	boards := modules.NewBoards(18081)
	deaf, off := context.WithCancel(ctx) // testy nie mają widzieć siebie nawzajem ani prawdziwych paneli
	if os.Getenv("UI_MDNS") == "" {
		off()
	}
	t.Cleanup(off)
	dns := mdns.New(deaf, 80)
	h := &home.Home{Cfg: cfg, Engine: e, MDNS: dns, Client: client, Version: "1.0.0", File: r.dir + "/dom.json"}
	h.Init()
	go h.Run(ctx)
	m := &modules.Manager{Cfg: cfg, Engine: e, Dir: r.dir + "/moduly", Host: &modules.Host{Client: client, MDNS: dns, Boards: boards}}
	pkgs, err := modules.LoadDir(builtin.FS)
	if err != nil {
		t.Fatal(err)
	}
	m.Init(pkgs)
	r.s = &Server{Version: "1.0.0", Home: h, Screens: screens.New(cfg, e), Cfg: cfg, Engine: e, Modules: m, Boards: boards, Boot: boot,
		Client: &update.Client{HTTP: http.DefaultClient, API: gh.URL, Web: gh.URL, Key: pub},
		Backup: &Backup{Cfg: cfg, Modules: m, Logo: r.dir + "/logo.png"}, Log: func() string { return "dziennik" }, Console: func(string) {}, Prepare: func() {}, Restart: func() { r.reboots <- "restart" },
		Takeover: func(who string, l *core.Looks) {
			r.mu.Lock()
			defer r.mu.Unlock()
			if who == "kod" {
				r.code = ""
				for i := range 6 {
					if l != nil {
						r.code += l[i].Big
					}
				}
			}
			e.Takeover(l)
		}}
	h.Picture, h.Check, h.Update, h.Lang, h.Copy, h.Restart = m.Picture, r.s.Secret, r.s.UpdateNow, r.s.SetLang, r.s.Accept, r.s.RestartWhenFree
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	r.s.Screens.File = r.s.Backup.Logo

	hs := &http.Server{Handler: r.s.Handler()}
	go hs.Serve(ln)
	r.url = "http://" + ln.Addr().String()
	t.Cleanup(func() { hs.Close(); m.StopAll(); cancel() })
	return r
}

func (r *rig) shown() string { r.mu.Lock(); defer r.mu.Unlock(); return r.code }

func (r *rig) call(c *http.Client, method, path string, in any, want int) map[string]any {
	r.t.Helper()
	b, _ := json.Marshal(in)
	q, _ := http.NewRequest(method, r.url+path, bytes.NewReader(b))
	q.Header.Set("X-Ajazz", "1")
	resp, err := c.Do(q)
	if err != nil {
		r.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != want {
		r.t.Fatalf("%s %s: %d %s, oczekiwano %d", method, path, resp.StatusCode, raw, want)
	}
	var v map[string]any
	_ = json.Unmarshal(raw, &v)
	return v
}

func browser() *http.Client { j, _ := cookiejar.New(nil); return &http.Client{Jar: j} }

func (r *rig) enter() *http.Client {
	c := browser()
	r.call(c, "POST", "/api/code", nil, 200)
	r.call(c, "POST", "/api/password", map[string]string{"code": r.shown(), "password": "długiehasło", "timeZone": "Europe/London"}, 200)
	return c
}

func (r *rig) sign(kind, path string, b []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.gh[path] = b
	r.gh[path+".sig"] = []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(r.key, update.Message(kind, b))))
}

func sum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

func TestAccess(t *testing.T) {
	r := newRig(t, "127.0.0.1:0")
	c := browser()
	for _, p := range []string{"/api/state", "/api/config", "/api/modules", "/api/backup", "/api/log", "/api/stats", "/api/key.png", "/api/events", "/api/system"} {
		r.call(c, "GET", p, nil, 401)
	}
	r.call(c, "POST", "/api/do", map[string]string{"entity": "core:panel", "do": "sleep"}, 401)
	r.call(c, "POST", "/api/wifi", nil, 400)
	r.call(c, "POST", "/api/password", map[string]string{"code": "12345678", "password": "krótkie"}, 400)
	r.call(c, "POST", "/api/password", map[string]string{"code": "", "password": "długiehasło"}, 400)
	r.call(c, "POST", "/api/login", map[string]string{"password": ""}, 400)
	r.s.CardPass, r.s.started = "87654321", time.Now() // zaraz po starcie panel mógł się jeszcze nie zgłosić
	open := map[string]string{"code": "12345678", "password": "krótkie"}
	if v := r.call(c, "POST", "/api/password", open, 400); strings.Contains(v["error"].(string), "8 znaków") {
		t.Error("jawne hasło działa tuż po starcie")
	}
	r.s.started = time.Now().Add(-time.Minute)
	if v := r.call(c, "POST", "/api/password", open, 400); !strings.Contains(v["error"].(string), "8 znaków") {
		t.Error("jawne hasło nie działa bez panelu", v)
	}
	r.s.CardPass = ""
	r.call(c, "POST", "/api/code", nil, 200)
	code := r.shown()
	if len(code) != 6 {
		t.Fatalf("kod %q", code)
	}
	r.call(c, "POST", "/api/password", map[string]string{"code": code, "password": "krótkie"}, 400)
	r.call(c, "POST", "/api/password", map[string]string{"code": code, "password": "długiehasło", "timeZone": "Europe/London"}, 200)
	r.call(c, "GET", "/api/state", nil, 200)
	if r.shown() != "" || r.s.Cfg.Get().TimeZone != "Europe/London" {
		t.Fatal("kod nie zniknął albo strefa się nie zapisała")
	}
	r.call(browser(), "POST", "/api/password", map[string]string{"code": code, "password": "innehasło1"}, 400)
	r.s.CardPass = "87654321"                                                                                        // nie ma panelu, więc zamiast kodu działa hasło z karty
	r.call(browser(), "POST", "/api/password", map[string]string{"code": "12345678", "password": "innehasło1"}, 400) // jawne tylko na początku
	r.call(browser(), "POST", "/api/password", map[string]string{"code": "87654321", "password": "długiehasło"}, 200)
	r.call(c, "POST", "/api/login", map[string]string{"password": "długiehasło"}, 200)

	other := browser()
	r.call(other, "POST", "/api/login", map[string]string{"password": "długiehasło"}, 200)
	r.call(c, "POST", "/api/newpassword", map[string]string{"old": "długiehasło", "new": "nowehasło1"}, 200)
	r.call(other, "GET", "/api/state", nil, 401) // zmiana hasła wylogowuje

	bad := browser()
	for range 5 {
		r.call(bad, "POST", "/api/login", map[string]string{"password": "złe"}, 400)
	}
	if v := r.call(bad, "POST", "/api/login", map[string]string{"password": "nowehasło1"}, 400); !strings.Contains(v["error"].(string), "za dużo prób") {
		t.Fatal(v)
	}
}

func TestForeignPages(t *testing.T) {
	r := newRig(t, "127.0.0.1:0")
	do := func(method, host, header string) int {
		q, _ := http.NewRequest(method, r.url+"/api/session", nil)
		q.Host = host
		if header != "" {
			q.Header.Set("X-Ajazz", header)
		}
		resp, err := http.DefaultClient.Do(q)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	for host, want := range map[string]int{"ajazz.local": 200, "ajazz": 200, "192.168.1.20": 200, "192.168.1.20:80": 200, "[fe80::1]:80": 200, "evil.example": 421, "ajazz.local.evil.example": 421} {
		if got := do("GET", host, ""); got != want {
			t.Errorf("%s: %d", host, got)
		}
	}
	if got := do("POST", "ajazz.local", ""); got != 403 {
		t.Errorf("POST bez nagłówka: %d", got)
	}
}

// Zmiana języka tłumaczy to, co system nazwał sam, a zostawia nazwy użytkownika.
func TestLanguage(t *testing.T) {
	r := newRig(t, "127.0.0.1:0")
	c := r.enter()
	l := r.s.Cfg.Get().Layout
	l.Pages = append(l.Pages, config.Page{ID: "moja", Name: "Ogród"})
	l.Pages[0].Keys[0] = &config.Key{Entity: "core:date", Name: "Data"}
	r.call(c, "PUT", "/api/layout", l, 200)
	defer lang.Set(lang.PL)
	look := func(want ...string) {
		t.Helper()
		cf := r.call(c, "GET", "/api/config", nil, 200)
		got := []string{cf["lang"].(string)}
		for _, p := range cf["layout"].(map[string]any)["pages"].([]any) {
			got = append(got, p.(map[string]any)["name"].(string))
		}
		for _, x := range r.s.Engine.Entities() {
			if x.ID == "core:date" {
				got = append(got, x.Name)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%q zamiast %q", got, want)
		}
	}
	look("pl", "Dom", "Ogród", "Data")
	r.call(c, "PUT", "/api/lang", map[string]any{"lang": "en"}, 200)
	look("en", "Home", "Ogród", "Date")
	if e := r.call(c, "PUT", "/api/layout", config.Layout{}, 400); !strings.Contains(fmt.Sprint(e), "page") {
		t.Errorf("błąd nie po angielsku: %v", e)
	}
	r.call(c, "PUT", "/api/lang", map[string]any{"lang": "de"}, 400)
	r.call(c, "PUT", "/api/lang", map[string]any{"lang": "pl"}, 200)
	look("pl", "Dom", "Ogród", "Data")
	r.call(browser(), "PUT", "/api/lang", map[string]any{"lang": "en"}, 401)
}

func TestLayoutAndBackup(t *testing.T) {
	r := newRig(t, "127.0.0.1:0")
	c := r.enter()
	l := r.s.Cfg.Get().Layout
	l.Pages = append(l.Pages, config.Page{ID: "druga", Name: "Druga"})
	r.call(c, "PUT", "/api/layout", l, 200)
	r.call(c, "PUT", "/api/layout", config.Layout{}, 400)
	r.call(c, "POST", "/api/input", map[string]any{"kind": "round", "index": 2}, 200)
	if v := r.call(c, "GET", "/api/state", nil, 200)["view"].(map[string]any); v["page"] != "Druga" && v["page"] != "druga" {
		t.Fatalf("wirtualny przycisk nie zmienił strony: %v", v)
	}
	r.call(c, "POST", "/api/input", map[string]any{"kind": "knob", "index": 5}, 400)
	r.call(c, "PUT", "/api/panel", map[string]any{"brightness": 200}, 400)
	r.call(c, "PUT", "/api/panel", map[string]any{"brightness": 50, "sleepMin": 5, "imageSize": 64, "rotate": 90}, 200)
	// Zmiana jednego pola nie cofa jasności ustawionej w międzyczasie pokrętłem, a jasność z przeglądarki wygrywa z czekającym zapisem.
	r.call(c, "POST", "/api/do", map[string]string{"entity": "core:panel", "do": "level:brightness", "value": "20"}, 200)
	r.call(c, "PUT", "/api/panel", map[string]any{"theme": "neon"}, 200)
	bright := func() any { return r.call(c, "GET", "/api/state", nil, 200)["entities"] }
	level := func() float64 {
		for _, x := range bright().([]any) {
			if x := x.(map[string]any); x["id"] == "core:panel" {
				return x["levels"].([]any)[0].(map[string]any)["value"].(float64)
			}
		}
		return -1
	}
	if level() != 20 {
		t.Errorf("motyw cofnął jasność: %v", level())
	}
	r.call(c, "PUT", "/api/panel", map[string]any{"brightness": 60, "theme": "", "rotate": nil}, 200)
	if p := r.s.Cfg.Get().Panel; level() != 60 || p.Brightness != 60 || p.Theme != "" || p.Rotate != nil || p.SleepMin != 5 || p.ImageSize != 64 {
		t.Errorf("panel: %v %+v", level(), p)
	}
	r.call(c, "POST", "/api/modules/tuya", map[string]any{"secret": "tajny"}, 200)
	for _, p := range []string{"/api/modules", "/api/config", "/api/state"} {
		resp, _ := c.Get(r.url + p)
		b, _ := io.ReadAll(resp.Body)
		if bytes.Contains(b, []byte("tajny")) || bytes.Contains(b, []byte("60000$")) {
			t.Errorf("%s zdradza sekret", p)
		}
	}
	resp, _ := c.Get(r.url + "/api/key.png?size=64&key=" + `%7B%22entity%22%3A%22core%3Aclock%22%7D`)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/png" {
		t.Fatal(resp.Status)
	}
	resp, _ = c.Get(r.url + "/api/backup")
	raw, _ := io.ReadAll(resp.Body)
	if bytes.Contains(raw, []byte("60000$")) {
		t.Fatal("kopia zawiera skrót hasła")
	}
	saved := func() any { return r.s.Cfg.Get().Modules["calendar"].Settings["url1"] }
	r.call(c, "POST", "/api/modules/calendar", map[string]any{"url1": "https://a.pl/tajny.ics"}, 200)
	r.call(c, "POST", "/api/modules/calendar", map[string]any{"url1": ""}, 200)
	if saved() != "https://a.pl/tajny.ics" {
		t.Error("puste pole usunęło hasło")
	}
	r.call(c, "POST", "/api/modules/calendar", map[string]any{"url1": nil}, 200)
	if saved() != nil {
		t.Error("hasła nie da się usunąć")
	}
	hash := r.s.password()
	_ = r.s.Cfg.Update(func(c *config.Config) error { c.Pages = c.Pages[:1]; return nil })
	r.call(c, "POST", "/api/restore", map[string]int{"x": 1}, 400)
	r.call(c, "POST", "/api/restore", json.RawMessage(raw), 200)
	if g := r.s.Cfg.Get(); len(g.Pages) != 2 || g.Password != hash || g.Panel.ImageSize != 64 {
		t.Fatalf("%+v", g)
	}
	if a := <-r.reboots; a != "restart" {
		t.Fatal(a)
	}
	// Kopia sprzed wersji 2.0 nie ma języka, bo był tylko polski.
	old := strings.Replace(string(raw), `"lang": "pl"`, `"dawne": 1`, 1)
	if old == string(raw) {
		t.Fatal("brak języka w kopii")
	}
	_ = r.s.Cfg.Update(func(c *config.Config) error { c.Lang = lang.EN; return nil })
	r.call(c, "POST", "/api/restore", json.RawMessage(old), 200)
	<-r.reboots
	if g := r.s.Cfg.Get().Lang; g != lang.PL {
		t.Errorf("język ze starej kopii: %q", g)
	}
	evil := strings.Replace(string(raw), `"data": {`, `"data": {"../../x": {},`, 1)
	r.call(c, "POST", "/api/restore", json.RawMessage(evil), 400)
}

const storePath = "/" + update.Repo + "/releases/download/sklep/"

func TestIconsNamesThemes(t *testing.T) {
	r := newRig(t, "127.0.0.1:0")
	c := r.enter()
	im := image.NewNRGBA(image.Rect(0, 0, 40, 20))
	for i := range im.Pix {
		im.Pix[i] = byte(i * 7)
	}
	var b bytes.Buffer
	_ = png.Encode(&b, im)
	post := func(body []byte, want int) map[string]any {
		t.Helper()
		q, _ := http.NewRequest("POST", r.url+"/api/icons", bytes.NewReader(body))
		q.Header.Set("X-Ajazz", "1")
		resp, err := c.Do(q)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var j map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&j)
		if resp.StatusCode != want {
			t.Fatalf("ikona: %d %v", resp.StatusCode, j)
		}
		return j
	}
	name := post(b.Bytes(), 200)["name"].(string)
	if post(b.Bytes(), 200)["name"] != name { // ta sama ikona nie powiela się
		t.Error("ta sama ikona dostała inną nazwę")
	}
	post([]byte("nie obraz"), 400)
	post(b.Bytes()[:60], 400)
	r.call(c, "PUT", "/api/panel", map[string]any{"brightness": 50, "theme": "neon"}, 200)
	r.call(c, "PUT", "/api/panel", map[string]any{"brightness": 50, "theme": "nieznany"}, 400)
	r.call(c, "PUT", "/api/name", map[string]any{"entity": "core:clock", "name": " Która godzina "}, 200)
	r.call(c, "PUT", "/api/name", map[string]any{"entity": "core:clock", "name": strings.Repeat("ż", 61)}, 400)
	named := func() string {
		for _, e := range r.call(c, "GET", "/api/state", nil, 200)["entities"].([]any) {
			if x := e.(map[string]any); x["id"] == "core:clock" {
				return x["name"].(string)
			}
		}
		return ""
	}
	if n := named(); n != "Która godzina" {
		t.Errorf("nazwa: %q", n)
	}
	bk := Backup{Cfg: r.s.Cfg, Modules: r.s.Modules}
	raw, err := bk.Export()
	if err != nil {
		t.Fatal(err)
	}
	r.call(c, "DELETE", "/api/icons/"+url.PathEscape(name), nil, 200)
	for i := range 100 { // pełny zestaw innych ikon nie może przeszkodzić kopii i znika po jej wczytaniu
		im := image.NewRGBA(image.Rect(0, 0, 8, 8))
		im.Set(i%8, i/8%8, color.RGBA{uint8(i), 200, 0, 255})
		var one bytes.Buffer
		_ = png.Encode(&one, im)
		if _, err := render.Custom.Add(one.Bytes()); err != nil {
			t.Fatal(i, err)
		}
	}
	if stopped, err := bk.Import(raw); err != nil || !stopped {
		t.Fatal(stopped, err)
	}
	// Gdy karta odmawia zapisu, moduły działają dalej na starych ustawieniach.
	dir := filepath.Join(bk.Modules.Dir, "zepsuty")
	_ = os.MkdirAll(bk.Modules.Dir, 0o700)
	if err := os.WriteFile(dir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	bad := strings.Replace(string(raw), `"data": {`, `"data": {"zepsuty": {},`, 1)
	if stopped, err := bk.Import([]byte(bad)); err == nil || stopped {
		t.Errorf("nieudana kopia: %v %v", stopped, err)
	}
	if left, _ := filepath.Glob(filepath.Join(bk.Modules.Dir, "*", "*.nowy")); len(left) > 0 {
		t.Errorf("zostały pliki tymczasowe: %v", left)
	}
	os.Remove(dir)
	if l := render.Custom.List(); !slices.Equal(l, []string{name}) || r.s.Cfg.Get().Names["core:clock"] != "Która godzina" {
		t.Errorf("kopia nie przywróciła ikony %q lub nazwy: %v %v", name, l, r.s.Cfg.Get().Names)
	}
	r.call(c, "PUT", "/api/name", map[string]any{"entity": "core:clock", "name": ""}, 200)
	if n := named(); n == "Która godzina" || n == "" {
		t.Errorf("nazwa nie wróciła: %q", n)
	}
}

func (r *rig) publish(version string) update.Item {
	p := modules.Package{Manifest: modules.Manifest{ID: "minutnik", Name: "Minutnik", Version: version, API: modules.APIVersion, Icon: "clock", Description: "Odlicza czas"}, Code: "module.exports = { start() {} }"}
	b, _ := json.Marshal(p)
	it := update.Item{Manifest: p.Manifest, File: "minutnik-" + version + ".json", Size: int64(len(b)), SHA256: sum(b)}
	r.mu.Lock()
	r.gh[storePath+it.File] = b
	r.mu.Unlock()
	k, _ := json.Marshal(map[string]any{"modules": []update.Item{it}})
	r.sign(update.KindStore, storePath+"katalog.json", k)
	return it
}

func TestStore(t *testing.T) {
	r := newRig(t, "127.0.0.1:0")
	c := r.enter()
	if v := r.call(c, "GET", "/api/store", nil, 400); !strings.Contains(v["error"].(string), "prywatne") {
		t.Fatal(v)
	}
	it := r.publish("1.0.0")
	r.call(c, "GET", "/api/store", nil, 200)
	r.call(c, "POST", "/api/store/minutnik", nil, 200)
	if v := r.s.Modules.Versions()["minutnik"]; v != "1.0.0" {
		t.Fatal(v)
	}
	r.publish("1.1.0")
	r.call(c, "POST", "/api/store/minutnik", nil, 200)
	if v := r.s.Modules.Versions()["minutnik"]; v != "1.1.0" {
		t.Fatalf("nie zaktualizowano: %s", v)
	}
	// Podmieniony plik i podmieniony katalog.
	r.publish("1.2.0")
	r.mu.Lock()
	r.gh[storePath+"minutnik-1.2.0.json"] = r.gh[storePath+it.File]
	r.mu.Unlock()
	r.call(c, "POST", "/api/store/minutnik", nil, 400)
	r.mu.Lock()
	r.gh[storePath+"katalog.json"] = append(r.gh[storePath+"katalog.json"], ' ')
	r.mu.Unlock()
	if v := r.call(c, "GET", "/api/store", nil, 400); !strings.Contains(v["error"].(string), "podpis") {
		t.Fatal(v)
	}
	r.call(c, "DELETE", "/api/modules/minutnik", nil, 200)
	r.call(c, "DELETE", "/api/modules/tuya", nil, 200) // moduł z obrazu systemu wraca do stanu fabrycznego
	if v := r.s.Modules.Versions(); v["minutnik"] != "" || v["tuya"] == "" {
		t.Fatal(v)
	}
}

func pack(files map[string]string) []byte {
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	for _, n := range []string{"kernel.img", "kernel7.img", "initramfs", "cmdline.txt", "version.txt", "bcm2708-rpi-zero-w.dtb", "bcm2710-rpi-zero-2-w.dtb", "zly"} {
		if s, ok := files[n]; ok {
			_ = w.WriteHeader(&tar.Header{Name: n, Mode: 0o644, Size: int64(len(s))})
			_, _ = io.WriteString(w, s)
		}
	}
	w.Close()
	return b.Bytes()
}

func (r *rig) release(version string, files map[string]string, spoil func([]byte) []byte) {
	b := pack(files)
	d, _ := json.Marshal(map[string]any{"version": version, "file": "system.tar", "size": len(b), "sha256": sum(b), "changes": version + "\n- Nowa\n\n1.0.1\n- Poprawka\n\n1.0.0\n- Dawna\n"})
	base := "/" + update.Repo + "/releases/download/v" + version + "/"
	r.sign(update.KindSystem, base+"system.json", d)
	if spoil != nil {
		b = spoil(b)
	}
	r.mu.Lock()
	r.gh[base+"system.tar"] = b
	r.gh["/repos/"+update.Repo+"/releases/latest"], _ = json.Marshal(map[string]string{"tag_name": "v" + version, "body": "Zmiany"})
	r.mu.Unlock()
}

func TestSystemUpdate(t *testing.T) {
	r := newRig(t, "127.0.0.1:0")
	c := r.enter()
	good := func(v string) map[string]string {
		return map[string]string{"kernel.img": strings.Repeat("k", 1<<20), "kernel7.img": "k7", "initramfs": "i", "cmdline.txt": "console=tty1\n", "version.txt": v + "\n", "bcm2708-rpi-zero-w.dtb": "d", "bcm2710-rpi-zero-2-w.dtb": "d"}
	}
	boot := r.s.Boot
	install := func() error {
		t.Helper()
		rel, err := r.s.Client.Latest(t.Context())
		if err != nil {
			return err
		}
		return boot.Install(t.Context(), r.s.Client, rel, func(int64, int64) {})
	}
	clean := func(what string) {
		t.Helper()
		left, _ := filepath.Glob(filepath.Join(boot.Dir, "nowa"))
		if _, err := os.Stat(filepath.Join(boot.Dir, "b")); !errors.Is(err, os.ErrNotExist) || boot.Default() != "a" || len(left) > 0 {
			t.Errorf("%s: zostały resztki", what)
		}
		if err := boot.Try(); err == nil {
			t.Errorf("%s: można uruchomić pustą kopię", what)
		}
	}
	if v := r.call(c, "POST", "/api/update/check", nil, 200); !strings.Contains(v["error"].(string), "prywatne") {
		t.Fatal(v)
	}
	r.release("1.1.0", good("1.1.0"), func(b []byte) []byte { b[600] ^= 1; return b })
	if install() == nil {
		t.Error("przyjęto uszkodzoną paczkę")
	}
	clean("uszkodzona")
	r.release("1.1.0", good("1.1.0"), func(b []byte) []byte { return b[:len(b)/2] })
	if install() == nil {
		t.Error("przyjęto uciętą paczkę")
	}
	clean("ucięta")
	bad := good("1.1.0")
	bad["zly"] = "x"
	r.release("1.1.0", bad, nil)
	if install() == nil {
		t.Error("przyjęto obcy plik")
	}
	clean("obcy plik")
	missing := good("1.1.0")
	delete(missing, "kernel.img")
	r.release("1.1.0", missing, nil)
	if install() == nil {
		t.Error("przyjęto paczkę bez jądra")
	}
	clean("bez jądra")
	// Zanik zasilania zostawia niepełną kopię; następny start ją usuwa.
	_ = os.MkdirAll(filepath.Join(boot.Dir, "nowa"), 0o755)
	_ = os.WriteFile(filepath.Join(boot.Dir, "nowa", "version.txt"), []byte("1.1.0"), 0o644)
	if boot.CanTry() == nil {
		t.Error("niepełna kopia udaje poprzednią wersję")
	}
	if err := boot.Clean(); err != nil {
		t.Error(err)
	}
	clean("zanik zasilania")
	r.release("0.9.0", good("0.9.0"), nil)
	r.call(c, "POST", "/api/update/check", nil, 200)
	r.call(c, "POST", "/api/update/install", nil, 400) // starsza wersja

	r.release("1.1.0", good("1.1.0"), nil)
	if v := r.call(c, "POST", "/api/update/check", nil, 200); v["latest"] != "1.1.0" || v["notes"] != "Wersja 1.1.0\n- Nowa\n\nWersja 1.0.1\n- Poprawka" {
		t.Fatal(v)
	}
	r.call(c, "POST", "/api/update/install", nil, 200)
	r.call(c, "POST", "/api/update/install", nil, 400)
	select {
	case a := <-r.reboots:
		if a != "0 tryboot" {
			t.Fatal(a)
		}
	case <-time.After(10 * time.Second):
		t.Fatal(r.call(c, "GET", "/api/system", nil, 200))
	}
	read := func(p string) string { b, _ := os.ReadFile(filepath.Join(boot.Dir, p)); return string(b) }
	if boot.Default() != "a" || !strings.Contains(read("tryboot.txt"), "os_prefix=b/\n") || read("b/cmdline.txt") != "console=tty1 ajazz.slot=b\n" {
		t.Fatalf("%q %q", read("tryboot.txt"), read("b/cmdline.txt"))
	}
	_ = os.WriteFile(boot.Cmdline, []byte(read("b/cmdline.txt")), 0o644) // udawany start kopii b
	if !boot.Trial() || install() == nil || boot.Try() == nil {
		t.Fatal("wersja próbna pozwala na kolejną aktualizację")
	}
	for _, p := range []string{"/api/restart", "/api/restore"} { // restart cofnąłby niezatwierdzoną wersję
		if v := r.call(c, "POST", p, nil, 400); !strings.Contains(v["error"].(string), "sprawdzana") {
			t.Error(p, v)
		}
	}
	if s := r.s; s.autoDue(time.Now()) {
		t.Error("aktualizacja w trakcie wersji próbnej")
	}
	if err := boot.Commit(); err != nil || boot.Trial() || boot.Default() != "b" || read("config.txt") != "[all]\nos_prefix=b/\narm_64bit=0\n" {
		t.Fatalf("%v %q", err, read("config.txt"))
	}
}

// TestServe udostępnia konfigurator do ręcznego obejrzenia: UI_ADDR=127.0.0.1:18090 go test -run TestServe
// quietUSB udaje podłączony panel, na którym nikt nic nie naciska.
type quietUSB struct{ stop chan struct{} }

func (q quietUSB) Read([]byte) (int, error)    { <-q.stop; return 0, io.EOF }
func (q quietUSB) Write(b []byte) (int, error) { return len(b), nil }
func (q quietUSB) Close() error                { close(q.stop); return nil }

func TestCalibrateAPI(t *testing.T) {
	r := newRig(t, "127.0.0.1:0")
	c := browser()
	r.call(c, "POST", "/api/code", nil, 200)
	r.call(c, "POST", "/api/password", map[string]string{"code": r.shown(), "password": "długiehasło"}, 200)
	do := func(q map[string]any, code int) { t.Helper(); r.call(c, "POST", "/api/calibrate", q, code) }
	do(map[string]any{"do": "start"}, 400) // nie ma panelu
	rev, _ := panel.RevisionFor(0x0300, 0x3002)
	q := quietUSB{make(chan struct{})}
	go r.s.Engine.Attach(panel.New(q, rev))
	for range 100 {
		if r.s.Engine.View().Panel != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	do(map[string]any{"do": "move", "x": 1}, 400) // jeszcze nie otwarta
	do(map[string]any{"do": "start"}, 200)
	do(map[string]any{"do": "pick", "key": 6}, 400)
	do(map[string]any{"do": "pick", "key": 2}, 200)
	do(map[string]any{"do": "move", "x": 3}, 200)
	do(map[string]any{"do": "move", "y": -1, "h": 2}, 200)
	do(map[string]any{"do": "save"}, 200)
	if got := r.s.Cfg.Get().Panel.KeyFit; got != [6]config.Fit{2: {3, -1, 0, 2}} {
		t.Errorf("zapisane %v", got)
	}
	r.call(c, "PUT", "/api/panel", map[string]any{"window": [][4]int{{0, 0, 13, 0}}}, 400)
	for _, code := range []string{"123", "12345", "1278", "abcd"} {
		r.call(c, "PUT", "/api/panel", map[string]any{"lockCode": code}, 400)
	}
	r.call(c, "PUT", "/api/panel", map[string]any{"lockCode": "1661"}, 200)
	r.call(c, "PUT", "/api/panel", map[string]any{"iconSize": 62}, 200) // inne ustawienie nie kasuje kalibracji
	if got := r.s.Cfg.Get().Panel; got.KeyFit[2] != (config.Fit{3, -1, 0, 2}) || got.IconSize != 62 {
		t.Errorf("po zmianie wielkości %+v", got)
	}
}

// mute to moduł, który przyjmuje każde polecenie.
type mute struct{}

func (mute) Action(context.Context, string, string, string) error { return nil }
func (mute) Level(context.Context, string, string, float64) error { return nil }

func TestServe(t *testing.T) {
	addr := os.Getenv("UI_ADDR")
	if addr == "" {
		t.Skip("brak UI_ADDR")
	}
	r := newRig(t, addr)
	r.publish("1.0.0")
	r.release("1.1.0", map[string]string{"kernel.img": "k", "kernel7.img": "k", "initramfs": "i", "cmdline.txt": "c", "version.txt": "1.1.0", "bcm2708-rpi-zero-w.dtb": "d", "bcm2710-rpi-zero-2-w.dtb": "d"}, nil)
	if os.Getenv("UI_PANEL") != "" {
		rev, _ := panel.RevisionFor(0x0300, 0x3002)
		go r.s.Engine.Attach(panel.New(quietUSB{make(chan struct{})}, rev))
	}
	go r.s.Screens.Run(context.Background())
	http.HandleFunc("/kod", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, r.shown()) })
	// Skrypt strony może dołożyć moduły ze sklepu i wymyślone urządzenia modułu „proba”.
	http.HandleFunc("/modul", func(w http.ResponseWriter, q *http.Request) {
		pkgs, _ := modules.LoadDir(os.DirFS("../../modules"))
		for _, p := range pkgs {
			if p.Manifest.ID == q.FormValue("id") {
				b, _ := json.Marshal(p)
				if err := r.s.Modules.Install(b); err != nil {
					http.Error(w, err.Error(), 400)
				}
			}
		}
	})
	http.HandleFunc("/proba", func(w http.ResponseWriter, q *http.Request) {
		var list []core.Entity
		if err := json.NewDecoder(q.Body).Decode(&list); err != nil {
			http.Error(w, err.Error(), 400)
		}
		r.s.Engine.SetEntities("proba", list)
	})
	r.s.Engine.SetProvider("proba", mute{})
	go http.ListenAndServe(cmp.Or(os.Getenv("UI_KOD"), "127.0.0.1:18091"), nil)
	time.Sleep(9 * time.Minute)
}

// Kto stoi przy panelu, może zdjąć kod przyciskiem, a następna prośba musi poczekać.
func TestCodeDismiss(t *testing.T) {
	r := newRig(t, "127.0.0.1:0")
	c := browser()
	r.s.Dismiss()
	r.call(c, "POST", "/api/code", nil, 200)
	code, end := r.shown(), r.s.code.end
	r.call(c, "POST", "/api/code", nil, 200)
	if r.shown() != code || r.s.code.end != end {
		t.Error("ponowna prośba przedłużyła wyświetlanie kodu")
	}
	r.s.Dismiss()
	if r.shown() != "" {
		t.Error("kod nie zniknął")
	}
	r.call(c, "POST", "/api/code", nil, 400)
	r.call(c, "POST", "/api/password", map[string]string{"code": code, "password": "długiehasło"}, 400)
	first := r.s.code.quiet
	r.s.code.wait = time.Time{}
	r.call(c, "POST", "/api/code", nil, 200)
	r.s.Dismiss()
	if r.s.code.quiet != 2*first {
		t.Errorf("przerwa %v, potem %v", first, r.s.code.quiet)
	}
}

// Bez hasła można zmienić Wi-Fi tylko przez sieć samego panelu.
func TestFromAP(t *testing.T) {
	for _, x := range []struct {
		to, from string
		want     bool
	}{{"192.168.4.1:80", "192.168.4.23:5000", true}, {"192.168.1.20:80", "192.168.1.5:5000", false}, {"192.168.4.1:80", "192.168.1.5:5000", false}, {"[::ffff:192.168.4.1]:80", "[::ffff:192.168.4.23]:5000", true}} {
		to, _ := net.ResolveTCPAddr("tcp", x.to)
		q := httptest.NewRequest("POST", "/api/wifi", nil)
		q.RemoteAddr = x.from
		if got := fromAP(q.WithContext(context.WithValue(q.Context(), http.LocalAddrContextKey, net.Addr(to)))); got != x.want {
			t.Errorf("%+v: %v", x, got)
		}
	}
}

// Moduły aktualizują się same, a zepsuty nie zatrzymuje pozostałych.
func TestAutoModules(t *testing.T) {
	r := newRig(t, "127.0.0.1:0")
	c := r.enter()
	r.publish("1.0.0")
	r.call(c, "POST", "/api/store/minutnik", nil, 200)
	if r.s.modulesDue() {
		t.Error("aktualizacja, gdy ktoś używa panelu")
	}
	was := modulesIdle
	modulesIdle = 0
	defer func() { modulesIdle = was }()
	if !r.s.modulesDue() {
		t.Error("bezczynny panel")
	}
	good := r.publish("1.1.0")
	bad := good
	bad.ID, bad.Version, bad.File = "tuya", "99.0.0", "tuya-99.0.0.json"
	k, _ := json.Marshal(map[string]any{"modules": []update.Item{bad, good}})
	r.sign(update.KindStore, storePath+"katalog.json", k)
	err := r.s.updateModules(context.Background())
	if v := r.s.Modules.Versions(); err == nil || !strings.Contains(err.Error(), "tuya") || v["minutnik"] != "1.1.0" || v["tuya"] == "99.0.0" {
		t.Errorf("%v %v", err, v)
	}
	if modulesWait(time.Minute, nil) != 30*time.Minute || modulesWait(5*time.Hour, nil) != 24*time.Hour || modulesWait(5*time.Hour, err) != 30*time.Minute {
		t.Error("zła przerwa")
	}
	r.call(c, "PUT", "/api/updates", map[string]any{"modules": false}, 200)
	r.publish("1.2.0")
	if _ = r.s.updateModules(context.Background()); r.s.modulesDue() || r.s.Modules.Versions()["minutnik"] != "1.1.0" {
		t.Error("aktualizacja mimo wyłączenia")
	}
}

func TestAutoUpdate(t *testing.T) {
	r := newRig(t, "127.0.0.1:0")
	c := browser()
	r.call(c, "POST", "/api/code", nil, 200)
	r.call(c, "POST", "/api/password", map[string]string{"code": r.shown(), "password": "długiehasło"}, 200)
	_ = r.s.Cfg.Update(func(c *config.Config) error { c.TimeZone = "Europe/Warsaw"; return nil })
	at := time.Date(2026, 5, 1, 1, 20, 0, 0, time.UTC) // w Polsce 3:20
	if r.s.Cfg.Get().Updates.Hour != 3 || r.s.autoDue(at) {
		t.Fatal("automatyczna aktualizacja ma być domyślnie wyłączona")
	}
	r.call(c, "PUT", "/api/updates", map[string]any{"auto": true, "hour": 24}, 400)
	r.call(c, "PUT", "/api/updates", map[string]any{"auto": true}, 200)
	if u := r.s.Cfg.Get().Updates; !u.Check || !u.Modules || !u.Auto || u.Hour != 3 {
		t.Fatalf("%+v", u)
	}
	if r.s.autoDue(at) {
		t.Error("aktualizacja, gdy ktoś używa panelu")
	}
	was := autoIdle
	autoIdle = 0
	defer func() { autoIdle = was }()
	if !r.s.autoDue(at) || r.s.autoDue(at.Add(time.Hour)) || r.s.autoDue(time.Unix(2*3600+600, 0)) {
		t.Error("zła pora aktualizacji")
	}
	r.release("1.1.0", map[string]string{"kernel.img": "k", "kernel7.img": "k", "initramfs": "i", "cmdline.txt": "c", "version.txt": "1.1.0", "bcm2708-rpi-zero-w.dtb": "d", "bcm2710-rpi-zero-2-w.dtb": "d"}, nil)
	stays := func(why string) {
		t.Helper()
		r.s.autoUpdate(context.Background())
		if u := r.s.updateState(); u.Stage != "" || u.Latest != "1.1.0" {
			t.Fatalf("%s: %+v", why, u)
		}
	}
	r.s.Failed = "1.1.0"
	stays("wersja, która nie działała")
	r.s.Failed = ""
	if err := r.s.Cfg.Update(func(c *config.Config) error { c.Updates.Skip = "1.1.0"; return nil }); err != nil {
		t.Fatal(err)
	}
	r.call(c, "PUT", "/api/updates", map[string]any{"auto": true, "skip": ""}, 200)
	stays("wersja, z której wrócił użytkownik")
	_ = r.s.Cfg.Update(func(c *config.Config) error { c.Updates.Skip = "1.0.5"; return nil })
	r.s.autoUpdate(context.Background())
	select {
	case a := <-r.reboots:
		if a != "0 tryboot" {
			t.Fatal(a)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("%+v", r.s.updateState())
	}
	if r.s.Engine.View().Takeover {
		t.Error("nocna aktualizacja zajęła ekrany")
	}
}

func TestApp(t *testing.T) {
	r := newRig(t, "127.0.0.1:0")
	get := func(path string) *http.Response {
		t.Helper()
		x, err := http.Get(r.url + path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { x.Body.Close() })
		return x
	}
	var m struct {
		Name  string
		Start string `json:"start_url"`
		Icons []struct{ Src, Sizes string }
	}
	if err := r.s.Home.SetName("Salon"); err != nil {
		t.Fatal(err)
	}
	if err := json.NewDecoder(get("/manifest.json").Body).Decode(&m); err != nil || m.Name != "KlikarOS – Salon" || m.Start != "/" {
		t.Errorf("manifest %+v %v", m, err)
	}
	for _, i := range m.Icons {
		c, err := png.DecodeConfig(get("/" + i.Src).Body)
		if got := fmt.Sprintf("%dx%d", c.Width, c.Height); err != nil || got != i.Sizes {
			t.Errorf("%s: %s %v", i.Src, got, err)
		}
	}
	if c, err := png.DecodeConfig(get("/logo.png").Body); err != nil || c.Width != 320 || c.Height != 240 {
		t.Errorf("logo %+v %v", c, err)
	}
	c := browser()
	r.call(c, "POST", "/api/logo", nil, 401)
	r.call(c, "POST", "/api/code", nil, 200)
	r.call(c, "POST", "/api/password", map[string]string{"code": r.shown(), "password": "długiehasło"}, 200)
	r.call(c, "POST", "/api/logo", nil, 400) // nie ma panelu

	// Logo Ajazz można tylko przywrócić, a o tym, czy jest co przywracać, decyduje zapis, nie przeglądarka.
	own := func(v bool) {
		if err := r.s.Cfg.Update(func(c *config.Config) error { c.Panel.OwnLogo = v; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	if m := r.call(c, "POST", "/api/logo?name=ajazz", nil, 400); !strings.Contains(fmt.Sprint(m), "nadal swoje") {
		t.Error(m)
	}
	r.call(c, "PUT", "/api/panel", map[string]any{"ownLogo": true}, 200)
	if r.s.Cfg.Get().Panel.OwnLogo {
		t.Error("przeglądarka zmieniła znacznik logo")
	}
	own(true)
	if m := r.call(c, "POST", "/api/logo?name=ajazz", nil, 400); strings.Contains(fmt.Sprint(m), "nadal swoje") {
		t.Error(m)
	}
	r.call(c, "PUT", "/api/panel", map[string]any{"sleepMin": 5}, 200)
	if !r.s.Cfg.Get().Panel.OwnLogo { // zapis się nie zaczął, więc nic się nie zmieniło
		t.Error("zniknął znacznik logo")
	}
	own(false)

	// Zapis logo i ponowne uruchomienie wykluczają się nawzajem.
	end, err := r.s.beginLogo()
	if err != nil {
		t.Fatal(err)
	}
	r.call(c, "POST", "/api/restart", nil, 400)
	end()
	if _, err := r.s.restartAfter(func() error {
		if _, err := r.s.beginLogo(); err == nil {
			t.Error("zapis logo tuż przed ponownym uruchomieniem")
		}
		return errTrial
	}); err != errTrial {
		t.Error(err)
	}
	if end, err = r.s.beginLogo(); err != nil { // do uruchomienia nie doszło
		t.Fatal(err)
	}
	end()
}
