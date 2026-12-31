package render

import (
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"sort"
	"testing"
)

// TestSheet rysuje wszystkie ikony i typowe klawisze. Z SHEET=plik.png zapisuje arkusz do obejrzenia.
func TestSheet(t *testing.T) {
	var looks []Look
	names := make([]string, 0, len(Icons))
	for n := range Icons {
		names = append(names, n)
	}
	sort.Strings(names)
	for i, n := range names {
		looks = append(looks, Look{Icon: n, Label: n, State: []string{"on", "off", "info", "nav"}[i%4]})
	}
	looks = append(looks,
		Look{Icon: "kettle", Label: "Czajnik", State: "offline"}, Look{Big: "40%", Label: "Taśma", State: "on"},
		Look{Big: "−12°", Label: "Odczuwalna", State: "info"}, Look{Big: "8", State: "nav"},
		Look{Label: "Łazienka górna", Icon: "lamp", State: "off"}, Look{Bar: &Bar{0.14}}, Look{Icon: "home", State: "nav"},
		Look{Big: "21:37", Label: "czwartek", State: "info"}, Look{State: "empty"})
	const n, cols = 64, 12
	sheet := image.NewRGBA(image.Rect(0, 0, cols*(n+6), (len(looks)+cols-1)/cols*(n+6)))
	draw.Draw(sheet, sheet.Bounds(), image.NewUniform(color.RGBA{90, 98, 104, 255}), image.Point{}, draw.Src)
	for i, l := range looks {
		im := Key(l, n)
		if l.State != "empty" && uniform(im) {
			t.Errorf("klawisz %+v jest pusty", l)
		}
		draw.Draw(sheet, image.Rect(i%cols*(n+6), i/cols*(n+6), i%cols*(n+6)+n, i/cols*(n+6)+n), im, image.Point{}, draw.Src)
	}
	if p := os.Getenv("SHEET"); p != "" {
		f, _ := os.Create(p)
		defer f.Close()
		if err := png.Encode(f, sheet); err != nil {
			t.Fatal(err)
		}
	}
}

func uniform(im *image.RGBA) bool {
	for i := 4; i < len(im.Pix); i += 4 {
		if im.Pix[i] != im.Pix[0] || im.Pix[i+1] != im.Pix[1] {
			return false
		}
	}
	return true
}

func TestBadPaths(t *testing.T) {
	for _, d := range []string{"", "M", "M1", "M0 0 L", "x", "M0 0A", "M0 0a1 1 0 2 0 3 3", "Mz", "M1e9 1e9L-1e9 0", "M0 0h.h"} {
		Key(Look{Icon: "M" + d, Label: "x"}, 60)
	}
}

func BenchmarkKey(b *testing.B) {
	for range b.N {
		Key(Look{Icon: "lamp", Label: "Salon", State: "on"}, 64)
	}
}
