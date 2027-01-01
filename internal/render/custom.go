package render

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	xdraw "golang.org/x/image/draw"

	"github.com/matbar87/klikaros/internal/lang"
)

// Własne ikony mają nazwy „u:<skrót treści>”. Leżą na karcie jako pliki PNG.
const (
	customSize = 128
	customMax  = 100
)

type picture struct {
	im   *image.RGBA
	mono bool // jeden kolor: dopasuj go do motywu
}

// Custom to zbiór własnych ikon użytkownika.
var Custom = &pictures{m: map[string]picture{}}

type pictures struct {
	mu  sync.RWMutex
	dir string
	m   map[string]picture
}

func (p *pictures) get(name string) (picture, bool) {
	id, ok := strings.CutPrefix(name, "u:")
	if !ok {
		return picture{}, false
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	x, ok := p.m[id]
	return x, ok
}

// Load wczytuje ikony z katalogu.
func (p *pictures) Load(dir string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.dir, p.m = dir, map[string]picture{}
	files, _ := filepath.Glob(filepath.Join(dir, "*.png"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		if x, err := decode(b); err == nil {
			p.m[strings.TrimSuffix(filepath.Base(f), ".png")] = x
		}
	}
}

// List zwraca nazwy ikon.
func (p *pictures) List() []string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	out := []string{}
	for id := range p.m {
		out = append(out, "u:"+id)
	}
	slices.Sort(out)
	return out
}

// File zwraca treść pliku ikony, np. do kopii ustawień.
func (p *pictures) File(name string) ([]byte, error) {
	if _, ok := p.get(name); !ok {
		return nil, errors.New(lang.T("nie ma takiej ikony"))
	}
	return os.ReadFile(filepath.Join(p.dir, name[2:]+".png"))
}

func decode(b []byte) (picture, error) {
	c, err := png.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return picture{}, errors.New(lang.T("to nie jest obrazek PNG"))
	}
	if c.Width < 8 || c.Height < 8 || c.Width > 1024 || c.Height > 1024 {
		return picture{}, errors.New(lang.T("obrazek musi mieć od 8 do 1024 pikseli"))
	}
	src, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return picture{}, errors.New(lang.T("obrazek PNG jest uszkodzony"))
	}
	im := image.NewRGBA(image.Rect(0, 0, customSize, customSize))
	if src.Bounds() == im.Bounds() {
		draw.Draw(im, im.Bounds(), src, image.Point{}, draw.Src)
	} else { // wpisz w kwadrat, zachowując proporcje
		k := float64(customSize) / float64(max(c.Width, c.Height))
		w, h := max(1, int(float64(c.Width)*k+0.5)), max(1, int(float64(c.Height)*k+0.5))
		o := image.Pt((customSize-w)/2, (customSize-h)/2)
		xdraw.CatmullRom.Scale(im, image.Rectangle{Min: o, Max: o.Add(image.Pt(w, h))}, src, src.Bounds(), draw.Src, nil)
	}
	return picture{im, mono(im)}, nil
}

// mono rozpoznaje jednokolorowe ikony na przezroczystym tle.
func mono(im *image.RGBA) bool {
	var first color.NRGBA
	seen, clear := false, 0
	for y := range customSize {
		for x := range customSize {
			c := color.NRGBAModel.Convert(im.RGBAAt(x, y)).(color.NRGBA)
			if c.A < 160 {
				if c.A < 16 {
					clear++
				}
				continue
			}
			if !seen {
				first, seen = c, true
			}
			d := func(a, b uint8) bool { return a > b+40 || b > a+40 }
			if d(c.R, first.R) || d(c.G, first.G) || d(c.B, first.B) {
				return false
			}
		}
	}
	return seen && clear > customSize*customSize/20
}

var iconID = regexp.MustCompile(`^[0-9a-f]{12}$`)

// Add zapisuje ikonę i zwraca jej nazwę.
func (p *pictures) Add(b []byte) (string, error) { return p.save("", b) }

// Restore zapisuje ikonę z kopii pod jej dawną nazwą, bo używają jej klawisze.
func (p *pictures) Restore(name string, b []byte) error {
	id := strings.TrimPrefix(name, "u:")
	if !iconID.MatchString(id) {
		return errors.New(lang.T("kopia zawiera niedozwoloną nazwę ikony"))
	}
	_, err := p.save(id, b)
	return err
}

func (p *pictures) save(id string, b []byte) (string, error) {
	fresh := id == "" // kopia zastępuje ikony, więc ich liczbę sprawdza Import
	x, err := decode(b)
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	if err := png.Encode(&out, x.im); err != nil {
		return "", err
	}
	if id == "" {
		h := sha256.Sum256(out.Bytes())
		id = hex.EncodeToString(h[:6])
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.m[id]; ok {
		return "u:" + id, nil
	}
	if fresh && len(p.m) >= customMax {
		return "", errors.New(lang.T("możesz mieć najwyżej 100 własnych ikon"))
	}
	if err := os.MkdirAll(p.dir, 0o700); err != nil {
		return "", err
	}
	f := filepath.Join(p.dir, id+".png")
	if err := errors.Join(os.WriteFile(f+".tmp", out.Bytes(), 0o600), os.Rename(f+".tmp", f)); err != nil {
		return "", err
	}
	p.m[id] = x
	return "u:" + id, nil
}

// Fits mówi, czy tyle ikon wolno mieć.
func (p *pictures) Fits(n int) bool { return n <= customMax }

// Remove usuwa ikonę.
func (p *pictures) Remove(name string) error {
	if _, ok := p.get(name); !ok {
		return errors.New(lang.T("nie ma takiej ikony"))
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.m, name[2:])
	return os.Remove(filepath.Join(p.dir, name[2:]+".png"))
}

func (x picture) draw(dst *image.RGBA, r image.Rectangle, tint *color.RGBA) {
	if tint == nil {
		xdraw.CatmullRom.Scale(dst, r, x.im, x.im.Bounds(), draw.Over, nil)
		return
	}
	tmp := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	xdraw.CatmullRom.Scale(tmp, tmp.Bounds(), x.im, x.im.Bounds(), draw.Src, nil)
	draw.DrawMask(dst, r, image.NewUniform(*tint), image.Point{}, tmp, image.Point{}, draw.Over)
}
