package panel

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUSB(t *testing.T) {
	for name, up := range map[string]string{"1-1": "usb1", "1-1.4": "1-1", "1-1.4.2": "1-1.4", "usb1": "", "": ""} {
		if got := usbParent(name); got != up {
			t.Errorf("%s: %q", name, got)
		}
	}
	dir := t.TempDir()
	for _, n := range []string{"usb1", "1-0:1.0", "1-1", "1-1:1.0", "1-1.1", "1-1.1:1.0", "1-1.2"} {
		if err := os.Mkdir(filepath.Join(dir, n), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if !aloneIn(dir, "1-1") || aloneIn(dir, "1-1.1") || !aloneIn(dir, "2-1") {
		t.Error("sąsiedzi na koncentratorze")
	}
	if err := replugIn(dir, "1-1.1", 0); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"unbind", "bind"} {
		if b, _ := os.ReadFile(filepath.Join(dir, f)); string(b) != "1-1" {
			t.Errorf("%s: %q", f, b)
		}
	}
	if replugIn(dir, "usb1", 0) == nil {
		t.Error("główny koncentrator nie ma nadrzędnego")
	}
	got := usbLines("<6>[ 1.0] usb 1-1: new device\n<6>[ 2.0] EXT4-fs\n<3>[ 3.0] usb 1-1: USB disconnect\n<4>[ 4.0] Under-voltage detected!\n")
	if strings.Join(got, "|") != "[ 1.0] usb 1-1: new device|[ 3.0] usb 1-1: USB disconnect|[ 4.0] Under-voltage detected!" {
		t.Errorf("%q", got)
	}
}
