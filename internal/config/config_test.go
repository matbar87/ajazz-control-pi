package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestStore(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	name := func(n string) error { return s.Update(func(c *Config) error { c.Pages[0].Name = n; return nil }) }
	for _, n := range []string{"Salon", "Kuchnia"} {
		if err := name(n); err != nil {
			t.Fatal(err)
		}
	}
	reopen := func() (string, error) {
		s, err := Open(dir)
		return s.Get().Pages[0].Name, err
	}
	if n, err := reopen(); n != "Kuchnia" || err != nil {
		t.Errorf("po zapisie: %q %v", n, err)
	}

	// Odrzucona zmiana nie zostaje ani w pamięci, ani na karcie.
	if err := name("  "); err == nil {
		t.Error("przyjęto stronę bez nazwy")
	}
	if s.Update(func(c *Config) error { c.Pages = nil; return errors.New("nie") }) == nil || s.Get().Pages[0].Name != "Kuchnia" {
		t.Error("odrzucona zmiana została w pamięci")
	}
	// Kopia z Get nie może zmieniać ustawień.
	c := s.Get()
	c.Pages[0].Name = "x"
	c.Modules["tuya"] = &Module{}
	if g := s.Get(); g.Pages[0].Name != "Kuchnia" || len(g.Modules) != 0 {
		t.Error("Get zwraca wspólne dane")
	}

	// Uszkodzony plik: wraca poprzednia wersja, a błąd jest zgłoszony. Kolejny zapis nie psuje kopii.
	file := filepath.Join(dir, "config.json")
	if err := os.WriteFile(file, []byte(`{"pages":[{"na`), 0o600); err != nil {
		t.Fatal(err)
	}
	if n, err := reopen(); n != "Salon" || err == nil {
		t.Errorf("po uszkodzeniu: %q %v", n, err)
	}
	s, _ = Open(dir)
	if err := s.Update(func(c *Config) error { c.TimeZone = "UTC"; return nil }); err != nil {
		t.Fatal(err)
	}
	os.Remove(file)
	if n, _ := reopen(); n != "Salon" {
		t.Errorf("kopia nadpisana uszkodzonym plikiem: %q", n)
	}
	os.Remove(file + ".bak")
	if n, err := reopen(); n != "Dom" || err != nil {
		t.Errorf("bez plików: %q %v", n, err)
	}
}

func TestValidate(t *testing.T) {
	l := Layout{Pages: []Page{{Name: " A "}, {Name: "B"}}, Scenes: []Scene{{Name: "S"}}}
	if err := l.Check(Main); err != nil || l.Pages[0].Name != "A" || l.Pages[0].ID == "" || l.Pages[0].ID == l.Pages[1].ID || l.Scenes[0].ID == "" {
		t.Errorf("%+v %v", l, err)
	}
	for name, l := range map[string]Layout{
		"bez stron":        {},
		"dwie takie same":  {Pages: []Page{{ID: "a", Name: "A"}, {ID: "a", Name: "B"}}},
		"scena bez nazwy":  {Pages: []Page{{Name: "A"}}, Scenes: []Scene{{}}},
		"za dużo stron":    {Pages: make([]Page, 51)},
		"dwie takie sceny": {Pages: []Page{{Name: "A"}}, Scenes: []Scene{{ID: "s", Name: "A"}, {ID: "s", Name: "B"}}},
	} {
		if l.Check(Main) == nil {
			t.Error("przyjęto: " + name)
		}
	}
}

// Usunięte działanie przycisku lub pokrętła nie wraca po ponownym uruchomieniu.
func TestRemovedDefaults(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s.Get().Rounds[0] == nil || s.Get().Knobs[2] == nil {
		t.Fatal("brak ustawień pierwszego uruchomienia")
	}
	if err := s.Update(func(c *Config) error {
		c.Knobs[2] = &Control{Turn: &Turn{Entity: "sonos:x", Level: "volume"}}
		c.Rounds[0], c.Rounds[1] = &Control{}, nil
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	s, _ = Open(dir)
	if c := s.Get(); c.Knobs[2].Press != nil || c.Knobs[2].Turn.Step != 0 || c.Rounds[0].Press != nil || c.Rounds[1] != nil || c.Rounds[2] == nil {
		t.Errorf("wróciły ustawienia domyślne: %+v %+v", c.Knobs[2], c.Rounds)
	}
}
