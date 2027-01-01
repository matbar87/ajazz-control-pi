package render

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"strconv"

	"golang.org/x/image/vector"
)

type pt struct{ x, y float64 }

// flatten zamienia ścieżkę SVG na łamane. Niepoprawną resztę ścieżki pomija.
func flatten(d string) [][]pt {
	var out [][]pt
	var cur []pt
	var p, start, ctrl pt
	i := 0
	skip := func() {
		for i < len(d) && (d[i] == ' ' || d[i] == ',' || d[i] == '\n' || d[i] == '\t') {
			i++
		}
	}
	ok := true
	num := func() float64 {
		skip()
		s, dot := i, false
		if i < len(d) && (d[i] == '-' || d[i] == '+') {
			i++
		}
		for i < len(d) && (d[i] >= '0' && d[i] <= '9' || d[i] == '.' && !dot) {
			dot = dot || d[i] == '.'
			i++
		}
		v, err := strconv.ParseFloat(d[s:i], 64)
		if err != nil {
			ok = false
		}
		return v
	}
	flag := func() bool {
		skip()
		if i >= len(d) || d[i] != '0' && d[i] != '1' {
			ok = false
			return false
		}
		i++
		return d[i-1] == '1'
	}
	line := func(q pt) { cur = append(cur, q); p = q }
	cubic := func(a, b, c pt) {
		const n = 12
		o := p
		for k := 1; k <= n; k++ {
			t := float64(k) / n
			u := 1 - t
			w0, w1, w2, w3 := u*u*u, 3*u*u*t, 3*u*t*t, t*t*t
			cur = append(cur, pt{w0*o.x + w1*a.x + w2*b.x + w3*c.x, w0*o.y + w1*a.y + w2*b.y + w3*c.y})
		}
		ctrl, p = b, c
	}
	flush := func() {
		if len(cur) > 1 {
			out = append(out, cur)
		}
		cur = nil
	}
	var cmd, prev byte
	for {
		skip()
		if i >= len(d) {
			break
		}
		if c := d[i]; c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' {
			cmd = c
			i++
		} else if cmd == 0 || cmd == 'z' || cmd == 'Z' {
			break
		}
		rel := cmd >= 'a'
		var o pt
		if rel {
			o = p
		}
		at := func() pt { x := num(); y := num(); return pt{o.x + x, o.y + y} }
		if cur == nil && cmd != 'M' && cmd != 'm' {
			cur = []pt{p}
		}
		switch cmd {
		case 'M', 'm':
			flush()
			p = at()
			start, cur = p, []pt{p}
		case 'L', 'l':
			line(at())
		case 'H', 'h':
			line(pt{o.x + num(), p.y})
		case 'V', 'v':
			line(pt{p.x, o.y + num()})
		case 'C', 'c':
			a, b, c := at(), at(), at()
			cubic(a, b, c)
		case 'S', 's':
			a := p
			if prev == 'C' || prev == 'c' || prev == 'S' || prev == 's' {
				a = pt{2*p.x - ctrl.x, 2*p.y - ctrl.y}
			}
			b, c := at(), at()
			cubic(a, b, c)
		case 'A', 'a':
			rx, ry, _ := num(), num(), num() // obrót elipsy nie jest potrzebny w ikonach
			large, sweep := flag(), flag()
			q := at()
			cur = append(cur, arc(p, q, rx, ry, large, sweep)...)
			p = q
		case 'Z', 'z':
			line(start)
			flush()
		default:
			ok = false
		}
		if !ok {
			break
		}
		prev = cmd
		if cmd == 'M' {
			cmd = 'L'
		} else if cmd == 'm' {
			cmd = 'l'
		}
	}
	flush()
	return out
}

func arc(p, q pt, rx, ry float64, large, sweep bool) []pt {
	rx, ry = math.Abs(rx), math.Abs(ry)
	if rx == 0 || ry == 0 || p == q {
		return []pt{q}
	}
	dx, dy := (p.x-q.x)/2, (p.y-q.y)/2
	if l := dx*dx/(rx*rx) + dy*dy/(ry*ry); l > 1 {
		rx, ry = rx*math.Sqrt(l), ry*math.Sqrt(l)
	}
	den := rx*rx*dy*dy + ry*ry*dx*dx
	k := math.Sqrt(max(0, (rx*rx*ry*ry-den)/den))
	if large == sweep {
		k = -k
	}
	cx, cy := k*rx*dy/ry, -k*ry*dx/rx
	mx, my := (p.x+q.x)/2+cx, (p.y+q.y)/2+cy
	a0 := math.Atan2((dy-cy)/ry, (dx-cx)/rx)
	a1 := math.Atan2((-dy-cy)/ry, (-dx-cx)/rx)
	da := a1 - a0
	if sweep && da < 0 {
		da += 2 * math.Pi
	} else if !sweep && da > 0 {
		da -= 2 * math.Pi
	}
	n := max(2, int(math.Ceil(math.Abs(da)/0.25)))
	out := make([]pt, 0, n)
	for i := 1; i < n; i++ {
		s, c := math.Sincos(a0 + da*float64(i)/float64(n))
		out = append(out, pt{mx + rx*c, my + ry*s})
	}
	return append(out, q)
}

// strokePath rysuje ścieżkę kreską o zaokrąglonych końcach.
func strokePath(dst *image.RGBA, d string, x, y, scale, width float64, c color.Color) {
	b := dst.Bounds()
	mask := image.NewAlpha(b)
	w := width * scale / 2
	// Pokrycie piksela wynika z jego odległości od środka kreski. Kawałki się nie sumują, więc ich styki nie robią zgrubień
	// i krawędź jest gładka także na łukach.
	for _, l := range flatten(d) {
		for i, p := range l {
			a := l[max(i-1, 0)]
			ax, ay, px, py := x+a.x*scale, y+a.y*scale, x+p.x*scale, y+p.y*scale
			dx, dy := px-ax, py-ay
			n := dx*dx + dy*dy
			r := image.Rect(int(math.Floor(min(ax, px)-w-1)), int(math.Floor(min(ay, py)-w-1)), int(math.Ceil(max(ax, px)+w+1)), int(math.Ceil(max(ay, py)+w+1))).Intersect(b)
			for v := r.Min.Y; v < r.Max.Y; v++ {
				row := mask.Pix[mask.PixOffset(b.Min.X, v):]
				for u := r.Min.X; u < r.Max.X; u++ {
					qx, qy := float64(u)+0.5-ax, float64(v)+0.5-ay
					if n > 0 {
						t := min(max((qx*dx+qy*dy)/n, 0), 1)
						qx, qy = qx-t*dx, qy-t*dy
					}
					k := w + 0.5 - math.Sqrt(qx*qx+qy*qy)
					if k <= 0 {
						continue
					}
					if k := uint8(min(k, 1)*255 + 0.5); k > row[u-b.Min.X] {
						row[u-b.Min.X] = k
					}
				}
			}
		}
	}
	draw.DrawMask(dst, b, image.NewUniform(c), image.Point{}, mask, b.Min, draw.Over)
}

// fillPath wypełnia wnętrze zamkniętych i prawie zamkniętych części ścieżki.
func fillPath(dst *image.RGBA, d string, x, y, scale float64, c color.Color) {
	b := dst.Bounds()
	r := vector.NewRasterizer(b.Dx(), b.Dy())
	for _, l := range flatten(d) {
		if len(l) < 4 || math.Hypot(l[0].x-l[len(l)-1].x, l[0].y-l[len(l)-1].y) > 0.6 {
			continue
		}
		area := 0.0
		for i := range l {
			q := l[(i+1)%len(l)]
			area += l[i].x*q.y - q.x*l[i].y
		}
		if area < 0 { // jeden kierunek obiegu, żeby nakładanie się nie wycinało dziur
			l = append([]pt(nil), l...)
			for i, j := 0, len(l)-1; i < j; i, j = i+1, j-1 {
				l[i], l[j] = l[j], l[i]
			}
		}
		r.MoveTo(float32(x+l[0].x*scale), float32(y+l[0].y*scale))
		for _, q := range l[1:] {
			r.LineTo(float32(x+q.x*scale), float32(y+q.y*scale))
		}
		r.ClosePath()
	}
	r.DrawOp = draw.Over
	r.Draw(dst, b, image.NewUniform(c), image.Point{})
}
