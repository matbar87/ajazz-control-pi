// Program ajazz to całe oprogramowanie panelu: sterownik, strony, moduły i konfigurator.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	_ "time/tzdata"

	_ "golang.org/x/crypto/x509roots/fallback"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/core"
	"github.com/matbar87/klikaros/internal/lang"
	"github.com/matbar87/klikaros/internal/mdns"
	"github.com/matbar87/klikaros/internal/modules"
	"github.com/matbar87/klikaros/internal/netcfg"
	"github.com/matbar87/klikaros/internal/panel"
	"github.com/matbar87/klikaros/internal/render"
	"github.com/matbar87/klikaros/internal/update"
	"github.com/matbar87/klikaros/internal/web"
	builtin "github.com/matbar87/klikaros/modules"
)

// Ustawiane przy budowaniu.
var (
	version = "0.0.0"
	built   = "0" // sekundy od 1970, najwcześniejsza możliwa data
)

// hostname daje adres klikaros.local; do wersji 1.5 był to ajazz.local i też dalej działa.
const hostname, oldHostname = "klikaros", "ajazz"

func main() {
	data := flag.String("dane", "dane", "settings directory")
	boot := flag.String("boot", "/boot", "boot partition")
	port := flag.Int("port", 80, "configurator port")
	pi := flag.Bool("pi", false, "manage the network, clock and watchdog (only in the system image)")
	flag.Parse()

	logs := &ring{}
	log.SetFlags(log.Ltime)
	log.SetOutput(io.MultiWriter(os.Stdout, logs))
	log.Printf("KlikarOS %s", version)
	if t, err := strconv.ParseInt(built, 10, 64); err == nil && *pi && time.Now().Unix() < t {
		// Raspberry Pi nie ma zegara z baterią i zaczyna od 1970 roku.
		if err := syscall.Settimeofday(&syscall.Timeval{Sec: seconds(t)}); err != nil {
			log.Printf(lang.T("zegar: %v"), err)
		}
	}
	if err := run(*data, *boot, *port, *pi, logs); err != nil {
		log.Fatal(err)
	}
}

func run(data, bootDir string, port int, pi bool, logs *ring) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := os.MkdirAll(data, 0o700); err != nil {
		return err
	}
	lang.Set(lang.EN) // dla nowych ustawień; zapisane mają swój język
	cfg, err := config.Open(data)
	if cfg == nil {
		return err
	} else if err != nil {
		log.Printf(lang.T("ustawienia: %v"), err)
	}
	lang.Set(cfg.Get().Lang)
	render.Custom.Load(filepath.Join(data, "ikony"))
	engine := core.New(cfg)
	take := &takeovers{engine: engine, looks: map[string]*core.Looks{}}
	client := &http.Client{Transport: &http.Transport{
		DialContext:         (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
		TLSHandshakeTimeout: 15 * time.Second, MaxIdleConns: 10, MaxIdleConnsPerHost: 2, IdleConnTimeout: 30 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second, ForceAttemptHTTP2: true,
	}}
	upd, err := update.NewClient(client)
	if err != nil {
		return err
	}
	boot := update.NewBoot(bootDir)
	if err := boot.Clean(); err != nil {
		log.Printf(lang.T("sprzątanie po przerwanej aktualizacji: %v"), err)
	}
	boards := modules.NewBoards(port)
	mgr := &modules.Manager{Cfg: cfg, Engine: engine, Dir: filepath.Join(data, "moduly"),
		Host: &modules.Host{Client: client, MDNS: mdns.New(ctx, port, hostname, oldHostname), Boards: boards}}

	console := func(s string) {
		if f, err := os.OpenFile("/dev/tty1", os.O_WRONLY, 0); pi && err == nil {
			fmt.Fprintf(f, "\r\n%s\r\n", s)
			f.Close()
		} else if !pi {
			fmt.Println(s)
		}
	}
	h := &health{data: data, boot: boot, engine: engine, port: port}
	srv := &web.Server{Version: version, Hostname: hostname, Alias: oldHostname, Cfg: cfg, Engine: engine, Modules: mgr, Boards: boards, Client: upd, Boot: boot,
		Backup: &web.Backup{Cfg: cfg, Modules: mgr}, Log: logs.String, Takeover: take.set, Console: console, Prepare: h.remember, Failed: h.failed(),
		Restart: func() {
			mgr.StopAll()
			if !pi {
				stop()
			} else if err := boot.Reboot(""); err != nil {
				log.Printf("restart: %v", err)
			}
		}}

	engine.Dismiss = srv.Dismiss
	go engine.Run(ctx)
	go panels(ctx, engine)
	if pi {
		ready := make(chan struct{})
		var once sync.Once
		mgr.Ready = ready
		// Moduły ruszają, gdy jest sieć i dobra godzina; jeśli serwer czasu milczy, wystarczy sama sieć.
		start := func() { once.Do(func() { close(ready) }) }
		var ip atomic.Value
		n := netcfg.Init(&netcfg.Manager{Dir: data, Boot: bootDir, Hostname: hostname})
		n.OnChange = func(s netcfg.Status) {
			log.Printf(lang.T("sieć: %s %s %s %s"), s.Mode, s.SSID, s.IP, s.Error)
			if s.Mode == "setup" {
				p := s.Password
				take.set("sieć", &core.Looks{{State: "nav", Icon: "wifi", Label: netcfg.APName}, {State: "info", Icon: "key", Label: lang.T("Hasło:")},
					{State: "info", Big: p[:2]}, {State: "info", Big: p[2:4]}, {State: "info", Big: p[4:6]}, {State: "info", Big: p[6:]}})
				console(lang.T("Połącz telefon z siecią ") + netcfg.APName + lang.T(", hasło ") + p + lang.T(", potem otwórz http://") + netcfg.APIP)
			} else {
				take.set("sieć", nil)
			}
			if s.Mode == "online" {
				console(lang.T("Konfiguracja: http://") + hostname + lang.T(".local albo http://") + s.IP)
				if old := ip.Swap(s.IP); old == nil {
					time.AfterFunc(20*time.Second, start)
				} else if old != s.IP {
					mgr.Kick()
				}
			} else if ip.Load() != nil {
				ip.Store("") // po powrocie sieci warto od razu sprawdzić moduły
			}
		}
		srv.Net, h.net, srv.CardPass = n, n, n.Pass
		c := &card{boot: boot, cfg: cfg, engine: engine, net: n, log: logs.String, pass: n.Pass}
		n.Blind, srv.Diagnosis = c.blind, c.diagnosis
		go c.run(ctx)
		go n.Run(ctx)
		// Klawisze z godziną i datą od razu pokazują dobry czas.
		go netcfg.SyncTime(ctx, func() { log.Print(lang.T("zegar ustawiony")); engine.Reload(); start(); mgr.Kick() })
		go watchdog(ctx, engine)
		go h.confirm(ctx)
		go srv.AutoUpdate(ctx)
	}

	pkgs, err := modules.LoadDir(builtin.FS)
	if err != nil {
		return err
	}
	mgr.Init(pkgs)

	hs := &http.Server{Addr: fmt.Sprintf(":%d", port), Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 32 << 10}
	go func() { <-ctx.Done(); mgr.StopAll(); hs.Close() }()
	if err := hs.ListenAndServe(); ctx.Err() == nil {
		return err
	}
	return nil
}

// panels czeka na podłączenie panelu i oddaje go programowi.
func panels(ctx context.Context, e *core.Engine) {
	said := ""
	say := func(s string) {
		if s != said {
			said = s
			log.Print(s)
		}
	}
	for ctx.Err() == nil {
		found, err := panel.Find()
		if err != nil || len(found) == 0 {
			s := lang.T("panel: nie jest podłączony")
			if d := panel.Devices(); len(d) > 0 {
				s = lang.T("panel: nie rozpoznaję go wśród urządzeń USB: ") + strings.Join(d, "; ")
			}
			say(s)
			time.Sleep(time.Second)
			continue
		}
		f := found[max(slices.IndexFunc(found, func(f panel.Found) bool { return f.Known }), 0)]
		p, err := panel.Open(f)
		if err == nil {
			err = p.Init(e.Cfg.Get().Panel.Brightness)
			if err != nil {
				p.Close()
			}
		}
		if err != nil {
			say(fmt.Sprintf("panel: %v", err))
			time.Sleep(2 * time.Second)
			continue
		}
		said = ""
		log.Printf(lang.T("panel: podłączony, %04x:%04x, %s, wersja %q, pakiet %d B, pobór do %s"), f.Rev.VID, f.Rev.PID, f.Rev.Name, p.Firmware(), f.Rev.Packet, f.MaxPower)
		e.Attach(p)
		log.Print(lang.T("panel: odłączony"))
	}
}

// takeovers wybiera, który komunikat zajmuje panel, gdy jest ich kilka.
type takeovers struct {
	mu     sync.Mutex
	engine *core.Engine
	looks  map[string]*core.Looks
}

func (t *takeovers) set(who string, l *core.Looks) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.looks[who] = l
	for _, k := range []string{"aktualizacja", "sieć", "start", "kod"} {
		if t.looks[k] != nil {
			t.engine.Takeover(t.looks[k])
			return
		}
	}
	t.engine.Takeover(nil)
}

// ring pamięta ostatnie wiersze dziennika. Dziennik nie trafia na kartę SD.
type ring struct {
	mu sync.Mutex
	b  []byte
}

func (r *ring) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.b = append(r.b, p...)
	if len(r.b) > 128<<10 {
		s := string(r.b[len(r.b)-64<<10:])
		_, s, _ = strings.Cut(s, "\n")
		r.b = []byte(s)
	}
	return len(p), nil
}

func (r *ring) String() string { r.mu.Lock(); defer r.mu.Unlock(); return string(r.b) }
