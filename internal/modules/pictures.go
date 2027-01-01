package modules

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"time"

	"github.com/matbar87/klikaros/internal/lang"
	"github.com/matbar87/klikaros/internal/render"
)

const (
	pictureLimit = 4 << 20
	pictureQueue = 8 // przy szybkim kręceniu liczą się ostatnio pokazane okładki
)

// pictures pobiera okładki wskazane przez moduły, najnowsze najpierw.
type pictures struct {
	mu      sync.Mutex
	want    []request
	now     map[string]bool
	failed  map[string]time.Time
	workers int
}

type request struct{ module, url string }

// Picture zwraca nazwę okładki, jeśli jest już pobrana, a jeśli nie, zaczyna ją pobierać.
func (m *Manager) Picture(module, addr string) string {
	if addr == "" {
		return ""
	}
	if n, ok := render.Covers.Get(addr); ok {
		return n
	}
	p := &m.art
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.now[addr] || time.Since(p.failed[addr]) < 5*time.Minute {
		return ""
	}
	r := request{module, addr}
	p.want = append(slices.DeleteFunc(p.want, func(x request) bool { return x == r }), r)
	if len(p.want) > pictureQueue {
		p.want = p.want[1:]
	}
	if p.workers < 2 {
		p.workers++
		go m.pictureWorker()
	}
	return ""
}

func (m *Manager) pictureWorker() {
	p := &m.art
	for {
		p.mu.Lock()
		if len(p.want) == 0 {
			p.workers--
			p.mu.Unlock()
			return
		}
		r := p.want[len(p.want)-1]
		p.want = p.want[:len(p.want)-1]
		if p.now == nil {
			p.now, p.failed = map[string]bool{}, map[string]time.Time{}
		}
		p.now[r.url] = true
		p.mu.Unlock()

		err := m.loadPicture(r)

		p.mu.Lock()
		delete(p.now, r.url)
		delete(p.failed, r.url)
		if err != nil {
			if len(p.failed) > 200 {
				clear(p.failed)
			}
			p.failed[r.url] = time.Now()
		}
		p.mu.Unlock()
		if err != nil {
			log.Printf(lang.T("moduł %s: okładka: %v"), r.module, err)
		} else {
			m.Engine.Touch()
		}
	}
}

func (m *Manager) loadPicture(r request) error {
	if m.Remote != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		b, err := m.Remote(ctx, r.module, r.url)
		if err != nil {
			return err
		}
		return render.Covers.Add(r.url, b)
	}
	m.mu.Lock()
	var run *Runtime
	if e := m.mod[r.module]; e != nil {
		run = e.run
	}
	m.mu.Unlock()
	if run == nil {
		return errors.New(lang.T("moduł nie działa"))
	}
	u, err := url.Parse(r.url)
	if err == nil {
		err = run.allowURL(u)
	}
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(run.ctx, 15*time.Second)
	defer cancel()
	q, err := http.NewRequestWithContext(ctx, "GET", r.url, nil)
	if err != nil {
		return err
	}
	resp, b, err := run.fetch(q, pictureLimit)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf(lang.T("serwer odpowiedział kodem %d"), resp.StatusCode)
	}
	return render.Covers.Add(r.url, b)
}
