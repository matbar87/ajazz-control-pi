package web

import (
	"encoding/json"
	"errors"
	"image"
	"os"
	"path/filepath"
	"slices"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/lang"
	"github.com/matbar87/klikaros/internal/modules"
	"github.com/matbar87/klikaros/internal/render"
)

// Backup zapisuje i wczytuje kopię ustawień: układ, moduły i ich klucze. Bez hasła i Wi-Fi.
type Backup struct {
	Cfg     *config.Store
	Modules *modules.Manager
	Logo    string // plik z obrazem startowym ekranu na GPIO
}

type backupFile struct {
	Format  int                        `json:"ajazzKopia"`
	Config  config.Config              `json:"config"`
	Data    map[string]json.RawMessage `json:"data"`           // dane modułów
	Icons   map[string][]byte          `json:"icons"`          // własne ikony
	Package map[string]json.RawMessage `json:"packages"`       // moduły ze sklepu
	Logo    []byte                     `json:"logo,omitempty"` // własny obraz startowy ekranu na GPIO
}

func (b *Backup) Export() ([]byte, error) {
	f := backupFile{Format: 1, Config: b.Cfg.Get(), Data: map[string]json.RawMessage{}, Package: map[string]json.RawMessage{}}
	f.Config.Password, f.Config.Home = "", config.Home{}
	dirs, _ := os.ReadDir(b.Modules.Dir) // dołączony panel nie uruchamia modułów, ale ich dane nadal tu są
	for _, d := range dirs {
		id := d.Name()
		if !d.IsDir() || !modules.ValidID(id) {
			continue
		}
		for name, dst := range map[string]map[string]json.RawMessage{"data.json": f.Data, "package.json": f.Package} {
			if x, err := os.ReadFile(filepath.Join(b.Modules.Dir, id, name)); err == nil && json.Valid(x) {
				if p, err := modules.ParsePackage(x); name == "package.json" && (err != nil || p.Manifest.ID != id) {
					continue // moduł dla innej wersji systemu; z nim kopia nie dałaby się wczytać
				}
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
	if slices.ContainsFunc(f.Config.Screens, func(x config.Screen) bool { return x.Logo != "" }) {
		f.Logo, _ = os.ReadFile(b.Logo)
	}
	return json.MarshalIndent(f, "", " ")
}

// Import podmienia ustawienia. Program trzeba potem uruchomić ponownie.
// stopped mówi, że moduły zostały już zatrzymane, więc restart jest konieczny także po błędzie.
func (b *Backup) Import(raw []byte) (stopped bool, err error) {
	var f backupFile
	f.Config.Panel = config.Default().Panel // starsze kopie nie mają jeszcze wygaszacza
	f.Config.Lang = lang.PL                 // ani języka, bo był tylko polski
	if err := json.Unmarshal(raw, &f); err != nil || f.Format != 1 {
		return false, errors.New(lang.T("to nie jest kopia ustawień panelu"))
	}
	if !lang.OK(f.Config.Lang) {
		f.Config.Lang = lang.Get()
	}
	if err := f.Config.Validate(); err != nil {
		return false, err
	}
	for id, x := range f.Package {
		if p, err := modules.ParsePackage(x); err != nil || p.Manifest.ID != id {
			return false, errors.New(lang.T("kopia zawiera uszkodzony moduł"))
		}
	}
	for id := range f.Data {
		if !modules.ValidID(id) {
			return false, errors.New(lang.T("kopia zawiera niedozwoloną nazwę modułu"))
		}
	}
	if !render.Custom.Fits(len(f.Icons)) {
		return false, errors.New(lang.T("kopia ma za dużo własnych ikon"))
	}
	for n, x := range f.Icons {
		if err := render.Custom.Restore(n, x); err != nil {
			return false, err
		}
	}
	if len(f.Logo) > 0 {
		if _, err := render.Picture(f.Logo, image.Pt(8, 8), false); err != nil {
			return false, err
		}
	}
	// Najpierw wszystko trafia na kartę pod tymczasowymi nazwami, bo zapis może się nie udać.
	var staged []string
	defer func() {
		for _, p := range staged {
			os.Remove(p + ".nowy")
		}
	}()
	for name, src := range map[string]map[string]json.RawMessage{"data.json": f.Data, "package.json": f.Package} {
		for id, x := range src {
			p := filepath.Join(b.Modules.Dir, id, name)
			if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
				return false, err
			}
			staged = append(staged, p)
			if err := config.WriteFile(p+".nowy", x); err != nil {
				return false, err
			}
		}
	}
	if len(f.Logo) > 0 {
		staged = append(staged, b.Logo)
		if err := config.WriteFile(b.Logo+".nowy", f.Logo); err != nil {
			return false, err
		}
	}
	b.Modules.StopAll()
	if err := b.Cfg.Update(func(c *config.Config) error {
		pass, home := c.Password, c.Home
		for _, x := range append([]config.Screen{{Panel: c.Panel}}, c.Screens...) { // logo zmienione po zrobieniu kopii nadal jest w panelu
			if at, ok := f.Config.Of(x.ID); ok && x.Panel.OwnLogo {
				at.Panel.OwnLogo = true
			}
		}
		*c = f.Config
		c.Password, c.Home = pass, home // kopia może pochodzić z innego panelu
		return nil
	}); err != nil {
		return true, err
	}
	for _, p := range staged {
		err = errors.Join(err, os.Rename(p+".nowy", p))
	}
	for _, n := range render.Custom.List() { // ikon spoza kopii nic już nie używa
		if _, ok := f.Icons[n]; !ok {
			err = errors.Join(err, render.Custom.Remove(n))
		}
	}
	return true, err
}
