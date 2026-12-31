package panel

import (
	"bytes"
	"fmt"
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
	// Zmierzone na zdjęciach działającego panelu; zależnie od kąta patrzenia krawędzie przesuwają się o 1–2 piksele.
	Windows: []image.Rectangle{image.Rect(13, 19, 88, 95), image.Rect(120, 19, 196, 95), image.Rect(229, 19, 305, 95),
		image.Rect(13, 127, 88, 203), image.Rect(120, 127, 196, 203), image.Rect(229, 127, 305, 203)},
	Origins: []image.Point{{20, 92}, {124, 92}, {228, 92}, {20, 195}, {124, 195}, {228, 195}},
}

// Tile to część ekranu, którą można zmienić samym obrazkiem klawisza, bez rysowania całego ekranu. Bok musi być
// wielokrotnością 16: panel liczy miejsce całymi blokami JPEG i przy brzegu ekranu przesunąłby obrazek.
func (s *Screen) Tile(key int) image.Rectangle {
	o := s.Origins[key]
	return image.Rect(o.X, o.Y-80, o.X+80, o.Y)
}

// MaxImage to pojemność bufora panelu. Dalsze bajty obrazka przepadają, a na ekranie zostają po nich barwne pasy.
const MaxImage = 8192

// Sharp to jakość JPEG, od której na napisach nie widać strat.
const Sharp = 75

// pack zapisuje obrazek jako JPEG najlepszej jakości, przy której mieści się w buforze panelu, i zwraca tę jakość.
func pack(im image.Image) ([]byte, int, error) {
	var b bytes.Buffer
	for q := 90; ; {
		b.Reset()
		if err := jpeg.Encode(&b, im, &jpeg.Options{Quality: q}); err != nil {
			return nil, q, err
		}
		if b.Len() <= MaxImage {
			return b.Bytes(), q, nil
		}
		if q == 1 {
			return nil, q, fmt.Errorf("obrazek ma %d bajtów, a panel przyjmuje najwyżej %d", b.Len(), MaxImage)
		}
		step := 5
		switch { // kodowanie trwa, więc daleko od celu krok jest większy
		case b.Len() > MaxImage*2:
			step = 30
		case b.Len() > MaxImage*3/2:
			step = 15
		}
		q = max(q-step, 1)
	}
}

// Encode wycina część ekranu i zapisuje ją w położeniu, w jakim oczekuje jej panel: obróconą o 90° w prawo.
// Zwraca też jakość, bo szczegółowy obraz całego ekranu mieści się tylko mocno skompresowany.
func (s *Screen) Encode(src *image.RGBA, r image.Rectangle) ([]byte, int, error) {
	dst := image.NewRGBA(image.Rect(0, 0, r.Dy(), r.Dx()))
	for y := range r.Dy() {
		for x := range r.Dx() {
			i := src.PixOffset(r.Min.X+x, r.Min.Y+y)
			copy(dst.Pix[dst.PixOffset(r.Dy()-1-y, x):], src.Pix[i:i+4])
		}
	}
	return pack(dst)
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
	b, _, err := pack(dst)
	return b, err
}
