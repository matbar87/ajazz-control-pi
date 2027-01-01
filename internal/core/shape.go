package core

import (
	"image"
	"image/draw"
	"slices"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/lang"
	"github.com/matbar87/klikaros/internal/panel"
	"github.com/matbar87/klikaros/internal/render"
)

// Ekrany mają różną liczbę klawiszy. Komunikaty powstają zawsze na sześć, a tu trafiają na właściwe miejsca.

// fill rozkłada opisy na klawiszach całego ekranu; reszta jest pusta.
func (e *Engine) fill(at map[int]render.Look) []render.Look {
	out := make([]render.Look, e.shape.Keys())
	for i := range out {
		l, ok := at[i]
		if !ok || l.State == "" && l == (render.Look{}) {
			l.State = "empty"
		}
		if l.Theme == "" && ok {
			l.Theme = e.pcfg.Theme
		}
		out[i] = l
	}
	return out
}

// near kładzie komunikat w lewym górnym rogu, w zwartym bloku, bo okładka zajmuje cztery sąsiednie klawisze.
func (e *Engine) near(o Looks) []render.Look { return e.place(o, e.shape.Near) }

// corner rozsuwa komunikat tak, żeby „Wróć” i „Dalej” były zawsze w dolnych rogach.
func (e *Engine) corner(o Looks) []render.Look { return e.place(o, e.shape.Corner) }

func (e *Engine) place(o Looks, at func(int) int) []render.Look {
	if e.shape.Keys() == config.Keys {
		return slices.Clone(o[:])
	}
	m := map[int]render.Look{}
	for i, l := range o {
		m[at(i)] = l
	}
	return e.fill(m)
}

// keyAt to klawisz bieżącej strony. Pusty ekranik z boku pokazuje to samo co na pierwszej stronie.
func (e *Engine) keyAt(i int) *config.Key {
	pages := e.layout.Pages
	if k := pages[e.page].Keys[i]; k != nil || i < e.shape.Main() {
		return k
	}
	return pages[0].Keys[i]
}

// plain mówi, że ekran ma tylko klawisze, więc wszystko trzeba umieć zrobić nimi.
func (e *Engine) plain() bool { return e.shape.Knobs == 0 }

// ImageAuto mówi, że wielkość obrazka dobiera sterownik.
func (e *Engine) ImageAuto(p config.Panel) bool { return p.ImageSize == 0 }

// update zmienia ustawienia tego ekranu.
func (e *Engine) update(f func(config.Part) error) error {
	return e.Cfg.Update(func(c *config.Config) error {
		p, ok := c.Of(e.ID)
		if !ok {
			return lang.Err("nie ma takiego ekranu")
		}
		return f(p)
	})
}

// cell to miejsce klawisza na ekranie dotykowym, razem z odstępem.
func cell(size image.Point, s config.Shape, i int) image.Rectangle {
	c, r := i%s.Cols, i/s.Cols
	return image.Rect(c*size.X/s.Cols, r*size.Y/s.Rows, (c+1)*size.X/s.Cols, (r+1)*size.Y/s.Rows)
}

// spread rysuje klawisze na ekranie, który przyjmuje dowolne fragmenty; wołane tylko z draw.
func (e *Engine) spread(c panel.Canvas, s config.Shape, p config.Panel, want, had []render.Look, fresh bool) error {
	all := image.Rectangle{Max: c.Size()}
	if e.canvas == nil || fresh || e.canvas.Rect != all {
		e.canvas, fresh = image.NewRGBA(all), true
		draw.Draw(e.canvas, all, image.Black, image.Point{}, draw.Src)
	}
	var parts []image.Rectangle
	for i := range s.Main() {
		if i >= len(want) || !fresh && i < len(had) && sameLook(had[i], want[i]) {
			continue
		}
		at := cell(all.Max, s, i)
		render.Tile(e.canvas, at, want[i], p.IconSize)
		parts = append(parts, at)
	}
	if fresh {
		parts = []image.Rectangle{all}
	}
	if len(parts) == 0 {
		return nil
	}
	return c.Draw(e.canvas, parts)
}
