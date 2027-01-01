// Program wydanie przygotowuje podpisane pliki do publikacji na GitHubie.
//
//	wydanie klucz <plik-prywatny>                       tworzy parę kluczy
//	wydanie system <plik WERSJA> <paczka.tar> <katalog>  opis i podpis obrazu systemu
//	wydanie sklep <katalog-modułów> <katalog>           katalog i paczki modułów
//
// Klucz prywatny czyta ze zmiennej AJAZZ_KLUCZ.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/matbar87/klikaros/internal/modules"
	"github.com/matbar87/klikaros/internal/update"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "Błąd:", err)
		os.Exit(1)
	}
}

func run(a []string) error {
	switch {
	case len(a) == 2 && a[0] == "klucz":
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return err
		}
		fmt.Println(base64.StdEncoding.EncodeToString(pub))
		return os.WriteFile(a[1], []byte(base64.StdEncoding.EncodeToString(priv.Seed())+"\n"), 0o600)
	case len(a) == 4 && a[0] == "system":
		return system(a[1], a[2], a[3])
	case len(a) == 3 && a[0] == "sklep":
		return store(a[1], a[2])
	}
	return errors.New("użycie: wydanie klucz|system|sklep …")
}

func sign(kind, path string, data []byte) error {
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(os.Getenv("AJAZZ_KLUCZ")))
	if err != nil || len(seed) != ed25519.SeedSize {
		return errors.New("zmienna AJAZZ_KLUCZ nie zawiera klucza prywatnego")
	}
	priv := ed25519.NewKeyFromSeed(seed)
	c, err := update.NewClient(nil)
	if err != nil {
		return err
	}
	if !c.Key.Equal(priv.Public()) {
		return errors.New("klucz prywatny nie pasuje do internal/update/klucz-publiczny.txt")
	}
	sig := ed25519.Sign(priv, update.Message(kind, data))
	return errors.Join(os.WriteFile(path, data, 0o644), os.WriteFile(path+".sig", []byte(base64.StdEncoding.EncodeToString(sig)+"\n"), 0o644))
}

func system(notes, pkg, out string) error {
	text, err := os.ReadFile(notes)
	if err != nil {
		return err
	}
	english, err := os.ReadFile(notes + ".en")
	if err != nil {
		return err
	}
	if first, _, _ := strings.Cut(string(english), "\n"); !strings.HasPrefix(string(text), first+"\n") {
		return errors.New("WERSJA i WERSJA.en zaczynają się od innych wersji")
	}
	if len(text)+len(english) > 32<<10 { // panel przyjmuje opis do 64 KB
		return errors.New("plik WERSJA jest za długi; usuń z niego najstarsze wersje")
	}
	version, _, _ := strings.Cut(string(text), "\n")
	version = strings.TrimSpace(version)
	if _, err := modules.ParseVersion(version); err != nil {
		return err
	}
	f, err := os.Open(pkg)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return err
	}
	b, err := json.Marshal(map[string]any{"version": version, "file": filepath.Base(pkg), "size": n, "sha256": hex.EncodeToString(h.Sum(nil)), "changes": string(text), "changes_en": string(english)})
	if err != nil {
		return err
	}
	return sign(update.KindSystem, filepath.Join(out, "system.json"), b)
}

func store(dir, out string) error {
	pkgs, err := modules.LoadDir(os.DirFS(dir))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	var items []update.Item
	for _, p := range pkgs {
		b, err := json.Marshal(p)
		if err != nil {
			return err
		}
		h := sha256.Sum256(b)
		it := update.Item{Manifest: p.Manifest, File: p.Manifest.ID + "-" + p.Manifest.Version + ".json", Size: int64(len(b)), SHA256: hex.EncodeToString(h[:]), English: p.Labels()}
		if err := os.WriteFile(filepath.Join(out, it.File), b, 0o644); err != nil {
			return err
		}
		items = append(items, it)
	}
	b, err := json.Marshal(map[string]any{"modules": items})
	if err != nil {
		return err
	}
	return sign(update.KindStore, filepath.Join(out, "katalog.json"), b)
}
