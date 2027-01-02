package render

import (
	"bytes"
	"errors"
	"image"
	"image/draw"
	"image/png"

	xdraw "golang.org/x/image/draw"

	"github.com/matbar87/klikaros/internal/lang"
)

// Picture dopasowuje obrazek PNG do ekranu. Zwykle wypełnia cały ekran, a to, co wystaje, przycina;
// whole mieści go w całości, z czarnymi brzegami.
func Picture(b []byte, size image.Point, whole bool) (*image.RGBA, error) {
	c, err := png.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, errors.New(lang.T("to nie jest obrazek PNG"))
	}
	if c.Width < 8 || c.Height < 8 || c.Width > 1024 || c.Height > 1024 {
		return nil, errors.New(lang.T("obrazek musi mieć od 8 do 1024 pikseli"))
	}
	src, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, errors.New(lang.T("obrazek PNG jest uszkodzony"))
	}
	dst := image.NewRGBA(image.Rectangle{Max: size})
	draw.Draw(dst, dst.Rect, image.Black, image.Point{}, draw.Src)
	middle := func(all image.Rectangle, w, h int) image.Rectangle {
		w, h = max(w, 1), max(h, 1)
		o := all.Min.Add(image.Pt((all.Dx()-w)/2, (all.Dy()-h)/2))
		return image.Rectangle{Min: o, Max: o.Add(image.Pt(w, h))}
	}
	from, to := src.Bounds(), dst.Rect
	if whole {
		to = middle(to, min(size.X, size.Y*c.Width/c.Height), min(size.Y, size.X*c.Height/c.Width))
	} else {
		from = middle(from, min(c.Width, c.Height*size.X/size.Y), min(c.Height, c.Width*size.Y/size.X))
	}
	if from.Size() == to.Size() {
		draw.Draw(dst, to, src, from.Min, draw.Over)
	} else {
		xdraw.CatmullRom.Scale(dst, to, src, from, draw.Over, nil)
	}
	return dst, nil
}
