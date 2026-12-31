package panel

import (
	"bytes"
	"image"
	"image/jpeg"
)

// ImageFormat mówi, w jakiej postaci panel oczekuje obrazka klawisza.
type ImageFormat struct {
	Size   int // bok kwadratu w pikselach
	Rotate int // obrót zgodnie z ruchem wskazówek: 0, 90, 180 lub 270
}

// Screen to wspólny ekran pod klawiszami. Panel rysuje obrazek bez skalowania i zawsze zaczyna go w tym samym
// miejscu: lewy dolny róg trafia w punkt klawisza. Obrazek, który by się nie zmieścił, przesuwa tak, żeby się zmieścił,
// więc obrazek wielkości ekranu zajmuje go całego. Zmierzone na zdjęciach panelu z obrazkami 64, 96 i 126 pikseli.
type Screen struct {
	Size    image.Point
	Windows []image.Rectangle // część ekranu widoczna przez każdy klawisz
	Origins []image.Point     // lewy dolny róg obrazka klawisza
}

var screen2 = &Screen{
	Size: image.Pt(320, 240),
	Windows: []image.Rectangle{image.Rect(13, 20, 89, 98), image.Rect(120, 20, 199, 98), image.Rect(228, 20, 307, 98),
		image.Rect(13, 130, 89, 207), image.Rect(120, 130, 199, 207), image.Rect(228, 130, 307, 207)},
	Origins: []image.Point{{20, 92}, {124, 92}, {228, 92}, {20, 195}, {124, 195}, {228, 195}},
}

// Tile to część ekranu, którą można zmienić samym obrazkiem klawisza, bez rysowania całego ekranu.
func (s *Screen) Tile(key int) image.Rectangle {
	o := s.Origins[key]
	return image.Rect(o.X, o.Y-80, o.X+88, o.Y)
}

// Encode wycina część ekranu i zapisuje ją w położeniu, w jakim oczekuje jej panel: obróconą o 90° w prawo.
func (s *Screen) Encode(src *image.RGBA, r image.Rectangle) ([]byte, error) {
	dst := image.NewRGBA(image.Rect(0, 0, r.Dy(), r.Dx()))
	for y := range r.Dy() {
		for x := range r.Dx() {
			i := src.PixOffset(r.Min.X+x, r.Min.Y+y)
			copy(dst.Pix[dst.PixOffset(r.Dy()-1-y, x):], src.Pix[i:i+4])
		}
	}
	var b bytes.Buffer
	for q := 90; ; q -= 15 { // panel podaje długość w dwóch bajtach, a szczegółowa okładka może się nie zmieścić
		b.Reset()
		if err := jpeg.Encode(&b, dst, &jpeg.Options{Quality: q}); err != nil || b.Len() <= 0xFFFF || q < 20 {
			return b.Bytes(), err
		}
	}
}

// Encode obraca kwadratowy obrazek o boku Size i zapisuje go jako JPEG.
func (f ImageFormat) Encode(src *image.RGBA) ([]byte, error) {
	n := f.Size
	dst := src
	if f.Rotate != 0 {
		dst = image.NewRGBA(image.Rect(0, 0, n, n))
		for y := range n {
			for x := range n {
				var dx, dy int
				switch f.Rotate {
				case 90:
					dx, dy = n-1-y, x
				case 180:
					dx, dy = n-1-x, n-1-y
				default:
					dx, dy = y, n-1-x
				}
				copy(dst.Pix[dst.PixOffset(dx, dy):], src.Pix[src.PixOffset(x, y):src.PixOffset(x, y)+4])
			}
		}
	}
	var b bytes.Buffer
	err := jpeg.Encode(&b, dst, &jpeg.Options{Quality: 90})
	return b.Bytes(), err
}
