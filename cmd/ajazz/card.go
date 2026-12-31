package main

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/matbar87/ajazz-control-pi/internal/config"
	"github.com/matbar87/ajazz-control-pi/internal/core"
	"github.com/matbar87/ajazz-control-pi/internal/netcfg"
	"github.com/matbar87/ajazz-control-pi/internal/panel"
	"github.com/matbar87/ajazz-control-pi/internal/update"
)

// card zostawia na karcie plik z hasłem i opisem problemu. Bez działającego panelu
// i monitora nie ma innej drogi, żeby je poznać.
type card struct {
	boot   *update.Boot
	cfg    *config.Store
	engine *core.Engine
	net    *netcfg.Manager
	log    func() string
	pass   string
	last   string
}

const cardFile = "HASLO.txt"

func (c *card) run(ctx context.Context) {
	for _, d := range []time.Duration{40 * time.Second, 2 * time.Minute, 5 * time.Minute} {
		select {
		case <-ctx.Done():
			return
		case <-time.After(d):
		}
		c.update()
	}
}

// update zapisuje plik, dopóki nie ma hasła do konfiguratora albo panelu. Potem go usuwa.
func (c *card) update() {
	path := filepath.Join(c.boot.Dir, cardFile)
	_, err := os.Stat(path)
	there, attached := err == nil, c.engine.View().Panel
	if c.cfg.Get().Password != "" && attached != "" {
		if there {
			if err := c.boot.Drop(cardFile); err != nil {
				log.Printf("usuwanie %s: %v", cardFile, err)
			}
		}
		return
	}
	devs := panel.Devices()
	// Po starcie sam dziennik zmienia się ciągle, więc zapis powtarzamy tylko po istotnej zmianie.
	state := strings.Join(append(devs, attached, c.net.Status().Mode, c.net.Status().IP), "|")
	if there && state == c.last {
		return
	}
	if err := c.boot.Write(cardFile, []byte("\uFEFF"+strings.ReplaceAll(c.text(devs, attached), "\n", "\r\n"))); err != nil {
		log.Printf("zapis %s: %v", cardFile, err)
		return
	}
	c.last = state
}

func (c *card) text(devs []string, attached string) string {
	why := "Panel jest podłączony: " + attached + "."
	if attached == "" {
		why = "System widzi urządzenia USB, ale żadne nie działa jako panel. Prześlij ten plik autorowi systemu, bez wiersza z hasłem."
		if len(devs) == 0 {
			why = "Raspberry Pi nie widzi żadnego urządzenia USB. Sprawdź po kolei:\n" +
				"1. Panel musi być w porcie USB, a zasilacz w porcie PWR IN (bliżej rogu płytki).\n" +
				"   Po zamianie panel świeci logo, ale nie dostaje danych.\n" +
				"2. Przejściówka z micro USB musi być typu OTG.\n" +
				"3. Kabel panelu musi przesyłać dane. Kable do ładowania często tego nie robią."
		}
	}
	st := c.net.Status()
	return "Ajazz Control Pi " + version + "\n\n" +
		"Hasło: " + c.pass + "\n\n" +
		"Tym hasłem połączysz się z siecią " + netcfg.APName + ", a gdy panel nie działa, wpiszesz je też zamiast kodu z klawiszy.\n" +
		"Plik zniknie sam, gdy panel będzie działał i ustawisz hasło do konfiguratora.\n\n" +
		"== Panel ==\n" + why + "\n\n== Urządzenia USB ==\n" + strings.Join(devs, "\n") +
		"\n\n== Sieć ==\n" + strings.TrimSpace(strings.Join([]string{st.Mode, st.SSID, st.IP, st.Error}, " ")) +
		"\n\n== Dziennik ==\n" + strings.ReplaceAll(c.log(), c.pass, "********") +
		"\n== System ==\n" + kernelLog()
}

// kernelLog zwraca końcówkę dziennika jądra; są w nim błędy USB.
func kernelLog() string {
	b := make([]byte, 128<<10)
	n, err := syscall.Klogctl(3, b) // SYSLOG_ACTION_READ_ALL
	if err != nil {
		return err.Error()
	}
	s := string(b[:n])
	return s[max(0, len(s)-48<<10):]
}
