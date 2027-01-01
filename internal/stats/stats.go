// Package stats mierzy zużycie Raspberry Pi: procesor, pamięć, miejsce na karcie i temperaturę. Wszystko trzyma w pamięci.
package stats

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Kolejność pomiarów w próbce.
const (
	CPU = iota
	RAM
	Disk
	Temp
	kinds
)

const (
	every   = 5 * time.Second
	minutes = 24 * 60 // tyle minut wstecz pamięta
	points  = 288     // najwięcej tyle punktów dostaje przeglądarka
	none    = -1      // nie dało się zmierzyć
)

type sample [kinds]float64

// Log pamięta największe wartości z każdej minuty ostatniej doby. Liczy minuty sam, bo zegar po starcie się przestawia.
type Log struct {
	root, data string // początek ścieżek /proc i /sys oraz katalog z ustawieniami

	mu         sync.Mutex
	rows       []sample
	now, top   sample // ostatni pomiar i największe w bieżącej minucie
	n          int    // pomiary w bieżącej minucie
	busy, all  uint64 // liczniki procesora z poprzedniego pomiaru
	memTotal   uint64 // bajty
	memUsed    uint64
	diskTotal  uint64
	diskUsed   uint64
	uptime     float64
	everything bool // jest już pierwszy pomiar
}

func New(data string) *Log { return &Log{root: "/", data: data} }

func (l *Log) Run(ctx context.Context) {
	t := time.NewTicker(every)
	defer t.Stop()
	l.read() // początek dla liczników procesora
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			l.add(l.read())
		}
	}
}

func (l *Log) file(p string) string {
	b, _ := os.ReadFile(filepath.Join(l.root, p))
	return string(b)
}

func share(part, all uint64) float64 {
	if all == 0 {
		return none
	}
	return 100 * float64(part) / float64(all)
}

func (l *Log) read() sample {
	s := sample{none, none, none, none}
	l.mu.Lock()
	defer l.mu.Unlock()

	var c [8]uint64 // user nice system idle iowait irq softirq steal
	if n, _ := fmt.Sscanf(l.file("proc/stat"), "cpu %d %d %d %d %d %d %d %d", &c[0], &c[1], &c[2], &c[3], &c[4], &c[5], &c[6], &c[7]); n >= 4 {
		var all uint64
		for _, v := range c {
			all += v
		}
		busy := all - c[3] - c[4]
		if l.all > 0 && all > l.all && busy >= l.busy {
			s[CPU] = share(busy-l.busy, all-l.all)
		}
		l.busy, l.all = busy, all
	}

	mem := map[string]uint64{}
	for _, line := range strings.Split(l.file("proc/meminfo"), "\n") {
		var v uint64
		name, rest, _ := strings.Cut(line, ":")
		if n, _ := fmt.Sscan(rest, &v); n == 1 {
			mem[name] = v << 10
		}
	}
	if free, ok := mem["MemAvailable"]; ok && free <= mem["MemTotal"] {
		l.memTotal, l.memUsed = mem["MemTotal"], mem["MemTotal"]-free
		s[RAM] = share(l.memUsed, l.memTotal)
	}

	var fs syscall.Statfs_t
	if syscall.Statfs(l.data, &fs) == nil && fs.Blocks > 0 {
		used := fs.Blocks - fs.Bfree
		l.diskUsed, l.diskTotal = used*uint64(fs.Bsize), (used+fs.Bavail)*uint64(fs.Bsize) // bez miejsca zarezerwowanego dla systemu
		s[Disk] = share(l.diskUsed, l.diskTotal)
	}

	var milli float64
	if n, _ := fmt.Sscan(l.file("sys/class/thermal/thermal_zone0/temp"), &milli); n == 1 {
		s[Temp] = milli / 1000
	}
	_, _ = fmt.Sscan(l.file("proc/uptime"), &l.uptime)
	return s
}

func (l *Log) add(s sample) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.n == 0 {
		l.top = s
	}
	for i := range s {
		l.top[i] = max(l.top[i], s[i])
	}
	l.now, l.everything = s, true
	if l.n++; l.n < int(time.Minute/every) {
		return
	}
	l.n = 0
	if l.rows = append(l.rows, l.top); len(l.rows) > minutes {
		l.rows = l.rows[len(l.rows)-minutes:]
	}
}

// Series to jeden wykres. Ostatni punkt jest z teraz, a każdy poprzedni jest o Step minut starszy.
type Series struct {
	Now    float64   `json:"now"`
	Used   uint64    `json:"used,omitempty"`  // bajty
	Total  uint64    `json:"total,omitempty"` // bajty
	Points []float64 `json:"points"`
}

type View struct {
	Uptime int     `json:"uptime"` // sekundy
	Step   int     `json:"step"`   // minuty
	CPU    *Series `json:"cpu,omitempty"`
	RAM    *Series `json:"ram,omitempty"`
	Disk   *Series `json:"disk,omitempty"`
	Temp   *Series `json:"temp,omitempty"`
}

func round(v float64) float64 { return math.Round(v*10) / 10 }

// View zmniejsza liczbę punktów tak, żeby żadna największa wartość nie zginęła.
func (l *Log) View() View {
	l.mu.Lock()
	defer l.mu.Unlock()
	rows := l.rows
	if l.n > 0 {
		rows = append(rows[:len(rows):len(rows)], l.top)
	}
	v := View{Uptime: int(l.uptime), Step: max(1, (len(rows)+points-1)/points)}
	if !l.everything {
		return v
	}
	series := func(kind int, used, total uint64) *Series {
		if l.now[kind] == none {
			return nil
		}
		s := &Series{Now: round(l.now[kind]), Used: used, Total: total}
		for end := len(rows); end > 0; end -= v.Step {
			top := float64(none)
			for _, r := range rows[max(end-v.Step, 0):end] {
				top = max(top, r[kind])
			}
			s.Points = append(s.Points, round(top))
		}
		for i, j := 0, len(s.Points)-1; i < j; i, j = i+1, j-1 {
			s.Points[i], s.Points[j] = s.Points[j], s.Points[i]
		}
		return s
	}
	v.CPU, v.RAM, v.Disk, v.Temp = series(CPU, 0, 0), series(RAM, l.memUsed, l.memTotal), series(Disk, l.diskUsed, l.diskTotal), series(Temp, 0, 0)
	return v
}
