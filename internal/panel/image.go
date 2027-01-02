package panel

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"

	"github.com/matbar87/klikaros/internal/lang"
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
	Origins []image.Point     // lewy dolny róg obrazka klawisza o wielkości z Tile
}

var screen2 = &Screen{
	Size: image.Pt(320, 240),
	// Z kalibracji na prawdziwym panelu, oglądanym ze zwykłej odległości. Ekran leży głębiej niż szybki klawiszy, więc na
	// zdjęciach z bliska skrajne kolumny wydają się o około 3 piksele dalej od środka.
	Windows: []image.Rectangle{image.Rect(16, 21, 92, 97), image.Rect(120, 21, 196, 97), image.Rect(226, 21, 302, 97),
		image.Rect(16, 127, 92, 203), image.Rect(120, 127, 196, 203), image.Rect(226, 127, 302, 203)},
	Origins: []image.Point{{20, 92}, {124, 92}, {224, 92}, {20, 195}, {124, 195}, {224, 195}},
}

// Strip to część ekranu, którą rysuje obrazek klawisza zakrywający całe jego okienko od góry do dołu. Jest tak wysoka, że
// panel dosuwa ją do krawędzi ekranu: w górnym rzędzie sięga za okienko, a w dolnym obejmuje całą kolumnę, razem z klawiszem
// nad nim. Z lewej strony dwóch pierwszych kolumn zostają 4 piksele, które zmienia tylko obraz całego ekranu.
func (s *Screen) Strip(key int) image.Rectangle {
	x, bottom := s.Origins[key].X, s.Size.Y
	if key < 3 {
		bottom = 112
	}
	return image.Rect(x, 0, x+96, bottom)
}

// Tile to najmniejszy obrazek klawisza: nie obejmuje dolnych pikseli okienka, ale nie zależy od dosuwania. Wielkość jest
// stała, bo dla niej zmierzono Origins: panel liczy miejsce całymi blokami JPEG po 16 pikseli i przy prawym brzegu ekranu
// przesuwa obrazek w lewo.
func (s *Screen) Tile(key int) image.Rectangle {
	o := s.Origins[key]
	return image.Rect(o.X, o.Y-80, o.X+88, o.Y)
}

// MaxImage to pojemność bufora panelu. Dalsze bajty obrazka przepadają, a na ekranie zostają po nich barwne pasy.
const MaxImage = 8192

// Sharp to jakość JPEG, od której na napisach nie widać strat.
const Sharp = 75

// pack zapisuje obrazek jako JPEG najlepszej jakości, przy której mieści się w limicie, i zwraca tę jakość.
func pack(im image.Image, limit int) ([]byte, int, error) {
	var b bytes.Buffer
	for q := 90; ; {
		b.Reset()
		if err := jpeg.Encode(&b, im, &jpeg.Options{Quality: q}); err != nil {
			return nil, q, err
		}
		if b.Len() <= limit {
			return b.Bytes(), q, nil
		}
		if q == 1 {
			return nil, q, fmt.Errorf(lang.T("obrazek ma %d bajtów, a panel przyjmuje najwyżej %d"), b.Len(), limit)
		}
		step := 5
		switch { // kodowanie trwa, więc daleko od celu krok jest większy
		case b.Len() > limit*2:
			step = 30
		case b.Len() > limit*3/2:
			step = 15
		}
		q = max(q-step, 1)
	}
}

// Encode wycina część ekranu i zapisuje ją w położeniu, w jakim oczekuje jej panel: obróconą o 90° w prawo.
// Zwraca też jakość, bo szczegółowy obraz całego ekranu mieści się tylko mocno skompresowany.
func (s *Screen) Encode(src *image.RGBA, r image.Rectangle) ([]byte, int, error) {
	return s.encode(src, r, MaxImage)
}

func (s *Screen) encode(src *image.RGBA, r image.Rectangle, limit int) ([]byte, int, error) {
	dst := image.NewRGBA(image.Rect(0, 0, r.Dy(), r.Dx()))
	for y := range r.Dy() {
		for x := range r.Dx() {
			i := src.PixOffset(r.Min.X+x, r.Min.Y+y)
			copy(dst.Pix[dst.PixOffset(r.Dy()-1-y, x):], src.Pix[i:i+4])
		}
	}
	return pack(dst, limit)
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
	b, _, err := pack(dst, MaxImage)
	return b, err
}
