package panel

import "image"

// Device to ekran, który dostaje obraz i zgłasza dotknięcia: panel USB albo ekran na GPIO.
type Device interface {
	Name() string
	SendsRelease() bool
	Events() <-chan Event
	SetBrightness(v int) error
	Close() error
}

// Canvas to ekran bez osobnych klawiszy, na którym rysuje się dowolny fragment obrazu.
type Canvas interface {
	Device
	Size() image.Point
	Draw(im *image.RGBA, parts []image.Rectangle) error
}

func (p *Panel) Name() string       { return p.Rev.Name }
func (p *Panel) SendsRelease() bool { return p.Rev.SendsRelease }
