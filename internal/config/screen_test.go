package config

import (
	"fmt"
	"slices"
	"testing"
)

func TestAdapt(t *testing.T) {
	big := (&Screen{Kind: AKP153}).Shape()
	touch := (&Screen{Kind: GPIO, Model: "ws32b", Grid: "4x3"}).Shape()
	if touch.Rounds != 3 || touch.Main() != 12 || (&Screen{Kind: GPIO, Model: "ws35a", Grid: "4x3", Turn: 90}).Shape().Cols != 3 {
		t.Fatalf("kształt: %+v", touch)
	}
	for _, g := range Grids {
		for _, turn := range []int{0, 90} {
			s, seen := (&Screen{Kind: GPIO, Model: "ws32b", Grid: g, Turn: turn}).Shape(), map[int]bool{}
			for i := range Keys {
				n, c := s.Near(i), s.Corner(i)
				if n >= s.Main() || c >= s.Main() || n%s.Cols != i%3 || seen[c] {
					t.Errorf("%s %d: klawisz %d trafia na %d i %d", g, turn, i, n, c)
				}
				seen[c] = true
			}
		}
	}
	l := Default().Layout
	for i := range Keys {
		l.Pages[0].Keys[i] = &Key{Entity: fmt.Sprint("m:", i)}
	}
	l.Pages[0].Knobs[0] = &Control{}
	at := func(l Layout, page, key int) string {
		if k := l.Pages[page].Keys[key]; k != nil {
			return k.Entity
		}
		return ""
	}
	b := l.Adapt(Main, big)
	if err := b.Check(big); err != nil || at(b, 0, 2) != "m:2" || at(b, 0, 5) != "m:3" || at(b, 0, 15) != "core:clock" || b.Pages[0].Knobs[0] != nil || b.Knobs[2] != nil {
		t.Errorf("na większy: %v %+v", err, b.Pages[0])
	}
	l.Pages = append(l.Pages, Page{ID: "x", Name: "X", Keys: make([]*Key, Keys)})
	if b := l.Adapt(Main, big); at(b, 0, 10) != "core:nav" || at(b, 1, 14) != "core:nav" || at(b, 0, 2) != "m:2" {
		t.Error("bez klawiszy zmiany stron nie da się dojść do drugiej strony")
	}
	l.Pages = l.Pages[:1]
	if b.Saver.Keys[5].Entity != "weather:sky" {
		t.Errorf("wygaszacz: %+v", b.Saver.Keys)
	}
	// Obrót ekranu i z powrotem nie gubi własnego wygaszacza.
	lie, stand := Shape{Cols: 4, Rows: 3, Touch: true}, Shape{Cols: 3, Rows: 4, Touch: true}
	own := NewLayout(lie)
	for i := range own.Saver.Keys {
		own.Saver.Keys[i] = &Key{Entity: fmt.Sprint("s:", i)}
	}
	up := own.Adapt(lie, stand)
	if back := up.Adapt(stand, lie); up.Saver.Keys[3].Entity != "s:4" || !slices.EqualFunc(back.Saver.Keys, own.Saver.Keys, func(a, b *Key) bool { return a != nil && a.Entity == b.Entity }) {
		t.Errorf("wygaszacz po obrocie: %+v", up.Saver.Keys)
	}
	if x := own.Adapt(lie, Main); x.Saver.Keys[5].Entity != "s:6" {
		t.Errorf("wygaszacz na AKP03E: %+v", x.Saver.Keys)
	}
	for i := range big.Main() {
		b.Pages[0].Keys[i] = &Key{Entity: fmt.Sprint("m:", i)}
	}
	s := b.Adapt(big, Main)
	if err := s.Check(Main); err != nil || len(s.Pages) != 3 || at(s, 0, 5) != "m:5" || at(s, 1, 0) != "m:6" || at(s, 2, 2) != "m:14" || s.Pages[2].Parent != s.Pages[0].ID || s.Rounds[0] == nil {
		t.Errorf("na mniejszy: %v %+v", err, s.Pages)
	}
	if same := l.Adapt(Main, Main); at(same, 0, 3) != "m:3" || same.Pages[0].Knobs[0] == nil {
		t.Error("ten sam kształt")
	}
}

func TestScreens(t *testing.T) {
	s, _ := Open(t.TempDir())
	add := func(x Screen) error {
		return s.Update(func(c *Config) error { c.Screens = append(c.Screens, x); return nil })
	}
	page := Layout{Pages: []Page{{Name: "A"}}}
	for name, x := range map[string]Screen{
		"bez nazwy": {ID: "a", Kind: AKP153, Layout: page}, "zły model": {ID: "a", Name: "A", Kind: GPIO, Model: "x", Layout: page},
		"zły obrót": {ID: "a", Name: "A", Kind: GPIO, Model: "ws35a", Turn: 45, Layout: page}, "zły podział": {ID: "a", Name: "A", Kind: GPIO, Model: "ws35a", Grid: "9x9", Layout: page},
		"bez stron": {ID: "a", Name: "A", Kind: AKP153}, "zły rodzaj": {ID: "a", Name: "A", Kind: "x", Layout: page},
	} {
		if add(x) == nil {
			t.Error("przyjęto: " + name)
		}
	}
	if err := add(Screen{ID: "g", Name: "A", Kind: GPIO, Model: "ws35a", Layout: page}); err != nil {
		t.Fatal(err)
	}
	if add(Screen{ID: "g2", Name: "B", Kind: GPIO, Model: "ws32b", Layout: page}) == nil || add(Screen{ID: "g", Name: "B", Kind: AKP153, Layout: page}) == nil {
		t.Error("przyjęto drugi ekran na tym samym złączu albo ten sam identyfikator")
	}
	c := s.Get()
	if p, ok := c.Of("g"); !ok || p.Shape.Main() != 12 || len(p.Layout.Pages[0].Keys) != 12 || p.Layout.Saver == nil {
		t.Error("ekran bez dopasowanych klawiszy")
	}
}
