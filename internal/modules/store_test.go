package modules

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/core"
)

// Moduły ze sklepu instalują się w testach z paczki, tak jak u użytkownika.
func (r *rig) install(id string, settings obj) {
	r.t.Helper()
	pkgs, err := LoadDir(os.DirFS("../../modules"))
	if err != nil {
		r.t.Fatal(err)
	}
	for _, p := range pkgs {
		if p.Manifest.ID != id {
			continue
		}
		b, _ := json.Marshal(p)
		if err := r.m.Install(b); err != nil {
			r.t.Fatal(err)
		}
		if settings != nil {
			if err := r.m.Configure(id, settings); err != nil {
				r.t.Fatal(err)
			}
		}
		return
	}
	r.t.Fatalf("nie ma modułu %s", id)
}

func (r *rig) status(id string) string {
	for _, i := range r.m.List() {
		if i.ID == id {
			return i.Status
		}
	}
	return ""
}

func (r *rig) setup(id, step string, in obj, want string) {
	r.t.Helper()
	res, err := r.m.Setup(id, step, in)
	got := ""
	if err != nil {
		got = err.Error()
	} else if m, ok := res.(map[string]any); ok {
		got, _ = m["message"].(string)
	}
	if !strings.Contains(got, want) {
		r.t.Fatalf("%s %s: %q, oczekiwano %q", id, step, got, want)
	}
}

func (r *rig) is(id, state, status string) func() bool {
	return func() bool { x := r.ent(id); return x.State == state && strings.Contains(x.Status, status) }
}

func (r *rig) called(want string) {
	r.t.Helper()
	r.until(want, func() bool { return called(r.t, want) })
}

func hasAction(x core.Entity, id string) bool {
	for _, a := range x.Actions {
		if a.ID == id {
			return true
		}
	}
	return false
}

func TestWebhook(t *testing.T) {
	r := newRig(t)
	got := make(chan string, 9)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		b, _ := io.ReadAll(q.Body)
		if q.URL.Path == "/zle" {
			w.WriteHeader(500)
		}
		got <- strings.Join([]string{q.Method, q.URL.String(), q.Header.Get("Content-Type"), q.Header.Get("Authorization"), string(b)}, " ")
	}))
	defer srv.Close()
	r.install("webhook", obj{"requests": "Brama | " + srv.URL + "/otworz?a=1\nBrama | post " + srv.URL + `/json | {"a":"x|y"}` + "\nZły | " + srv.URL + "/zle", "headers": "127.0.0.1 | Authorization: Bearer abc:d"})
	r.until("polecenia", func() bool { return r.ent("webhook:Brama+").State == "info" })
	for id, want := range map[string]string{"Brama": "GET /otworz?a=1  Bearer abc:d ", "Brama+": `POST /json application/json Bearer abc:d {"a":"x|y"}`} {
		r.do("webhook:"+id, "run", "")
		if g := <-got; g != want {
			t.Errorf("%q, oczekiwano %q", g, want)
		}
	}
	r.fails("webhook:Zły", "run", "błędem 500")
	if err := r.m.Configure("webhook", obj{"requests": "Bez adresu", "headers": ""}); err != nil {
		t.Fatal(err)
	}
	r.until("zły wiersz", func() bool { return strings.Contains(r.status("webhook"), "Bez adresu") })
}

func TestComputer(t *testing.T) {
	r := newRig(t)
	off := make(chan bool, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { off <- true }))
	defer srv.Close()
	r.install("computer", obj{"list": "Biurko | 127.0.0.90 | AA-BB-CC-DD-00-90\nSerwer | 127.0.0.91\nzły wiersz", "off": "Biurko | " + srv.URL + "/wylacz"})
	r.until("działa", r.is("computer:Biurko", "on", "Włączony"))
	r.do("computer:Biurko", "on", "")
	r.called("wol aabbccdd0090")
	r.do("computer:Biurko", "off", "")
	<-off
	r.until("wyłącza się", r.is("computer:Biurko", "on", "Wyłącza się"))
	r.fails("computer:Serwer", "on", "MAC")
}

func TestRadio(t *testing.T) {
	r := newRig(t)
	if err := r.m.Configure("sonos", obj{"ip": "127.0.0.21"}); err != nil {
		t.Fatal(err)
	}
	r.install("radio", obj{"own": "Moje | http://127.0.0.68/moje.mp3"})
	r.until("głośniki", func() bool {
		return r.ent("radio:p.sonos:RINCON_A").Kind == "player" && r.ent("radio:p.cast:aabbccdd00112233aabbccdd00112233").Kind == "player"
	})
	r.setup("radio", "find", obj{"name": "nie ma takiej"}, "Nie znalazłem")
	r.setup("radio", "find", obj{"name": "trójka"}, "Dodano: Trójka (AAC+")
	r.setup("radio", "find", obj{"name": "FIP"}, "Dodano: FIP")
	son, tv := "radio:p.sonos:RINCON_A", "radio:p.cast:aabbccdd00112233aabbccdd00112233"
	r.until("stacje", func() bool { return hasAction(r.ent(son), "play:FIP") })
	r.do(son, "play:Trójka", "")
	r.called(`"CurrentURI": "x-rincon-mp3radio://127.0.0.68/t"`)
	r.until("gra na Sonosie", r.is(son, "on", "Gra Trójka"))
	r.called("radio /json/url/uuid-t")
	if x := r.ent("radio:s.Trójka"); x.State != "on" || !strings.Contains(x.Status, r.ent("sonos:RINCON_A").Name) {
		t.Errorf("stacja: %+v", x)
	}
	r.do(son, "next", "")
	r.until("następna", r.is(son, "on", "Gra FIP"))
	r.do(son, "next", "")
	r.until("od początku", r.is(son, "on", "Gra Moje"))
	time.Sleep(5500 * time.Millisecond) // Sonos nadal gra tę stację, więc stan się trzyma
	if x := r.ent(son); x.State != "on" {
		t.Errorf("stan po chwili: %+v", x)
	}
	fake(t, obj{"RINCON_A": obj{"uri": "x-sonos-spotify:inne"}})
	r.until("ktoś włączył co innego", r.is(son, "off", "Nie gra"))
	r.do(son, "toggle", "")
	r.until("ostatnia stacja", r.is(son, "on", "Gra Moje"))
	r.do(son, "toggle", "")
	r.until("stop", r.is(son, "off", "Nie gra"))
	r.do("radio:s.FIP", "on:cast:aabbccdd00112233aabbccdd00112233", "")
	r.until("gra na telewizorze", r.is(tv, "on", "Gra FIP"))
	r.do("radio:s.FIP", "on:cast:aabbccdd00112233aabbccdd00112233", "")
	r.until("wyłączone", r.is(tv, "off", "Nie gra"))
	r.setup("radio", "remove", obj{"name": "fip"}, "Usunięto")
	r.until("po usunięciu", func() bool { return r.ent("radio:s.FIP").ID == "" })
	r.setup("radio", "remove", obj{"name": "moje"}, "z listy własnych")
	if got := r.hints("radio", "remove", "", nil); got != "Trójka; Moje" {
		t.Error("lista stacji:", got)
	}
	if got := r.hints("radio", "name", "zet", nil); got != "Radio ZET; Zeta" {
		t.Error("podpowiedzi:", got)
	}
	r.setup("radio", "find", obj{"name": "Zeta"}, "Dodano: Zeta (")
	if got := r.hints("radio", "remove", "", nil); got != "Trójka; Zeta; Moje" {
		t.Error("wybrana inna stacja niż w podpowiedzi:", got)
	}
}

// hints zwraca wartości podpowiedzi oddzielone średnikami.
func (r *rig) hints(id, field, text string, form any) string {
	r.t.Helper()
	v, err := r.m.Suggest(context.Background(), id, field, text, form)
	if err != nil {
		r.t.Fatal(id, field, err)
	}
	var out []string
	list, _ := v.([]any)
	for _, x := range list {
		out = append(out, x.(map[string]any)["value"].(string))
	}
	return strings.Join(out, "; ")
}

func TestSuggest(t *testing.T) {
	r := newRig(t)
	const near = "Nowa Wieś, Powiat krakowski, Małopolskie"
	r.install("weather", obj{"city": "Nowa Wieś, małop"})
	r.install("air", obj{"city": near})
	r.install("samsungtv", nil)
	r.install("waste", nil)
	for _, c := range []struct {
		id, field, text string
		form            any
		want            string
	}{
		{"weather", "city", "N", nil, ""},
		{"weather", "city", "Nowa Wieś", nil, "Nowa Wieś, Powiat Poprad, Kraj preszowski, Słowacja; Nowa Wieś, Powiat pruszkowski, Mazowieckie; " + near},
		{"weather", "city", "Nowa Wieś, maz", nil, "Nowa Wieś, Powiat pruszkowski, Mazowieckie"},
		{"air", "city", "Nowa Wieś", nil, "Nowa Wieś, Powiat pruszkowski, Mazowieckie; " + near},
		{"air", "station", "", obj{"city": ""}, ""},
		{"air", "station", "", obj{"city": near}, "Kraków, Aleja Krasińskiego; Kraków, ul. Awaria; Gdańsk, ul. Leczkowa"},
		{"air", "station", "leczk", obj{"city": near}, "Gdańsk, ul. Leczkowa"},
		{"samsungtv", "keys.1", "napisy", nil, "KEY_CAPTION"},
		{"waste", "plan.0", "szk", nil, "Szkło"},
		{"waste", "plan.1", "śr", nil, "środa"},
		{"timer", "zones.0", "nowy", nil, "Nowy Jork"},
	} {
		if got := r.hints(c.id, c.field, c.text, c.form); got != c.want {
			t.Errorf("%s %s %q: %q", c.id, c.field, c.text, got)
		}
	}
	r.until("pogoda dla wybranej miejscowości", func() bool { return r.ent("weather:now").Big != "" })
	for _, z := range strings.Split(r.hints("timer", "zones.1", "", nil), "; ") {
		if _, err := time.LoadLocation(z); err != nil {
			t.Error(err)
		}
	}
	if _, err := r.m.Suggest(context.Background(), "sonos", "ip", "", nil); err == nil {
		t.Error("moduł bez podpowiedzi powinien zwrócić błąd")
	}
}

func TestAdblock(t *testing.T) {
	r := newRig(t)
	r.install("adblock", obj{"kind": "pihole6", "url": "http://127.0.0.66/admin/", "password": "zle", "minutes": "2"})
	r.until("złe hasło", func() bool { return strings.Contains(r.status("adblock"), "nieprawidłowe") })
	for _, c := range []struct{ kind, url, user, pass, percent, call string }{
		{"pihole6", "http://127.0.0.66", "", "haslo6", "24%", `pihole6 {"blocking": false, "timer": 120}`},
		{"pihole5", "http://127.0.0.66", "", "token5", "18%", "pihole5 disable 120"},
		{"adguard", "http://127.0.0.67", "admin", "żółć", "25%", `adguard {"enabled": false, "duration": 120000}`},
	} {
		if err := r.m.Configure("adblock", obj{"kind": c.kind, "url": c.url, "user": c.user, "password": c.pass}); err != nil {
			t.Fatal(err)
		}
		r.until(c.kind, r.is("adblock:blocking", "on", "zablokowane"))
		if x := r.ent("adblock:percent"); x.Big != c.percent {
			t.Errorf("%s: %q", c.kind, x.Big)
		}
		r.do("adblock:blocking", "pause", "")
		r.called(c.call)
		r.until("odliczanie", func() bool {
			x := r.ent("adblock:blocking")
			return x.State == "info" && strings.HasPrefix(x.Big, "1:5")
		})
		r.do("adblock:blocking", "pause", "")
		r.until("znowu blokuje", r.is("adblock:blocking", "on", "zablokowane"))
		r.do("adblock:blocking", "toggle", "")
		r.until("na stałe", r.is("adblock:blocking", "off", "Wyłączone"))
		r.do("adblock:blocking", "on", "")
	}
	if n := fake(t, nil)["pihole"]["logins"].(float64); n > 3 {
		t.Errorf("logowania do Pi-hole: %v", n)
	}
}

func TestShelly(t *testing.T) {
	r := newRig(t)
	old := homeNets
	homeNets = func() []netip.Addr { return []netip.Addr{netip.MustParseAddr("127.0.0.250")} }
	defer func() { homeNets = old }()
	r.install("shelly", obj{"user": "admin", "password": "tajne-haslo"})
	a, b, c := "shelly:AABBCC000001.", "shelly:AABBCC000002.", "shelly:AABBCC000003."
	r.until("pierwsza generacja", func() bool { return r.ent(a+"s0").State == "off" && r.ent(a+"t0").Big == "−3,2°" })
	r.until("druga generacja", r.is(b+"switch:0", "on", "Włączone, 102 W"))
	if x := r.ent(b + "cover:0"); x.Name != "Roleta" || x.Status != "Otwarta na 30%" || r.ent(b+"humidity:100").Big != "45%" || r.ent(a+"l0").Name != "Kinkiet" {
		t.Errorf("%+v", x)
	}
	r.setup("shelly", "scan", nil, "Znalezione urządzenia: ")
	r.until("Tasmota", r.is(c+"POWER1", "on", "Włączone"))
	if x := r.ent(c + "POWER2"); x.Kind != "light" || x.Name != "Blat" || x.Big != "55%" || r.ent(c+"SI7021.t").Big != "23,5°" {
		t.Errorf("%+v", x)
	}
	r.do(a+"s0", "toggle", "")
	r.called("shelly1 /relay/0?turn=on")
	r.until("przekaźnik", r.is(a+"s0", "on", "12 W"))
	r.do(a+"l0", "level:brightness", "80")
	r.called("shelly1 /light/0?turn=on&brightness=80")
	r.do(b+"switch:0", "toggle", "")
	r.called(`shelly2 Switch.Set {"id": "0", "on": "false"}`)
	r.do(b+"light:0", "level:brightness", "25")
	r.called(`shelly2 Light.Set {"id": "0", "on": "true", "brightness": "25"}`)
	r.do(b+"cover:0", "level:position", "70")
	r.until("roleta", r.is(b+"cover:0", "on", "70%"))
	r.do(b+"cover:0", "toggle", "")
	r.until("zamknięta", r.is(b+"cover:0", "off", "Zamknięta"))
	fake(t, obj{"shelly2": obj{"cal": false, "pos": 0}}) // roleta bez kalibracji nie podaje położenia
	r.until("bez kalibracji", func() bool { return r.ent(b+"cover:0").Big == "" && r.ent(b+"cover:0").Status != "Zamknięta" })
	r.do(b+"cover:0", "toggle", "")
	r.until("otwarta", func() bool { return fake(t, nil)["shelly2"]["pos"] == 100.0 })
	time.Sleep(4 * time.Second) // odczyt stanu tworzy części od nowa
	r.do(b+"cover:0", "toggle", "")
	r.until("zamknięta bez kalibracji", func() bool { return fake(t, nil)["shelly2"]["pos"] == 0.0 })
	fake(t, obj{"shelly2": obj{"cal": true}})
	r.do(c+"POWER1", "toggle", "")
	r.called("tasmota POWER1 OFF")
	r.do(c+"POWER2", "level:brightness", "10")
	r.called("tasmota Dimmer 10")
	if err := r.m.Configure("shelly", obj{"password": "zle"}); err != nil {
		t.Fatal(err)
	}
	r.until("złe hasło", func() bool { return strings.Contains(r.status("shelly"), "Hasło jest nieprawidłowe") })
}

func TestWLED(t *testing.T) {
	r := newRig(t)
	id := "wled:aabbcc000004"
	r.install("wled", nil)
	r.until("taśma", r.is(id, "on", "Świeci 50%"))
	r.do(id, "next", "")
	r.called(`wled {"v": true, "on": true, "ps": 1}`)
	r.do(id, "next", "")
	r.until("drugi preset", r.is(id, "on", "Kino"))
	r.do(id, "prev", "")
	r.do(id, "prev", "")
	r.until("ostatni preset", r.is(id, "on", "Impreza"))
	r.do(id, "level:brightness", "100")
	r.called(`wled {"v": true, "on": true, "bri": 255}`)
	r.do(id, "level:brightness", "0")
	r.until("zgaszona", r.is(id, "off", "Zgaszona"))
}

func TestHue(t *testing.T) {
	r := newRig(t)
	fake(t, obj{"hue": obj{"button": false}})
	r.install("hue", obj{"ip": "127.0.0.65"})
	r.setup("hue", "pair", nil, "naciśnij okrągły przycisk")
	fake(t, obj{"hue": obj{"button": true}})
	r.setup("hue", "pair", nil, "Połączono")
	r.until("pokój", r.is("hue:g.5", "on", "Świeci 50%"))
	if r.ent("hue:g.5").Kind != "light" || r.ent("hue:l.1").Kind != "switch" || r.ent("hue:l.2").Status != "Bez zasilania" || r.ent("hue:t.9").Big != "21,5°" || r.ent("hue:s.abc").Name != "Relaks, Salon" || r.ent("hue:g.6").ID != "" || r.ent("hue:s.def").ID != "" {
		t.Errorf("%+v", r.e.Entities())
	}
	r.do("hue:g.5", "toggle", "")
	r.called(`hue groups/5/action {"on": false}`)
	r.until("zgaszone", r.is("hue:g.5", "off", ""))
	r.do("hue:l.1", "level:brightness", "100")
	r.called(`hue lights/1/state {"on": true, "bri": 254}`)
	r.do("hue:g.5", "level:warmth", "100")
	r.called(`hue groups/5/action {"on": true, "ct": 500}`)
	r.do("hue:s.abc", "run", "")
	r.called(`hue groups/5/action {"scene": "abc"}`)
	fake(t, obj{"hue": obj{"key": "inny"}})
	r.until("mostek zapomniał", func() bool { return strings.Contains(r.status("hue"), "Połącz go ponownie") })
	fake(t, obj{"hue": obj{"key": "klucz-hue-1"}})
}

func TestMQTT(t *testing.T) {
	r := newRig(t)
	fake(t, obj{"z2m": obj{"lampa": obj{"state": "OFF", "brightness": 127, "color_temp": 250}, "roleta": obj{"state": "OPEN", "position": 60}}, "calls": nil})
	r.install("mqtt", obj{"host": "127.0.0.69", "own": "Pompa | dom/pompa/stan#praca.stan | dom/pompa/ustaw | tak | nie\nStan pompy | dom/pompa/stan#praca.stan"})
	lamp := "mqtt:0x1.state"
	r.until("lampa", r.is(lamp, "off", "Wyłączone")) // stan przychodzi dopiero po zapytaniu
	r.until("reszta", func() bool {
		return r.ent("mqtt:0x2.state").Status == "Otwarta na 60%" && r.ent("mqtt:0x3.temperature").Big == "21,5°" && r.ent("mqtt:0x3.humidity").Big == "40%" && r.ent("mqtt:0x4.contact").Status == "Otwarte" && r.ent("mqtt:own.Stan pompy").Big == "tak"
	})
	if x := r.ent(lamp); x.Kind != "light" || x.Name != "lampa/salon" || x.Levels[0].ID != "brightness" || r.ent("mqtt:0x4.contact").State != "on" || r.ent("mqtt:g3").Name != "Parter" {
		t.Errorf("%+v", x)
	}
	r.do(lamp, "toggle", "")
	r.called(`mqtt zigbee2mqtt/lampa/salon/set {"state":"ON"}`)
	r.until("świeci", r.is(lamp, "on", "50%"))
	r.do(lamp, "level:brightness", "100")
	r.until("jasność", r.is(lamp, "on", "100%"))
	r.do(lamp, "level:warmth", "0")
	r.called(`{"color_temp":150}`)
	r.do("mqtt:0x2.state", "toggle", "")
	r.called(`mqtt zigbee2mqtt/Roleta/set {"state":"CLOSE"}`)
	r.do("mqtt:0x2.state", "level:position", "20")
	r.until("roleta", r.is("mqtt:0x2.state", "on", "20%"))
	r.do("mqtt:g3.s1", "run", "")
	r.called(`mqtt zigbee2mqtt/Parter/set {"scene_recall":1}`)
	r.do("mqtt:own.Pompa", "toggle", "")
	r.until("własny temat", r.is("mqtt:own.Pompa", "off", "nie"))
}

func TestLGTV(t *testing.T) {
	r := newRig(t)
	tv := "lgtv:lg-uuid-1"
	fake(t, obj{"lg": obj{"accept": false, "up": true, "power": "Active"}})
	r.install("lgtv", nil)
	r.setup("lgtv", "pair", obj{"ip": "127.0.0.71"}, "odrzucone na telewizorze")
	fake(t, obj{"lg": obj{"accept": true}})
	r.setup("lgtv", "pair", obj{"ip": "127.0.0.71"}, "Połączono: Telewizor LG OLED55C1")
	r.until("stan", r.is(tv, "on", "Konsola"))
	r.until("głośność", func() bool { x := r.ent(tv); return len(x.Levels) == 1 && x.Levels[0].Value == 12 })
	r.do(tv, "level:volume", "20")
	r.called(`lg audio/setVolume {"volume": 20}`)
	r.do(tv, "mute", "")
	r.until("wyciszony", r.is(tv, "on", "wyciszony"))
	r.do(tv, "app:netflix", "")
	r.until("aplikacja", r.is(tv, "on", "Netflix"))
	r.do(tv, "input:HDMI_1", "")
	r.until("źródło", r.is(tv, "on", "Konsola"))
	r.do(tv, "power", "")
	r.until("wyłączony", r.is(tv, "off", "Wyłączony"))
	r.fails(tv, "mute", "wyłączony")
	r.do(tv, "power", "")
	r.called("wol aabbccdd0001")
	r.until("włączony", r.is(tv, "on", ""))
	fake(t, obj{"lg": obj{"signed": false}}) // nowsze oprogramowanie odrzuca podpisany opis
	r.m.restart("lgtv")
	r.called("lg zalogowany False True")
	fake(t, obj{"lg": obj{"key": "inny", "signed": true}})
	r.m.restart("lgtv")
	r.until("zapomniany", func() bool { return strings.Contains(r.status("lgtv"), "ponownie") })
	fake(t, obj{"lg": obj{"key": "klucz-lg"}})
}

func TestSamsungTV(t *testing.T) {
	r := newRig(t)
	tv := "samsungtv:sam-1"
	fake(t, obj{"samsung": obj{"accept": false, "up": true, "power": "on"}})
	r.install("samsungtv", nil)
	r.setup("samsungtv", "pair", obj{"ip": "127.0.0.70"}, "nie zezwolił")
	fake(t, obj{"samsung": obj{"accept": true}})
	r.setup("samsungtv", "pair", obj{"ip": "127.0.0.70"}, "[TV] Sypialnia & hol")
	r.until("głośność", func() bool { x := r.ent(tv); return len(x.Levels) == 1 && x.Levels[0].Value == 21 })
	r.until("aplikacje", func() bool {
		return hasAction(r.ent(tv), "app:3201907018807") && !hasAction(r.ent(tv), "app:111299001912")
	})
	fake(t, obj{"calls": 1})
	r.do(tv, "level:volume", "30")
	if v := fake(t, nil)["samsung"]["volume"]; v != 30.0 {
		t.Errorf("głośność %v", v)
	}
	r.do(tv, "mute", "")
	r.until("wyciszony", r.is(tv, "on", "wyciszony"))
	r.do(tv, "key:KEY_HDMI", "")
	r.called("samsung KEY_HDMI")
	r.do(tv, "app:3201907018807", "")
	r.called("samsung aplikacja /api/v2/applications/3201907018807")
	r.do(tv, "power", "")
	r.until("czuwanie", r.is(tv, "off", "Wyłączony"))
	fake(t, obj{"samsung": obj{"up": false}})
	time.Sleep(17 * time.Second) // telewizor zasypia głębiej i przestaje odpowiadać
	r.do(tv, "on", "")
	r.called("wol aabbccdd0002")
	r.until("włączony", r.is(tv, "on", ""))
	if called(t, "samsung pyta") {
		t.Error("telewizor pytał o zgodę mimo zapisanego żetonu")
	}
}

func TestAir(t *testing.T) {
	r := newRig(t)
	r.install("air", obj{"city": "Kraków"})
	r.until("indeks", func() bool { return r.ent("air:index").Color == "#c62828" })
	if x := r.ent("air:index"); x.Detail != "Kraków, Aleja Krasińskiego" || r.ent("air:pm10").Big != "62" || r.ent("air:pm10").Color != "#e6b800" || r.ent("air:pm25").Big != "0" {
		t.Errorf("%+v %+v", x, r.ent("air:pm25"))
	}
	r.sees("air:pm10", "zły [Indeks] | 62 [PM10] | 0 [PM2,5]")
	for city, want := range map[string]string{"Nigdzie": "Nie znam takiej"} {
		if err := r.m.Configure("air", obj{"city": city}); err != nil {
			t.Fatal(err)
		}
		r.until(want, func() bool { return strings.Contains(r.status("air"), want) })
	}
	if err := r.m.Configure("air", obj{"city": "Kraków", "station": "leczkowa"}); err != nil {
		t.Fatal(err)
	}
	r.until("wybrana stacja", func() bool { return r.ent("air:index").Detail == "Gdańsk, ul. Leczkowa" })
}

func TestWaste(t *testing.T) {
	r := newRig(t)
	now := time.Now().In(r.e.Zone())
	d := func(n int, f string) string { return now.AddDate(0, 0, n).Format(f) }
	ics := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nDTSTART;VALUE=DATE:"+d(-14, "20060102")+"\r\nRRULE:FREQ=WEEKLY;INTERVAL=2\r\nEXDATE;VALUE=DATE:"+d(0, "20060102")+"\r\nSUMMARY:Popiół\\, żużel\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n")
	}))
	defer ics.Close()
	r.install("waste", obj{"hour": "", "url": ics.URL + "/k.ics", "plan": "Papier | " + d(1, "2.01") + ", " + d(40, "2.01.2006") + "\nSzkło | co 14 dni od " + d(-11, "2.01.2006") + "\nBio | co tydzień od " + d(-2, "2006-01-02") + "\nStare | 1.01.2020\nZa rok | " + d(-100, "2.01") + "\nZłe | kiedyś\nBez roku | co 14 dni od 5.01"})
	r.until("terminy", func() bool { return r.ent("waste:next").Status == "Jutro: Papier" })
	if x := r.ent("waste:next"); x.Label != "Papier" || x.Big != "Jutro" || x.Color != "#1565c0" || r.ent("waste:k.Szkło").Big != "3 dni" || r.ent("waste:k.Bio").Big != "5 dni" || r.ent("waste:k.Stare").ID != "" {
		t.Errorf("%+v %+v", x, r.ent("waste:k.Szkło"))
	}
	if x := r.ent("waste:k.Za rok"); !strings.HasSuffix(x.Big, " dni") && x.Status == "" {
		t.Errorf("termin bez roku, który już minął: %+v", x)
	}
	r.until("kalendarz", func() bool { return r.ent("waste:k.Popiół, żużel").Big == "14 dni" })
	r.sees("waste:next", "Jutro [Papier] | 3 dni [Szkło] | 5 dni [Bio] | Popiół, żużel [14 dni]")
	if !strings.Contains(r.status("waste"), "Złe, Bez roku") {
		t.Error(r.status("waste"))
	}
	r.e.Do(config.Action{})
	if now.Hour() >= 16 {
		if err := r.m.Configure("waste", obj{"hour": "16"}); err != nil {
			t.Fatal(err)
		}
		r.until("przypomnienie", func() bool { return r.alerted("Wystaw: Papier") })
	}
}

func TestDepartures(t *testing.T) {
	r := newRig(t)
	r.install("departures", obj{"stops": "Rondo Matecznego Kraków | 8, 10 | | 2"})
	r.until("odjazd", func() bool { return r.ent("departures:p1.0").Label == "10 Łagiewniki" })
	if a, b, c := r.ent("departures:p1.0"), r.ent("departures:p1.1"), r.ent("departures:p1.2"); a.Big != "3 min" || a.State != "on" || !strings.Contains(a.Status, "według rozkładu") || b.Big != "10 min" || !strings.Contains(b.Status, "spóźniony 2 min") || !strings.Contains(c.Big, ":") || !strings.HasPrefix(a.Name, "Rondo Matecznego, Kraków") {
		t.Errorf("%+v\n%+v\n%+v", a, b, c)
	}
	if s := r.screen("departures:p1.0"); !strings.HasPrefix(s, "10 Łagiewniki [3 min] | 8 Borek Fałęcki [10 min]") || strings.Count(s, "[") != 3 {
		t.Errorf("ekran przystanku: %s", s)
	}
	if err := r.m.Configure("departures", obj{"stops": "Nigdzie"}); err != nil {
		t.Fatal(err)
	}
	if got := r.hints("departures", "stops.0", "Rondo Mat", nil); got != "Rondo Matecznego, Kraków; Rondo" {
		t.Error("przystanki:", got)
	}
	row := obj{"row": []any{"Rondo Matecznego, Kraków", "", ""}}
	if got := r.hints("departures", "stops.1", "8, 1", row); got != "8, 10; 8, 18" {
		t.Error("linie:", got)
	}
	if got := r.hints("departures", "stops.2", "bor", row); got != "Borek Fałęcki" {
		t.Error("kierunki:", got)
	}
	r.until("nieznany przystanek", func() bool { return strings.Contains(r.status("departures"), "Nie znam przystanku") })
}
