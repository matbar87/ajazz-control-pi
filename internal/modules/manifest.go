// Package modules uruchamia moduły JavaScript w odizolowanych środowiskach i obsługuje sklep.
package modules

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// APIVersion to wersja funkcji dostępnych dla modułów.
const APIVersion = 8

// Field to pole formularza w ustawieniach modułu.
type Field struct {
	ID      string   `json:"id"`
	Type    string   `json:"type"` // text, password, select, checkbox, list
	Label   string   `json:"label"`
	Help    string   `json:"help,omitempty"`
	Options []Option `json:"options,omitempty"`
	Default any      `json:"default,omitempty"`
	More    bool     `json:"more,omitempty"`    // rzadziej potrzebne pole, zwinięte w konfiguratorze
	Columns []Column `json:"columns,omitempty"` // lista z osobnymi polami; w kodzie nadal „a | b” w wierszach
	Sep     string   `json:"sep,omitempty"`     // znak między polami listy, domyślnie „|”
	Suggest bool     `json:"suggest,omitempty"` // moduł podpowiada wartości funkcją suggest
}

type Column struct {
	Label   string `json:"label"`
	Hint    string `json:"hint,omitempty"` // przykład widoczny w pustym polu
	Suggest bool   `json:"suggest,omitempty"`
}

type Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// Step to czynność uruchamiana przyciskiem, np. „Pobierz klucze”.
type Step struct {
	ID     string  `json:"id"`
	Label  string  `json:"label"`
	Help   string  `json:"help,omitempty"`
	Fields []Field `json:"fields,omitempty"`
	More   bool    `json:"more,omitempty"`   // rzadziej potrzebny krok, zwinięty w konfiguratorze
	Button string  `json:"button,omitempty"` // napis na przycisku
	Link   *Link   `json:"link,omitempty"`   // strona, którą trzeba po drodze otworzyć
	Copy   *Copy   `json:"copy,omitempty"`   // tekst do skopiowania
	List   bool    `json:"list,omitempty"`   // zamiast pól: lista z funkcji suggest i przycisk przy każdej pozycji
}

type Link struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

type Copy struct {
	Label string `json:"label"`
	Text  string `json:"text"`
}

type Permissions struct {
	HTTP []string `json:"http,omitempty"` // serwery w internecie
	LAN  bool     `json:"lan,omitempty"`  // urządzenia w sieci domowej
	BLE  bool     `json:"ble,omitempty"`  // odbiór komunikatów czujników Bluetooth

	Own     bool `json:"own,omitempty"`     // adresy, które użytkownik sam wpisał w ustawieniach
	Players bool `json:"players,omitempty"` // odtwarzanie na głośnikach i ekranach innych modułów
}

type Manifest struct {
	ID          string      `json:"id"`
	Name        string      `json:"name"`
	Version     string      `json:"version"`
	API         int         `json:"api"`
	Description string      `json:"description"`
	About       string      `json:"about,omitempty"`
	Needs       string      `json:"needs,omitempty"`
	Icon        string      `json:"icon,omitempty"`
	Permissions Permissions `json:"permissions"`
	Settings    []Field     `json:"settings,omitempty"`
	Setup       []Step      `json:"setup,omitempty"`
}

// Package to moduł gotowy do uruchomienia; w tej postaci leży też w sklepie.
type Package struct {
	Manifest Manifest `json:"manifest"`
	Code     string   `json:"code"`
}

var idRE = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}$`)
var hostRE = regexp.MustCompile(`^(\*\.)?[a-z0-9-]+(\.[a-z0-9-]+)+$`) // „*.” na początku znaczy: wszystkie poddomeny

// ParseVersion czyta wersję w postaci 1.2.3.
func ParseVersion(s string) ([3]int, error) {
	var v [3]int
	parts := strings.Split(strings.TrimPrefix(s, "v"), ".")
	if len(parts) != 3 {
		return v, fmt.Errorf("wersja %q powinna mieć postać 1.2.3", s)
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return v, fmt.Errorf("wersja %q powinna mieć postać 1.2.3", s)
		}
		v[i] = n
	}
	return v, nil
}

// Newer mówi, czy wersja a jest nowsza od b.
func Newer(a, b string) bool {
	x, err := ParseVersion(a)
	if err != nil {
		return false
	}
	y, err := ParseVersion(b)
	if err != nil {
		return true
	}
	for i := range x {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return false
}

func (m *Manifest) Validate() error {
	if !idRE.MatchString(m.ID) || m.ID == "core" {
		return fmt.Errorf("niedozwolony identyfikator modułu %q", m.ID)
	}
	if m.Name == "" {
		return errors.New("moduł nie ma nazwy")
	}
	if _, err := ParseVersion(m.Version); err != nil {
		return err
	}
	if m.API < 1 || m.API > APIVersion {
		return fmt.Errorf("moduł %s wymaga nowszej wersji systemu", m.Name)
	}
	for _, h := range m.Permissions.HTTP {
		if !hostRE.MatchString(h) {
			return fmt.Errorf("niedozwolony adres serwera %q", h)
		}
	}
	for _, s := range m.Setup {
		if s.Link != nil && !strings.HasPrefix(s.Link.URL, "https://") {
			return fmt.Errorf("niedozwolony odnośnik %q", s.Link.URL)
		}
	}
	return nil
}

func ParsePackage(b []byte) (Package, error) {
	var p Package
	if err := json.Unmarshal(b, &p); err != nil {
		return p, err
	}
	if p.Code == "" {
		return p, errors.New("moduł nie zawiera kodu")
	}
	return p, p.Manifest.Validate()
}

// ValidID mówi, czy tekst może być identyfikatorem modułu (i nazwą katalogu).
func ValidID(id string) bool { return idRE.MatchString(id) && id != "core" }

// removes mówi, czy ten krok usuwa urządzenia albo odłącza konto.
func (m *Manifest) removes(step string) bool {
	return step == "logout" || slices.ContainsFunc(m.Setup, func(s Step) bool { return s.ID == step && s.List })
}
