package core

import (
	"strings"
	"testing"
)

// Odczyty urządzenia chowają się za nim, zamiast wydłużać listę.
func TestParts(t *testing.T) {
	r, _, _ := setup(t, true)
	r.SetEntities("m", []Entity{
		{ID: "a", Name: "Pralka", Kind: "switch", State: "on", Actions: []Choice{{ID: "toggle", Label: "Przełącz"}}},
		{ID: "a.w", Name: "Pralka: moc", Label: "Pralka", Kind: "value", State: "info", Of: "a", Part: "Moc"},
		{ID: "a.v", Name: "Pralka: napięcie", Kind: "value", State: "info", Of: "a", Part: "Napięcie"},
		{ID: "b", Name: "Lampa", Kind: "light", State: "on", Actions: []Choice{{ID: "toggle", Label: "Przełącz"}}},
		{ID: "c", Name: "Sierota", Kind: "value", State: "info", Of: "nie ma", Part: "Sierota"},
	})
	r.mu.Lock()
	r.names = map[string]string{"m:a": "Bosch"}
	r.startEdit()
	r.edit.title = r.edit.title.AddDate(-1, 0, 0)
	r.edit.key = 2
	if x, _ := r.entity("m:a.w"); x.Name != "Bosch: moc" || x.Label != "Bosch" || x.Orig != "" {
		t.Errorf("nazwa odczytu: %+v", x)
	}
	names := func() string {
		var out []string
		for _, x := range r.editTiles() {
			out = append(out, strings.TrimSpace(x.look.Text+x.look.Label))
		}
		return strings.Join(out, "|")
	}
	r.edit.group = "m"
	r.edit.show(viewDevices)
	if got := names(); got != "Bosch ›|Lampa|Sierota" {
		t.Error(got)
	}
	r.editTiles()[0].do()
	if got := names(); r.edit.view != viewParts || got != "Bosch|Moc|Napięcie" {
		t.Error(r.edit.view, got)
	}
	r.editBack()
	if r.edit.view != viewDevices {
		t.Error("cofanie")
	}
	r.editTiles()[0].do()
	r.editTiles()[1].do()
	k := r.editPage().Keys[2]
	if k == nil || k.Entity != "m:a.w" || k.Press != nil {
		t.Errorf("klawisz: %+v", k)
	}
	r.mu.Unlock()

}
