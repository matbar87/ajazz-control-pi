package lang

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

const root = "../../"

var polishLetter = regexp.MustCompile(`[ąćęłńóśźżĄĆĘŁŃÓŚŹŻ]`)

// Każdy polski napis w programie musi mieć angielski odpowiednik albo być na liście wyjątków.
func TestGoWords(t *testing.T) {
	fine := map[string]bool{"ąćęłńóśźżäöüéè": true, "tło": true, "sieć": true} // nazwy rysunku i kabla w środku programu
	for _, dir := range []string{"cmd/ajazz", "internal"} {
		_ = filepath.WalkDir(root+dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			set := token.NewFileSet()
			f, err := parser.ParseFile(set, path, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			ast.Inspect(f, func(n ast.Node) bool {
				if c, ok := n.(*ast.CallExpr); ok {
					if s, ok := c.Fun.(*ast.SelectorExpr); ok && len(c.Args) > 0 {
						if x, ok := s.X.(*ast.Ident); ok && x.Name == "lang" && (s.Sel.Name == "T" || s.Sel.Name == "Err") {
							if l, ok := c.Args[0].(*ast.BasicLit); ok {
								if v, _ := strconv.Unquote(l.Value); english[v] == "" {
									t.Errorf("%s: brak tłumaczenia %q", set.Position(l.Pos()), v)
								}
							}
						}
					}
				}
				if l, ok := n.(*ast.BasicLit); ok && l.Kind == token.STRING {
					if v, _ := strconv.Unquote(l.Value); polishLetter.MatchString(v) && english[v] == "" && !fine[v] {
						t.Errorf("%s: polski napis bez tłumaczenia %q", set.Position(l.Pos()), v)
					}
				}
				return true
			})
			return nil
		})
	}
	same(t, "internal/lang/en.json", english)
}

var verbs = regexp.MustCompile(`%[-+0-9.]*[a-z]|\{\d\}`)

// same pilnuje, żeby tłumaczenie miało te same miejsca na wartości i nie było po polsku.
func same(t *testing.T, name string, dict map[string]string) {
	for k, v := range dict {
		a, b := map[string]int{}, map[string]int{}
		for _, x := range verbs.FindAllString(k, -1) {
			a[x]++
		}
		for _, x := range verbs.FindAllString(v, -1) {
			b[x]++
		}
		for x := range a {
			if b[x] == 0 {
				t.Errorf("%s: %q zgubiło %s", name, v, x)
			}
		}
		for x := range b {
			if a[x] == 0 {
				t.Errorf("%s: %q ma nadmiarowe %s", name, v, x)
			}
		}
		if polishLetter.MatchString(strings.ReplaceAll(v, "GIOŚ", "")) {
			t.Errorf("%s: po angielsku zostały polskie litery: %q", name, v)
		}
	}
}

// scan zwraca klucze użyte przez tr w kodzie JavaScript i polskie napisy, które go omijają.
func scan(src string) (keys, bare []string) {
	word := func(i int) bool { // czy tuż przed i stoi tr albo tr(
		b := strings.TrimRight(src[:i], " \n")
		b = strings.TrimSuffix(b, "(")
		return strings.HasSuffix(b, "tr") && (len(b) == 2 || !regexp.MustCompile(`[\w$.]`).MatchString(b[len(b)-3:len(b)-2]))
	}
	var run func(i int, stop byte) int
	run = func(i int, stop byte) int {
		depth := 0
		for i < len(src) {
			switch c := src[i]; {
			case strings.HasPrefix(src[i:], "//"):
				for i < len(src) && src[i] != '\n' {
					i++
				}
			case strings.HasPrefix(src[i:], "/*"):
				i += strings.Index(src[i:], "*/") + 2
			case c == '/' && regexp.MustCompile(`([(,=:\[!&|?{};+\n]|return|=>)\s*$`).MatchString(src[max(0, i-12):i]): // wyrażenie regularne
				for set := false; ; {
					i++
					if src[i] == '\\' {
						i++
					} else if src[i] == '[' {
						set = true
					} else if src[i] == ']' {
						set = false
					} else if src[i] == '/' && !set {
						break
					}
				}
				i++
			case c == '\'' || c == '"':
				at, s := i, ""
				for i++; src[i] != c; i++ {
					if src[i] == '\\' {
						i++
						s += map[byte]string{'n': "\n", 't': "\t"}[src[i]]
						if src[i] != 'n' && src[i] != 't' {
							s += string(src[i])
						}
						continue
					}
					s += string(src[i : i+1])
				}
				i++
				if word(at) {
					keys = append(keys, s)
				} else if polishLetter.MatchString(s) {
					bare = append(bare, s)
				}
			case c == '`':
				at, s, n := i, "", 0
				for i++; src[i] != '`'; {
					if src[i] == '\\' {
						if src[i+1] == 'n' {
							s += "\n"
						} else {
							s += src[i+1 : i+2]
						}
						i += 2
					} else if strings.HasPrefix(src[i:], "${") {
						n++
						s += "{" + strconv.Itoa(n) + "}"
						i = run(i+2, '}') + 1
					} else {
						s += src[i : i+1]
						i++
					}
				}
				i++
				if word(at) {
					keys = append(keys, s)
				} else if polishLetter.MatchString(s) {
					bare = append(bare, s)
				}
			default:
				if c == '{' {
					depth++
				}
				if c == '}' {
					if depth == 0 && stop == '}' {
						return i
					}
					depth--
				}
				i++
			}
		}
		return i
	}
	run(0, 0)
	return
}

func read(t *testing.T, name string) string {
	b, err := os.ReadFile(root + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func check(t *testing.T, code, name string, dict map[string]string, fine ...string) {
	keys, bare := scan(read(t, code))
	if len(keys) == 0 {
		t.Errorf("%s: nie znalazłem żadnego tr", code)
	}
	for _, k := range keys {
		if dict[k] == "" {
			t.Errorf("%s: brak tłumaczenia %q", code, k)
		}
	}
next:
	for _, b := range bare {
		if strings.Contains(read(t, code), "// dane: nazwy własne\n") && strings.Count(b, "|") > 5 || b == "ąćęłńóśźż" {
			continue // tabela danych, a nie napis dla użytkownika
		}
		for _, f := range fine {
			if strings.Contains(b, f) {
				continue next
			}
		}
		if dict[b] == "" {
			t.Errorf("%s: polski napis bez tr %q", code, b)
		}
	}
	same(t, name, dict)
}

func TestPageWords(t *testing.T) {
	var dict map[string]string
	_, src, _ := strings.Cut(read(t, "internal/web/ui/en.js"), "export default ")
	src = strings.TrimRight(src, ";\n")
	src = regexp.MustCompile(`(?m)^\s*//.*$`).ReplaceAllString(src, "")
	src = regexp.MustCompile(`,\s*}$`).ReplaceAllString(src, "}")
	if err := json.Unmarshal([]byte(src), &dict); err != nil {
		t.Fatal(err)
	}
	check(t, "internal/web/ui/app.js", "en.js", dict, "Language / Język", "ąćęłńóśźżäöüéè")
}

func TestModuleWords(t *testing.T) {
	dirs, _ := filepath.Glob(root + "modules/*/module.js")
	if len(dirs) < 20 {
		t.Fatal("za mało modułów", len(dirs))
	}
	for _, f := range dirs {
		id := filepath.Base(filepath.Dir(f))
		t.Run(id, func(t *testing.T) {
			var dict map[string]string
			if err := json.Unmarshal([]byte(read(t, "modules/"+id+"/en.json")), &dict); err != nil {
				t.Fatal(err)
			}
			check(t, "modules/"+id+"/module.js", id+"/en.json", dict, map[string][]string{ // nazwy pól z serwera GIOŚ i litery do porównywania
				"air": {"Zły", "zły", "GIOŚ", "Status indeksu", "Wskaźnik", "Wartość", "Nazwa kategorii"}, "waste": {"ąćęłńóśźż"}}[id]...)
			var v any
			if err := json.Unmarshal([]byte(read(t, "modules/"+id+"/module.json")), &v); err != nil {
				t.Fatal(err)
			}
			var walk func(key string, v any)
			walk = func(key string, v any) {
				switch x := v.(type) {
				case map[string]any:
					for k, y := range x {
						walk(k, y)
					}
				case []any:
					for _, y := range x {
						walk(key, y)
					}
				case string:
					if polishLetter.MatchString(x) && dict[x] == "" {
						t.Errorf("module.json: %s bez tłumaczenia: %q", key, x)
					}
				}
			}
			walk("", v)
		})
	}
}
