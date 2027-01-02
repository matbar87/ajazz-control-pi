package modules

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/dop251/goja"

	"github.com/matbar87/klikaros/internal/core"
	"github.com/matbar87/klikaros/internal/lang"
)

// lanTLS obsługuje urządzenia domowe: mają własne certyfikaty, a starsze telewizory i mostki także stare szyfry.
// Połączenie i tak nie wychodzi z domu.
var lanTLS = &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS10, CipherSuites: func() (ids []uint16) {
	for _, c := range append(tls.CipherSuites(), tls.InsecureCipherSuites()...) {
		ids = append(ids, c.ID)
	}
	return ids
}()}

var lanHTTP = &http.Transport{TLSClientConfig: lanTLS, DialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
	TLSHandshakeTimeout: 10 * time.Second, MaxIdleConns: 20, MaxIdleConnsPerHost: 1, IdleConnTimeout: 20 * time.Second}

// router wysyła zapytania do sieci domowej osobną drogą niż do internetu.
type router struct{ web http.RoundTripper }

func (t router) RoundTrip(r *http.Request) (*http.Response, error) {
	if ip, err := netip.ParseAddr(r.URL.Hostname()); err == nil && atHome(ip) {
		return lanHTTP.RoundTrip(r)
	}
	if t.web == nil {
		return http.DefaultTransport.RoundTrip(r)
	}
	return t.web.RoundTrip(r)
}

// atHome mówi, czy adres należy do sieci domowej.
func atHome(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsMulticast() || ip == netip.AddrFrom4([4]byte{255, 255, 255, 255})
}

var urlRE = regexp.MustCompile(`(?i)https?://[^\s|"'<>]+`)

// ownHosts zbiera serwery z adresów, które użytkownik wpisał w ustawieniach modułu.
func ownHosts(settings map[string]any) map[string]bool {
	out := map[string]bool{}
	for _, v := range settings {
		s, _ := v.(string)
		for _, a := range urlRE.FindAllString(s, -1) {
			if u, err := url.Parse(a); err == nil && u.Hostname() != "" {
				out[strings.ToLower(u.Hostname())] = true
			}
		}
	}
	return out
}

// arp czyta adres MAC urządzenia, z którym przed chwilą była próba połączenia.
func arp(ip string) string {
	for _, d := range neighbours() {
		if d.IP == ip {
			return d.MAC
		}
	}
	return ""
}

// alive sprawdza, czy komputer działa: „up” odpowiada, „silent” jest w sieci, ale zapora milczy, „down” nie ma go.
func (r *Runtime) alive(host string) goja.Value {
	r.throw(r.allowLAN(host))
	return r.async(func() (func() any, error) {
		ctx, cancel := context.WithTimeout(r.ctx, 4*time.Second)
		defer cancel()
		ports := []int{445, 22, 3389, 80}
		ch := make(chan bool, len(ports))
		for _, p := range ports {
			go func() {
				c, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(p)))
				if err == nil {
					c.Close()
				}
				ch <- err == nil || errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET)
			}()
		}
		state := "down"
		for range ports {
			if <-ch {
				state = "up"
				break
			}
		}
		mac := arp(host)
		if state == "down" && mac != "" {
			state = "silent"
		}
		return func() any { return map[string]any{"state": state, "mac": mac} }, nil
	})
}

// Device to ktoś w domowej sieci.
type Device struct {
	IP   string `json:"ip"`
	MAC  string `json:"mac"`
	Name string `json:"name"` // nazwa, pod którą zna go router; zwykle jej nie ma
}

// devices zwraca wszystko, co odpowiada w domowej sieci, także telefony, które nie przyjmują żadnych połączeń.
func (r *Runtime) devices() goja.Value {
	r.throw(r.needLAN())
	return r.async(func() (func() any, error) {
		own := homeNets()
		c, err := net.ListenPacket("udp4", ":0")
		if err != nil {
			return nil, simplify(err)
		}
		defer c.Close()
		for range 2 { // uśpiony telefon słucha co chwilę, a wpis po kimś, kto wyszedł, musi zdążyć zniknąć
			for _, a := range own {
				for i := 1; i < 255; i++ {
					b := a.As4()
					if b[3] = byte(i); netip.AddrFrom4(b) != a {
						_, _ = c.WriteTo([]byte{0}, net.UDPAddrFromAddrPort(netip.AddrPortFrom(netip.AddrFrom4(b), 9)))
					}
				}
			}
			select {
			case <-time.After(sweepWait):
			case <-r.ctx.Done():
				return nil, context.Cause(r.ctx)
			}
		}
		list := neighbours()
		ctx, cancel := context.WithTimeout(r.ctx, 2*time.Second)
		defer cancel()
		var wg sync.WaitGroup
		for i := range list {
			wg.Go(func() {
				if n, err := net.DefaultResolver.LookupAddr(ctx, list[i].IP); err == nil && len(n) > 0 {
					list[i].Name, _, _ = strings.Cut(n[0], ".")
				}
			})
		}
		wg.Wait()
		return func() any { return list }, nil
	})
}

var sweepWait = 5 * time.Second

// neighbours czyta, kto ostatnio odpowiedział. Testy to podmieniają.
var neighbours = func() []Device {
	out := []Device{}
	b, _ := os.ReadFile("/proc/net/arp")
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) >= 4 && f[2] != "0x0" && f[3] != "00:00:00:00:00:00" && strings.Contains(f[3], ":") {
			out = append(out, Device{IP: f[0], MAC: f[3]})
		}
	}
	return out
}

// gateway to adres routera albo pusty tekst, gdy panel nie jest w sieci.
func (r *Runtime) gateway() string {
	r.throw(r.needLAN())
	b, _ := os.ReadFile("/proc/net/route")
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) > 3 && f[1] == "00000000" {
			if v, err := strconv.ParseUint(f[2], 16, 32); err == nil && v != 0 {
				return netip.AddrFrom4([4]byte{byte(v), byte(v >> 8), byte(v >> 16), byte(v >> 24)}).String()
			}
		}
	}
	return ""
}

// addresses podaje adresy panelu w domowej sieci.
func (r *Runtime) addresses() []string {
	r.throw(r.needLAN())
	out := []string{}
	for _, ip := range homeNets() {
		out = append(out, ip.String())
	}
	return out
}

// homeNets podaje sieci, w których szuka scan. Testy ją podmieniają.
var homeNets = func() (out []netip.Addr) {
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok {
			if ip, ok := netip.AddrFromSlice(n.IP); ok && ip.Unmap().Is4() && ip.Unmap().IsPrivate() {
				out = append(out, ip.Unmap())
			}
		}
	}
	return out
}

// scan zwraca adresy z sieci domowej, które przyjmują połączenia na podanym porcie.
func (r *Runtime) scan(port int) goja.Value {
	r.throw(r.needLAN())
	return r.async(func() (func() any, error) {
		var mu sync.Mutex
		var wg sync.WaitGroup
		found := []string{}
		slots := make(chan bool, 64)
		for _, own := range homeNets() {
			for i := 1; i < 255; i++ {
				b := own.As4()
				b[3] = byte(i)
				ip := netip.AddrFrom4(b)
				if ip == own {
					continue
				}
				wg.Add(1)
				slots <- true
				go func() {
					defer func() { <-slots; wg.Done() }()
					ctx, cancel := context.WithTimeout(r.ctx, 1500*time.Millisecond)
					defer cancel()
					c, err := (&net.Dialer{}).DialContext(ctx, "tcp4", netip.AddrPortFrom(ip, uint16(port)).String())
					if err != nil {
						return
					}
					c.Close()
					mu.Lock()
					found = append(found, ip.String())
					mu.Unlock()
				}()
			}
		}
		wg.Wait()
		return func() any { return found }, nil
	})
}

// Player to głośnik albo ekran z innego modułu, na którym można coś włączyć.
type Player struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	State string `json:"state"`
	Media string `json:"media"` // adres, który gra na zlecenie innego modułu
}

// Media opisuje nagranie albo stację radiową.
type Media struct {
	URL   string `json:"url"`
	Type  string `json:"type"`
	Title string `json:"title"`
}

// Players łączy moduły, które coś odtwarzają, z tymi, które wskazują, co odtworzyć.
type Players interface {
	Players() []Player
	Play(ctx context.Context, id string, m Media) error
	Do(ctx context.Context, id, action string) error
}

func (r *Runtime) bindPlayers() {
	check := func() {
		if !r.pkg.Manifest.Permissions.Players {
			r.throw(errors.New(lang.T("moduł nie ma zgody na sterowanie głośnikami")))
		}
	}
	run := func(f func(context.Context) error) goja.Value {
		return r.async(func() (func() any, error) {
			ctx, cancel := context.WithTimeout(r.ctx, 20*time.Second)
			defer cancel()
			return func() any { return nil }, f(ctx)
		})
	}
	_ = r.vm.Set("players", map[string]any{
		"list": func() []Player { check(); return r.host.Players.Players() },
		"play": func(id string, m Media) goja.Value {
			check()
			return run(func(ctx context.Context) error { return r.host.Players.Play(ctx, id, m) })
		},
		"action": func(id, what string) goja.Value {
			check()
			return run(func(ctx context.Context) error { return r.host.Players.Do(ctx, id, what) })
		},
	})
}

// Play włącza nagranie na głośniku lub ekranie.
func (r *Runtime) Play(ctx context.Context, id string, m Media) error {
	_, err := r.call(ctx, "play", id, m)
	return err
}

// Players zwraca głośniki i ekrany wszystkich modułów.
func (m *Manager) Players() []Player {
	out := []Player{}
	for _, x := range m.Engine.Entities() {
		if x.Plays {
			out = append(out, Player{x.ID, x.Name, x.State, x.Media})
		}
	}
	return out
}

// player znajduje moduł, do którego należy głośnik.
func (m *Manager) player(id string) (*Runtime, string, error) {
	mod, name, _ := strings.Cut(id, ":")
	if slices.ContainsFunc(m.Engine.Entities(), func(x core.Entity) bool { return x.ID == id && x.Plays }) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if e := m.mod[mod]; e != nil && e.run != nil {
			return e.run, name, nil
		}
	}
	return nil, "", errors.New(lang.T("głośnik jest niedostępny"))
}

func (m *Manager) Play(ctx context.Context, id string, x Media) error {
	r, name, err := m.player(id)
	if err != nil {
		return err
	}
	return r.Play(ctx, name, x)
}

func (m *Manager) Do(ctx context.Context, id, action string) error {
	r, name, err := m.player(id)
	if err != nil {
		return err
	}
	return r.Action(ctx, name, action, "")
}
