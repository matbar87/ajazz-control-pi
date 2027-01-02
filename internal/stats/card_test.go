package stats

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCard(t *testing.T) {
	var out bytes.Buffer
	log.SetOutput(&out)
	defer log.SetOutput(os.Stderr)
	dir := filepath.Join(t.TempDir(), "data")
	text := "<6>[ 1.0] mmc0: new high speed SDHC card at address 59b4\n<6>[ 2.0] EXT4-fs (mmcblk0p2): mounted filesystem r/w, errors=remount-ro\n<3>[ 2.5] usb 1-1: error -71\n"
	calls := 0
	c := &Card{dir: dir, kernel: func() string { return text }, OnChange: func() { calls++ }}
	c.check() // katalogu nie ma, ale bez błędu jądra nie próbuje zapisu
	if c.Broken() || calls != 0 || out.Len() != 0 {
		t.Fatal(c.Broken(), calls, out.String())
	}
	text += "<3>[ 402.1] mmc0: card 59b4 removed\n<3>[ 402.2] I/O error, dev mmcblk0, sector 8 op 0x1\n"
	c.check()
	c.check()
	if s := out.String(); !c.Broken() || calls != 1 || strings.Count(s, "removed") != 1 || !strings.Contains(s, "[ 402.2] I/O error") || strings.Contains(s, "<3>") {
		t.Fatal(c.Broken(), calls, s)
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	c.check()
	left, _ := os.ReadDir(dir)
	if c.Broken() || calls != 2 || len(left) != 0 {
		t.Fatal(c.Broken(), calls, left)
	}
	c.missing = true
	if !c.Broken() {
		t.Error("brak partycji z ustawieniami")
	}
	c.missing = false
	text += "<4>[ 500.1] mmc0: timeout waiting for hardware interrupt.\n" // błąd, po którym karta działa dalej
	if c.check(); c.Broken() || calls != 2 || !strings.Contains(out.String(), "[ 500.1]") {
		t.Fatal(c.Broken(), calls)
	}
}
