package render

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"strings"
	"sync"

	xdraw "golang.org/x/image/draw"

	"github.com/matbar87/klikaros/internal/lang"
)

const (
	coverSize = 160 // wystarcza na cztery klawisze razem
	coverMax  = 60  // około 6 MB pamięci
)

// Covers to okładki pobrane z internetu i głośników. Są tylko w pamięci, najdawniej używane wypadają.
// Na klawiszu mają nazwy „a:<skrót adresu>”.
var Covers = &covers{m: map[string]*cover{}}

type cover struct {
	picture
	used int
}

type covers struct {
	mu   sync.Mutex
	m    map[string]*cover
	tick int
}

// Get zwraca nazwę okładki spod adresu, jeśli jest już pobrana.
func (c *covers) Get(url string) (string, bool) {
	name := coverName(url)
	_, ok := c.get(name)
	return name, ok
}

func coverName(url string) string {
	h := sha256.Sum256([]byte(url))
	return "a:" + hex.EncodeToString(h[:8])
}

func (c *covers) get(name string) (picture, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	x := c.m[name]
	if x == nil {
		return picture{}, false
	}
	c.tick++
	x.used = c.tick
	return x.picture, true
}

// PNG zwraca pobraną okładkę dla innego panelu.
func (c *covers) PNG(url string) ([]byte, bool) {
	p, ok := c.get(coverName(url))
	if !ok {
		return nil, false
	}
	var b bytes.Buffer
	err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&b, p.im)
	return b.Bytes(), err == nil
}

// Add dekoduje obrazek JPEG, PNG albo GIF i zapamiętuje go pod adresem.
func (c *covers) Add(url string, b []byte) error {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return errors.New(lang.T("nieznany format okładki"))
	}
	if cfg.Width < 8 || cfg.Height < 8 || cfg.Width > 2000 || cfg.Height > 2000 {
		return errors.New(lang.T("okładka ma niedozwolone wymiary"))
	}
	src, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return errors.New(lang.T("okładka jest uszkodzona"))
	}
	im := image.NewRGBA(image.Rect(0, 0, coverSize, coverSize))
	draw.Draw(im, im.Bounds(), image.Black, image.Point{}, draw.Src)
	n := min(cfg.Width, cfg.Height) // środkowy kwadrat
	at := src.Bounds().Min.Add(image.Pt((cfg.Width-n)/2, (cfg.Height-n)/2))
	xdraw.ApproxBiLinear.Scale(im, im.Bounds(), src, image.Rectangle{Min: at, Max: at.Add(image.Pt(n, n))}, draw.Over, nil)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tick++
	c.m[coverName(url)] = &cover{picture{im: im}, c.tick}
	for len(c.m) > coverMax {
		old := ""
		for k, x := range c.m {
			if old == "" || x.used < c.m[old].used {
				old = k
			}
		}
		delete(c.m, old)
	}
	return nil
}

// find szuka własnej ikony albo okładki.
func find(name string) (picture, bool) {
	if strings.HasPrefix(name, "a:") {
		return Covers.get(name)
	}
	return Custom.get(name)
}
