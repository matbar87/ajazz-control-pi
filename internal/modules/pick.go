package modules

// pick zostawia z odpowiedzi JSON tylko pola wymienione w drzewie, np. {items: {name: 1}}; listy przegląda po kolei.
// Gwiazdka zastępuje każdą nazwę, której nie ma w drzewie.
// Serwisy przysyłają setki kilobajtów, z których moduł używa kilku napisów, a czytanie całości w JavaScripcie trwa na
// Raspberry Pi Zero wiele sekund. Uszkodzona treść wraca bez zmian, więc błąd zgłosi dopiero JSON.parse w module.
func pick(b []byte, only map[string]any) []byte {
	p := picker{in: b, out: make([]byte, 0, 4096)}
	if p.value(only, 0) && p.space() == len(b) {
		return p.out
	}
	return b
}

type picker struct {
	in, out []byte
	i       int
}

func (p *picker) space() int {
	for p.i < len(p.in) && (p.in[p.i] == ' ' || p.in[p.i] == '\n' || p.in[p.i] == '\r' || p.in[p.i] == '\t') {
		p.i++
	}
	return p.i
}

// text przechodzi za napis i zwraca go razem z cudzysłowami.
func (p *picker) text() []byte {
	from := p.i
	for p.i++; p.i < len(p.in); p.i++ {
		switch p.in[p.i] {
		case '\\':
			p.i++
		case '"':
			p.i++
			return p.in[from:p.i]
		}
	}
	return nil
}

// skip przechodzi za całą wartość.
func (p *picker) skip() bool {
	p.space()
	for depth := 0; p.i < len(p.in); {
		switch c := p.in[p.i]; c {
		case '"':
			if p.text() == nil {
				return false
			}
		case '{', '[':
			depth++
			p.i++
			continue
		case '}', ']':
			depth--
			p.i++
		case ',', ':', ' ', '\n', '\r', '\t':
			if depth == 0 {
				return false
			}
			p.i++
			continue
		default: // liczba, true, false, null
			from := p.i
			for p.i < len(p.in) && !isEnd(p.in[p.i]) {
				p.i++
			}
			if p.i == from { // znak, którego w JSON-ie nie ma
				return false
			}
		}
		if depth == 0 {
			return true
		}
	}
	return false
}

func isEnd(c byte) bool {
	return c == ',' || c == '}' || c == ']' || c == ':' || c == '"' || c == '{' || c == '[' || c <= ' '
}

func (p *picker) value(only map[string]any, depth int) bool {
	if p.space() >= len(p.in) || depth > 50 {
		return false
	}
	c := p.in[p.i]
	if only == nil || c != '{' && c != '[' {
		from := p.i
		if !p.skip() {
			return false
		}
		p.out = append(p.out, p.in[from:p.i]...)
		return true
	}
	end := byte('}')
	if c == '[' {
		end = ']'
	}
	p.out = append(p.out, c)
	p.i++
	if p.space() < len(p.in) && p.in[p.i] == end {
		p.out = append(p.out, end)
		p.i++
		return true
	}
	for first := true; ; {
		if p.space() >= len(p.in) {
			return false
		}
		want, keep := only, true
		var key []byte
		if c == '{' {
			if p.in[p.i] != '"' {
				return false
			}
			if key = p.text(); key == nil || p.space() >= len(p.in) || p.in[p.i] != ':' {
				return false
			}
			p.i++
			var x any
			if x, keep = only[string(key[1:len(key)-1])]; !keep {
				x, keep = only["*"]
			}
			want, _ = x.(map[string]any)
		}
		if !keep {
			if !p.skip() {
				return false
			}
		} else {
			if !first {
				p.out = append(p.out, ',')
			}
			first = false
			if key != nil {
				p.out = append(append(p.out, key...), ':')
			}
			if !p.value(want, depth+1) {
				return false
			}
		}
		if p.space() >= len(p.in) {
			return false
		}
		switch p.in[p.i] {
		case ',':
			p.i++
		case end:
			p.out = append(p.out, end)
			p.i++
			return true
		default:
			return false
		}
	}
}
