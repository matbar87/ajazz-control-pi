package stats

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/matbar87/klikaros/internal/lang"
)

// Card pilnuje karty pamięci. System działa w RAM, więc po jej awarii nic nie widać, a ustawienia przestają się zapisywać.
type Card struct {
	dir      string
	kernel   func() string
	seen     []string // ostatnio widziane błędy jądra
	broken   atomic.Bool
	missing  bool // system wystartował bez partycji z ustawieniami, więc zapisuje je tylko w pamięci
	OnChange func()
}

func NewCard(data string) *Card {
	_, err := os.Stat("/run/bez-karty") // zostawia go rcS
	return &Card{dir: data, kernel: kernelLog, missing: err == nil}
}

// Broken mówi, że na karcie nie da się nic zapisać.
func (c *Card) Broken() bool { return c.missing || c.broken.Load() }

func (c *Card) Run(ctx context.Context) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		c.check()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// check próbuje zapisu dopiero wtedy, gdy jądro zgłosiło błąd, bo ciągłe próby zużywałyby kartę.
func (c *Card) check() {
	now, fresh := cardErrors(c.kernel()), []string(nil)
	for _, l := range now {
		if !slices.Contains(c.seen, l) {
			fresh = append(fresh, l)
		}
	}
	c.seen = now
	was := c.broken.Load()
	if len(fresh) == 0 && !was {
		return
	}
	if !was { // najwięcej mówią pierwsze, następne tylko się powtarzają
		for _, l := range fresh[:min(len(fresh), 6)] {
			log.Print(l)
		}
	}
	err := probe(c.dir)
	if (err != nil) == was {
		return
	}
	c.broken.Store(err != nil)
	if err != nil {
		log.Printf(lang.T("karta pamięci nie działa: %v"), err)
	} else {
		log.Print(lang.T("karta pamięci znów działa"))
	}
	if c.OnChange != nil {
		c.OnChange()
	}
}

func probe(dir string) error {
	name := filepath.Join(dir, ".proba")
	f, err := os.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer os.Remove(name)
	_, err = f.WriteString("1")
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	return err
}

func kernelLog() string {
	const readAll = 3
	buf := make([]byte, 256<<10)
	n, err := syscall.Klogctl(readAll, buf)
	if err != nil {
		return ""
	}
	return string(buf[:n])
}

// cardErrors wybiera z komunikatów jądra błędy karty i jej systemów plików.
func cardErrors(text string) (out []string) {
	has := func(s string, words ...string) bool {
		return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(s, w) })
	}
	for _, l := range strings.Split(text, "\n") {
		s := strings.ToLower(l)
		if has(s, "mmc", "sdhost", "ext4-fs", "fat-fs", "jbd2", "buffer i/o") && has(s, "error", "removed", "timeout", "timed out", "timer expired", "abort", "remounting", "fail") && !has(s, "mounted filesystem", "errors=") {
			if _, rest, ok := strings.Cut(l, ">"); ok && strings.HasPrefix(l, "<") { // numer ważności
				l = rest
			}
			out = append(out, l)
		}
	}
	return out
}
