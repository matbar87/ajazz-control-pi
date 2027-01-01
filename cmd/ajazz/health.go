package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/core"
	"github.com/matbar87/klikaros/internal/lang"
	"github.com/matbar87/klikaros/internal/netcfg"
	"github.com/matbar87/klikaros/internal/update"
)

// health decyduje, czy próbnie uruchomiona wersja zostaje.
type health struct {
	data   string
	boot   *update.Boot
	engine *core.Engine
	net    *netcfg.Manager
	port   int
}

// before to stan sprzed aktualizacji. Nowa wersja musi umieć co najmniej tyle samo.
type before struct {
	Panel   bool   `json:"panel"`
	Online  bool   `json:"online"`
	Version string `json:"version"` // wersja, która miała się uruchomić
}

func (h *health) file() string { return filepath.Join(h.data, "przed-aktualizacja.json") }

func (h *health) now() before {
	return before{Version: h.boot.Previous(), Panel: h.engine.View().Panel != "", Online: h.net != nil && h.net.Status().Mode == "online"}
}

func (h *health) remember() {
	b, _ := json.Marshal(h.now())
	if err := config.WriteFile(h.file(), b); err != nil {
		log.Printf(lang.T("zapis stanu przed aktualizacją: %v"), err)
	}
}

// failed zwraca wersję, która po próbnym uruchomieniu się nie zatwierdziła.
func (h *health) failed() string {
	var b before
	if j, err := os.ReadFile(h.file()); err != nil || h.boot.Trial() || json.Unmarshal(j, &b) != nil || b.Version == version {
		return ""
	}
	return b.Version
}

// confirm zatwierdza wersję próbną po udanym sprawdzeniu albo wraca do poprzedniej.
func (h *health) confirm(ctx context.Context) {
	alive := func() { // odwołuje bezpiecznik z /etc/rcS
		if err := os.WriteFile("/run/ajazz-dziala", nil, 0o600); err != nil {
			log.Print(err)
		}
	}
	if !h.boot.Trial() {
		for ctx.Err() == nil && !h.web() {
			time.Sleep(time.Second)
		}
		alive()
		return
	}
	var want before
	if b, err := os.ReadFile(h.file()); err == nil {
		_ = json.Unmarshal(b, &want)
	}
	log.Printf(lang.T("wersja próbna: sprawdzam, czy działa (panel: %v, sieć: %v)"), want.Panel, want.Online)
	good := 0
	for end := time.Now().Add(4 * time.Minute); time.Now().Before(end) && ctx.Err() == nil; time.Sleep(3 * time.Second) {
		n := h.now()
		if (n.Panel || !want.Panel) && (n.Online || !want.Online) && h.web() {
			good++
		} else {
			good = 0
		}
		if good < 5 { // 15 sekund bez przerwy
			continue
		}
		if err := h.boot.Commit(); err != nil {
			log.Printf(lang.T("zatwierdzanie wersji: %v"), err)
			good = 0
			continue
		}
		alive()
		os.Remove(h.file())
		log.Printf(lang.T("wersja %s zatwierdzona"), version)
		return
	}
	if ctx.Err() != nil {
		return
	}
	log.Print(lang.T("wersja próbna nie działa poprawnie, wracam do poprzedniej"))
	time.Sleep(time.Second)
	if err := h.boot.Reboot(""); err != nil {
		log.Printf("restart: %v", err)
	}
}

func (h *health) web() bool {
	c := http.Client{Timeout: 5 * time.Second}
	r, err := c.Get(fmt.Sprintf("http://127.0.0.1:%d/api/session", h.port))
	if err != nil {
		return false
	}
	r.Body.Close()
	return r.StatusCode == 200
}

// watchdog uruchamia Raspberry Pi ponownie, gdy program przestanie odpowiadać.
func watchdog(ctx context.Context, e *core.Engine) {
	f, err := os.OpenFile("/dev/watchdog", os.O_WRONLY, 0)
	if err != nil {
		log.Printf("watchdog: %v", err)
		return
	}
	for ctx.Err() == nil {
		e.View() // zablokowany rdzeń zatrzyma to wywołanie, a wtedy zadziała watchdog
		if _, err := f.Write([]byte{0}); err != nil {
			log.Printf("watchdog: %v", err)
		}
		time.Sleep(4 * time.Second)
	}
	_, _ = f.Write([]byte("V")) // zwykłe zakończenie programu
	f.Close()
}
