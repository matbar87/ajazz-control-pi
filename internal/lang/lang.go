// Package lang tłumaczy teksty dla człowieka. Kluczem jest polski tekst z kodu, więc polskiego słownika nie ma.
package lang

import (
	_ "embed"
	"encoding/json"
	"strconv"
	"strings"
	"sync/atomic"
)

const (
	PL = "pl"
	EN = "en"
)

//go:embed en.json
var file []byte

var english = func() map[string]string {
	var m map[string]string
	if err := json.Unmarshal(file, &m); err != nil {
		panic(err)
	}
	return m
}()

var polish atomic.Bool

func init() { polish.Store(true) } // dopóki nikt nie wybierze języka, zostają teksty z kodu

// Set wybiera język całego systemu.
func Set(code string) { polish.Store(code != EN) }

// Get podaje wybrany język.
func Get() string {
	if polish.Load() {
		return PL
	}
	return EN
}

// OK mówi, czy system zna ten język.
func OK(code string) bool { return code == PL || code == EN }

// T tłumaczy tekst na wybrany język. Nieznany zostaje bez zmian.
func T(s string) string { return From(english, s) }

// In tłumaczy tekst na podany język.
func In(code, s string) string {
	if t, ok := english[s]; ok && code == EN {
		return t
	}
	return s
}

// From tłumaczy tekst słownikiem modułu.
func From(dict map[string]string, s string) string {
	if t, ok := dict[s]; ok && !polish.Load() {
		return t
	}
	return s
}

// Err to stały błąd. Tłumaczy się dopiero przy pokazaniu, bo zmienne powstają, zanim wiadomo, jaki jest język.
type Err string

func (e Err) Error() string { return T(string(e)) }

// Number zapisuje liczbę ze znakiem dziesiętnym wybranego języka.
func Number(f float64, prec int) string {
	s := strconv.FormatFloat(f, 'f', prec, 64)
	if polish.Load() {
		s = strings.Replace(s, ".", ",", 1)
	}
	return s
}
