package modules

import (
	"encoding/json"
	"testing"
)

func TestPick(t *testing.T) {
	only := map[string]any{"items": map[string]any{"album": map[string]any{"name": int64(1), "images": int64(1)}}, "total": int64(1)}
	star := map[string]any{"a": int64(1), "*": map[string]any{"x": int64(1)}}
	if got := string(pick([]byte(`{"a":{"y":1},"b":{"x":2,"y":3},"c":4}`), star)); got != `{"a":{"y":1},"b":{"x":2},"c":4}` {
		t.Error("gwiazdka:", got)
	}
	for in, want := range map[string]string{
		`{"href":"x","items":[{"at":1,"album":{"tracks":{"items":[{"name":"nie"}]},"name":"Pły\"ta {[,","images":[{"url":"u","width":3.5e2}]}},null],"total": 2 }`: `{"items":[{"album":{"name":"Pły\"ta {[,","images":[{"url":"u","width":3.5e2}]}},null],"total":2}`,
		` {"a":1} `:          `{}`,
		`[]`:                 `[]`,
		`{"items":null}`:     `{"items":null}`,
		`{"items":{}}`:       `{"items":{}}`,
		`[{"total":1},2]`:    `[{"total":1},2]`,
		`"tekst"`:            `"tekst"`,
		``:                   ``,
		`{"items":[`:         `{"items":[`,
		`{"items":[1,]}`:     `{"items":[1,]}`,
		`{"a":"\`:            `{"a":"\`,
		`{"total":1} x`:      `{"total":1} x`,
		`<html>błąd</html>`:  `<html>błąd</html>`,
		`{"total":1,"a":}`:   `{"total":1,"a":}`,
		`{"total" 1}`:        `{"total" 1}`,
		`{"a":{"total":"}`:   `{"a":{"total":"}`,
		`{"error":{"a":[]}}`: `{}`,
		"{\"x\":[\x01]}":     "{\"x\":[\x01]}", // kiedyś bez końca
		"{\"x\":\x01}":       "{\"x\":\x01}",
	} {
		if got := string(pick([]byte(in), only)); got != want {
			t.Errorf("%s: %s, a miało być %s", in, got, want)
		}
	}
}

func FuzzPick(f *testing.F) {
	f.Add("{\"x\":[\x01]}")
	f.Add(`{"items":[{"album":{"name":"x"}}],"b":[1,"\"",true]}`)
	only := map[string]any{"items": map[string]any{"album": map[string]any{"name": int64(1)}}}
	f.Fuzz(func(t *testing.T, s string) {
		out := pick([]byte(s), only)
		if json.Valid([]byte(s)) && !json.Valid(out) {
			t.Errorf("%q zamieniło się w %q", s, out)
		}
	})
}
