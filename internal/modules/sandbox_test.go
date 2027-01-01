package modules

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/matbar87/klikaros/internal/ble"
	"github.com/matbar87/klikaros/internal/core"
	"github.com/matbar87/klikaros/internal/mdns"
)

func script(t *testing.T, p Permissions, code string) (*Runtime, chan string) {
	t.Helper()
	out := make(chan string, 10)
	host := &Host{Client: http.DefaultClient, MDNS: &mdns.Server{}, BLE: &ble.Scanner{}, Boards: NewBoards(1),
		Entities: func(string, []core.Entity) {}, Status: func(_ string, s State) { out <- s.Status },
		Load: func(string) map[string]any { return nil }, Save: func(string, map[string]any) error { return nil }}
	r, err := Start(Package{Manifest: Manifest{ID: "proba", Permissions: p}, Code: code}, nil, host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Stop)
	return r, out
}

func answer(t *testing.T, out chan string) string {
	t.Helper()
	select {
	case s := <-out:
		return s
	case <-time.After(3 * time.Second):
		t.Fatal("moduł milczy")
		return ""
	}
}

// Moduł bez zgody nie dostaje się do sieci domowej, internetu ani Bluetooth.
func TestPermissions(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/dalej" {
			http.Redirect(w, r, "http://1.1.1.1/", http.StatusFound)
		}
	}))
	defer srv.Close()
	try := func(call string) string { // błąd albo „ok”
		return "module.exports={async start(){try{await (async()=>{" + call + "})();status('ok')}catch(e){status(String(e.message||e),false)}}}"
	}
	lan, web := Permissions{LAN: true}, Permissions{HTTP: []string{"api.example.com", "*.przyklad.pl"}}
	for _, c := range []struct {
		p          Permissions
		call, want string
	}{
		{Permissions{}, `await http({url:'` + srv.URL + `'})`, "nie ma zgody"},
		{Permissions{}, `await net.tcp({host:'192.168.1.5',port:80})`, "nie ma zgody"},
		{Permissions{}, `net.udp(0,()=>{})`, "nie ma zgody"},
		{Permissions{}, `net.mdns('_x._tcp',()=>{})`, "nie ma zgody"},
		{Permissions{}, `ble.listen(0xFE95,()=>{})`, "nie ma zgody"},
		{lan, `await http({url:'` + srv.URL + `'})`, "ok"},
		{lan, `await http({url:'` + srv.URL + `/dalej'})`, "nie należy do sieci domowej"},
		{lan, `await net.tcp({host:'8.8.8.8',port:53})`, "nie należy do sieci domowej"},
		{lan, `await net.tcp({host:'example.com',port:80})`, "nie jest adresem"},
		{lan, `net.udp(0,()=>{}).send('x','8.8.8.8',53)`, "nie należy do sieci domowej"},
		{lan, `await http({url:'https://api.example.com/'})`, "nie ma zgody"},
		{Permissions{Own: true}, `await http({url:'` + srv.URL + `'})`, "nie ma zgody"}, // tego adresu nie ma w ustawieniach
		{Permissions{Own: true}, `await net.tcp({host:'127.0.0.1',port:80})`, "nie ma zgody"},
		{Permissions{}, `await net.alive('127.0.0.1')`, "nie ma zgody"},
		{lan, `await net.alive('8.8.8.8')`, "nie należy do sieci domowej"},
		{lan, `if ((await net.alive('127.0.0.1')).state !== 'up') throw new Error('nie działa')`, "ok"},
		{Permissions{}, `await net.scan(80)`, "nie ma zgody"},
		{Permissions{}, `await ws({host:'127.0.0.1',port:80})`, "nie ma zgody"},
		{Permissions{}, `players.list()`, "nie ma zgody"},
		{lan, `await players.play('x:y',{url:'http://x'})`, "nie ma zgody"},
		{web, `await http({url:'http://api.example.com/'})`, "nie ma zgody"}, // tylko szyfrowane
		{web, `await http({url:'https://api.example.com.zly.pl/'})`, "nie ma zgody"},
		{web, `await http({url:'https://zlyprzyklad.pl/'})`, "nie ma zgody"},
		{web, `await http({url:'file:///etc/passwd'})`, "nie ma zgody"},
		{web, `await http({url:'http://192.168.1.1/'})`, "nie ma zgody"},
		{web, `if (typeof require !== 'undefined' || typeof process !== 'undefined') throw new Error('za dużo')`, "ok"},
	} {
		_, out := script(t, c.p, try(c.call))
		if got := answer(t, out); !strings.Contains(got, c.want) {
			t.Errorf("%s: %q, oczekiwano %q", c.call, got, c.want)
		}
	}
	r := &Runtime{pkg: Package{Manifest: Manifest{Permissions: web}}}
	for u, ok := range map[string]bool{"https://api.example.com/x": true, "https://API.example.com": true, "https://eu.przyklad.pl": true, "https://a.b.przyklad.pl": true, "https://przyklad.pl": false} {
		if q, _ := http.NewRequest("GET", u, nil); (r.allowURL(q.URL) == nil) != ok {
			t.Errorf("%s: oczekiwano %v", u, ok)
		}
	}
}

// Moduł łączy się tylko z serwerami, które użytkownik sam wpisał w ustawieniach.
func TestOwnHosts(t *testing.T) {
	r := &Runtime{pkg: Package{Manifest: Manifest{Permissions: Permissions{Own: true}}}, own: ownHosts(map[string]any{"a": "Brama | http://127.0.0.1:90/x | http://Dom.example:81/y", "b": true})}
	for u, ok := range map[string]bool{"http://127.0.0.1:90/inne": true, "https://dom.example/": true, "http://192.0.2.1/": false, "ftp://127.0.0.1/": false} {
		if q, _ := http.NewRequest("GET", u, nil); (r.allowURL(q.URL) == nil) != ok {
			t.Errorf("%s: oczekiwano %v", u, ok)
		}
	}
}

func TestHang(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	old := jobLimit
	jobLimit = 2 * time.Second
	defer func() { jobLimit = old }()
	r, out := script(t, Permissions{}, "module.exports={start(){for(;;){}}}")
	select {
	case s := <-out:
		if !strings.Contains(s, "zawiesił") {
			t.Error(s)
		}
	case <-time.After(jobLimit + 3*time.Second):
		t.Fatal("zawieszony moduł nie został zatrzymany")
	}
	until := time.Now().Add(time.Second)
	for !r.Crashed() && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	if !r.Crashed() {
		t.Error("zawieszony moduł powinien zostać uruchomiony ponownie")
	}
}

func TestManifest(t *testing.T) {
	ok := Manifest{ID: "proba", Name: "Próba", Version: "1.0.0", API: 1, Permissions: Permissions{HTTP: []string{"*.a.pl", "b.pl"}}}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for what, f := range map[string]func(*Manifest){
		"core": func(m *Manifest) { m.ID = "core" }, "ścieżka": func(m *Manifest) { m.ID = "../x" }, "wersja": func(m *Manifest) { m.Version = "1.0" },
		"nowsze api": func(m *Manifest) { m.API = APIVersion + 1 }, "wszystko": func(m *Manifest) { m.Permissions.HTTP = []string{"*"} }, "domena główna": func(m *Manifest) { m.Permissions.HTTP = []string{"*.pl"} },
	} {
		m := ok
		if f(&m); m.Validate() == nil {
			t.Error("przyjęto: " + what)
		}
	}
	for _, c := range [][2]string{{"1.0.1", "1.0.0"}, {"1.10.0", "1.9.9"}, {"v2.0.0", "1.99.0"}} {
		if !Newer(c[0], c[1]) || Newer(c[1], c[0]) || Newer(c[0], c[0]) {
			t.Error(c)
		}
	}
}

// Moduł ze sklepu: instalacja z paczki, ustawienia i rozmowa z serwerem.
func TestHomeAssistant(t *testing.T) {
	r := newRig(t)
	calls := make(chan string, 20)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.Header.Get("Authorization") != "Bearer token" {
			w.WriteHeader(401)
			return
		}
		if q.Method == "POST" {
			var b map[string]any
			_ = json.NewDecoder(q.Body).Decode(&b)
			j, _ := json.Marshal(b)
			calls <- q.URL.Path + " " + string(j)
			_, _ = w.Write([]byte("[]"))
			return
		}
		_, _ = w.Write([]byte(`[{"entity_id":"light.salon","state":"on","attributes":{"friendly_name":"Salon","brightness":128,"supported_color_modes":["brightness"]}},
			{"entity_id":"cover.brama","state":"closed","attributes":{"friendly_name":"Brama"}},{"entity_id":"sun.sun","state":"up","attributes":{}},
			{"entity_id":"media_player.wieza","state":"playing","attributes":{"volume_level":0.3,"is_volume_muted":true,"media_duration":100,"media_position":40,"media_position_updated_at":"2026-01-01T10:00:00Z"}},
			{"entity_id":"scene.film","state":"unknown","attributes":{"friendly_name":"Film"}}]`))
	}))
	defer srv.Close()
	pkgs, err := LoadDir(os.DirFS("../../modules"))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pkgs {
		if p.Manifest.ID == "homeassistant" {
			b, _ := json.Marshal(p)
			if err := r.m.Install(b); err != nil {
				t.Fatal(err)
			}
		}
	}
	status := func(s string) func() bool {
		return func() bool {
			for _, i := range r.m.List() {
				if i.ID == "homeassistant" {
					return strings.Contains(i.Status, s)
				}
			}
			return false
		}
	}
	r.until("prośba o dane", status("Wpisz adres"))
	set := func(token string) {
		if err := r.m.Configure("homeassistant", obj{"url": srv.URL + "/", "token": token}); err != nil {
			t.Fatal(err)
		}
	}
	set("zly")
	r.until("zły token", status("nieprawidłowy"))
	set("token")
	r.until("urządzenia", status("urządzenia: 4"))
	if x := r.ent("homeassistant:light.salon"); x.State != "on" || x.Levels[0].Value != 50 || x.Kind != "light" {
		t.Errorf("%+v", x)
	}
	r.do("homeassistant:light.salon", "off", "")
	r.do("homeassistant:light.salon", "level:brightness", "30")
	r.do("homeassistant:cover.brama", "open_cover", "")
	r.do("homeassistant:scene.film", "turn_on", "")
	r.do("homeassistant:media_player.wieza", "next", "")
	r.do("homeassistant:media_player.wieza", "mute", "")
	r.do("homeassistant:media_player.wieza", "level:position", "70")
	for _, want := range []string{`/api/services/light/turn_off {"entity_id":"light.salon"}`, `/api/services/light/turn_on {"brightness_pct":30,"entity_id":"light.salon"}`,
		`/api/services/cover/open_cover {"entity_id":"cover.brama"}`, `/api/services/scene/turn_on {"entity_id":"scene.film"}`,
		`/api/services/media_player/media_next_track {"entity_id":"media_player.wieza"}`, `/api/services/media_player/volume_mute {"entity_id":"media_player.wieza","is_volume_muted":false}`,
		`/api/services/media_player/media_seek {"entity_id":"media_player.wieza","seek_position":70}`} {
		if got := <-calls; got != want {
			t.Errorf("%s, oczekiwano %s", got, want)
		}
	}
	srv.Close()
	r.until("serwer wyłączony", func() bool { return r.ent("homeassistant:light.salon").State == "offline" })
}
