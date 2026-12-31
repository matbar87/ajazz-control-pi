package modules

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/matbar87/ajazz-control-pi/internal/core"
	builtin "github.com/matbar87/ajazz-control-pi/modules"
)

// Wzorzec tworzy test/kalendarz.py niezależną biblioteką.
func TestCalendarRules(t *testing.T) {
	pkgs, err := LoadDir(builtin.FS)
	if err != nil {
		t.Fatal(err)
	}
	p := pkgs[slices.IndexFunc(pkgs, func(p Package) bool { return p.Manifest.ID == "calendar" })]
	p.Code += "\nmodule.exports = { setup: (s, i) => parse(i.ics, i.from, i.to).map(e => [e.at, e.title]).sort((a, b) => a[0] - b[0]) };"
	r, err := Start(p, nil, &Host{Status: func(string, string, bool) {}, Entities: func(string, []core.Entity) {}, Load: func(string) map[string]any { return nil }, Zone: func() *time.Location { l, _ := time.LoadLocation("Europe/Warsaw"); return l }})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Stop()
	b, err := os.ReadFile("testdata/kalendarz.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name, Ics string
		From, To  float64
		Want      json.RawMessage
	}
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	var bad int
	for _, c := range cases {
		got, err := r.Setup(context.Background(), "x", map[string]any{"ics": c.Ics, "from": c.From, "to": c.To})
		if err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
		g, _ := json.Marshal(got)
		var a, w any
		_ = json.Unmarshal(g, &a)
		_ = json.Unmarshal(c.Want, &w)
		g, _ = json.Marshal(a)
		x, _ := json.Marshal(w)
		if string(g) != string(x) {
			if bad++; bad < 12 {
				t.Errorf("%s\n mamy:       %.200s\n powinno być: %.200s", c.Name, g, x)
			}
		}
	}
	t.Logf("przypadki: %d, złe: %d", len(cases), bad)
}
