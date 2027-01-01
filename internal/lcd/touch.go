package lcd

import (
	"errors"
	"image"
	"math"
	"slices"
	"time"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/lang"
	"github.com/matbar87/klikaros/internal/panel"
)

// point to miejsce na ekranie, od 0 do 1.
type point struct{ x, y float64 }

// apply przelicza odczyt z układu dotyku na miejsce na leżącym ekranie.
func apply(m [6]float64, x, y int) point {
	fx, fy := float64(x), float64(y)
	return point{m[0]*fx + m[1]*fy + m[2], m[3]*fx + m[4]*fy + m[5]}
}

// turned obraca miejsce razem z obrazem, a back robi odwrotnie.
func (p point) turned(turn int) point {
	switch turn {
	case 90:
		return point{1 - p.y, p.x}
	case 180:
		return point{1 - p.x, 1 - p.y}
	case 270:
		return point{p.y, 1 - p.x}
	}
	return p
}

func (p point) back(turn int) point { return p.turned((360 - turn) % 360) }

func (p point) key(s config.Shape) int {
	cell := func(v float64, n int) int { return min(max(int(v*float64(n)), 0), n-1) }
	return cell(p.y, s.Rows)*s.Cols + cell(p.x, s.Cols)
}

// solve dobiera przeliczenie do dotkniętych krzyżyków metodą najmniejszych kwadratów.
func solve(raw []image.Point, want []point) ([6]float64, error) {
	var out [6]float64
	bad := errors.New(lang.T("dotyk się nie zgadza, ustaw go jeszcze raz"))
	var a [3][5]float64 // układ równań: trzy niewiadome i dwie prawe strony
	for i, r := range raw {
		v := [3]float64{float64(r.X) / 4096, float64(r.Y) / 4096, 1}
		for j := range 3 {
			for k := range 3 {
				a[j][k] += v[j] * v[k]
			}
			a[j][3] += v[j] * want[i].x
			a[j][4] += v[j] * want[i].y
		}
	}
	for i := range 3 {
		p := i
		for j := i; j < 3; j++ {
			if math.Abs(a[j][i]) > math.Abs(a[p][i]) {
				p = j
			}
		}
		a[i], a[p] = a[p], a[i]
		if math.Abs(a[i][i]) < 1e-4 {
			return out, bad
		}
		for j := range 3 {
			if k := a[j][i] / a[i][i]; j != i {
				for n := i; n < 5; n++ {
					a[j][n] -= k * a[i][n]
				}
			}
		}
	}
	for i := range 3 {
		scale := 4096.0
		if i == 2 {
			scale = 1
		}
		out[i], out[i+3] = a[i][3]/a[i][i]/scale, a[i][4]/a[i][i]/scale
	}
	for i, r := range raw {
		if p := apply(out, r.X, r.Y); math.Hypot(p.x-want[i].x, p.y-want[i].y) > 0.06 {
			return out, bad
		}
	}
	return out, nil
}

const (
	swipeMin  = 0.16 // taka część szerokości albo wysokości to już przesunięcie, a nie drgnięcie palca
	pressTime = 180 * time.Millisecond
)

// finger rozpoznaje naciśnięcie, przytrzymanie i przesunięcie. Zwykłe naciśnięcie działa dopiero po podniesieniu palca,
// bo wcześniej nie wiadomo, czy to nie przesunięcie.
type finger struct {
	shape   config.Shape
	down    bool
	start   point
	last    point
	since   time.Time
	pressed bool // panel już wie o naciśnięciu, więc trzeba zgłosić puszczenie
	done    bool // przesunięcie już zgłoszone
}

func (f *finger) move(p point, now time.Time) []panel.Event {
	if !f.down {
		*f = finger{shape: f.shape, down: true, start: p, last: p, since: now}
		return nil
	}
	f.last = p
	dx, dy := p.x-f.start.x, p.y-f.start.y
	switch {
	case f.done || f.pressed:
	case math.Abs(dx) >= swipeMin && math.Abs(dx) > 1.5*math.Abs(dy):
		f.done = true
		return []panel.Event{{Kind: panel.Swipe, Delta: sign(-dx)}} // palec w lewo odsłania następną stronę
	case math.Abs(dy) >= 1.3*swipeMin && math.Abs(dy) > 1.5*math.Abs(dx):
		f.done = true
		return []panel.Event{{Kind: panel.Swipe, Index: 1, Delta: sign(-dy)}}
	case now.Sub(f.since) >= pressTime && math.Hypot(dx, dy) < swipeMin/2:
		f.pressed = true
		return []panel.Event{{Kind: panel.Key, Index: f.start.key(f.shape), Down: true}}
	}
	return nil
}

func (f *finger) up() []panel.Event {
	if !f.down {
		return nil
	}
	f.down = false
	e := panel.Event{Kind: panel.Key, Index: f.start.key(f.shape)}
	switch {
	case f.pressed:
		return []panel.Event{e}
	case f.done || math.Hypot(f.last.x-f.start.x, f.last.y-f.start.y) >= swipeMin:
		return nil
	}
	d := e
	d.Down = true
	return []panel.Event{d, e}
}

func sign(v float64) int {
	if v < 0 {
		return -1
	}
	return 1
}

// median odrzuca pojedyncze złe odczyty.
func median(v []int) int { slices.Sort(v); return v[len(v)/2] }
