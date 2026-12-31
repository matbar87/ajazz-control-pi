package web

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/matbar87/ajazz-control-pi/internal/config"
	"github.com/matbar87/ajazz-control-pi/internal/modules"
	"github.com/matbar87/ajazz-control-pi/internal/render"
)

// Backup zapisuje i wczytuje kopię ustawień: układ, moduły i ich klucze. Bez hasła i Wi-Fi.
type Backup struct {
	Cfg     *config.Store
	Modules *modules.Manager
}

type backupFile struct {
	Format  int                        `json:"ajazzKopia"`
	Config  config.Config              `json:"config"`
	Data    map[string]json.RawMessage `json:"data"`     // dane modułów
	Icons   map[string][]byte          `json:"icons"`    // własne ikony
	Package map[string]json.RawMessage `json:"packages"` // moduły ze sklepu
}

func (b *Backup) Export() ([]byte, error) {
	f := backupFile{Format: 1, Config: b.Cfg.Get(), Data: map[string]json.RawMessage{}, Package: map[string]json.RawMessage{}}
	f.Config.Password = ""
	for id := range b.Modules.Versions() {
		for name, dst := range map[string]map[string]json.RawMessage{"data.json": f.Data, "package.json": f.Package} {
			if x, err := os.ReadFile(filepath.Join(b.Modules.Dir, id, name)); err == nil && json.Valid(x) {
				dst[id] = x
			}
		}
	}
	f.Icons = map[string][]byte{}
	for _, n := range render.Custom.List() {
		if x, err := render.Custom.File(n); err == nil {
			f.Icons[n] = x
		}
	}
	return json.MarshalIndent(f, "", " ")
}

// Import podmienia ustawienia. Program trzeba potem uruchomić ponownie.
func (b *Backup) Import(raw []byte) error {
	var f backupFile
	if err := json.Unmarshal(raw, &f); err != nil || f.Format != 1 {
		return errors.New("to nie jest kopia ustawień panelu")
	}
	if err := f.Config.Validate(); err != nil {
		return err
	}
	for id, x := range f.Package {
		if p, err := modules.ParsePackage(x); err != nil || p.Manifest.ID != id {
			return errors.New("kopia zawiera uszkodzony moduł")
		}
	}
	for id := range f.Data {
		if !modules.ValidID(id) {
			return errors.New("kopia zawiera niedozwoloną nazwę modułu")
		}
	}
	for _, x := range f.Icons { // nazwa wynika z treści, więc przypisania klawiszy się zgodzą
		if _, err := render.Custom.Add(x); err != nil {
			return err
		}
	}
	b.Modules.StopAll()
	for name, src := range map[string]map[string]json.RawMessage{"data.json": f.Data, "package.json": f.Package} {
		for id, x := range src {
			dir := filepath.Join(b.Modules.Dir, id)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return err
			}
			if err := config.WriteFile(filepath.Join(dir, name), x); err != nil {
				return err
			}
		}
	}
	return b.Cfg.Update(func(c *config.Config) error {
		pass := c.Password
		*c = f.Config
		c.Password = pass
		return nil
	})
}
