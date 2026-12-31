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
