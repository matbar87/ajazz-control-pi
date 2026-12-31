package panel

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

// Found to panel znaleziony w systemie.
type Found struct {
	Rev      Revision
	Known    bool   // identyfikator jest na liście obsługiwanych
	Dev      string // np. /dev/hidraw0
	MaxPower string // prąd deklarowany przez panel, np. „500mA”
}

// Find szuka paneli Ajazz. Panel wystawia kilka interfejsów HID; obrazki
// przyjmuje ten ze stroną użycia 0xFFA0.
func Find() ([]Found, error) { return findIn("/sys/class/hidraw", "/dev") }

func findIn(sys, dev string) ([]Found, error) {
	dirs, err := filepath.Glob(filepath.Join(sys, "hidraw*"))
	if err != nil {
		return nil, err
	}
	var out []Found
	for _, d := range dirs {
		vid, pid, ok := hidID(filepath.Join(d, "device", "uevent"))
		if !ok || vid != 0x0300 {
			continue
		}
		desc, err := os.ReadFile(filepath.Join(d, "device", "report_descriptor"))
		if err != nil || !bytes.Contains(desc, []byte{0x06, 0xA0, 0xFF}) {
			continue
		}
		f := Found{Dev: filepath.Join(dev, filepath.Base(d))}
		f.Rev, f.Known = RevisionFor(vid, pid)
		if p, err := filepath.EvalSymlinks(filepath.Join(d, "device")); err == nil {
			// …/1-1/1-1:1.0/0003:0300:3002.0001 → …/1-1
			b, _ := os.ReadFile(filepath.Join(filepath.Dir(filepath.Dir(p)), "bMaxPower"))
			f.MaxPower = strings.TrimSpace(string(b))
		}
		out = append(out, f)
	}
	return out, nil
}

func hidID(path string) (vid, pid uint16, ok bool) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	for s := bufio.NewScanner(f); s.Scan(); {
		if v, found := strings.CutPrefix(s.Text(), "HID_ID="); found {
			var bus, a, b uint32
			if _, err := fmt.Sscanf(v, "%x:%x:%x", &bus, &a, &b); err == nil {
				return uint16(a), uint16(b), true
			}
		}
	}
	return
}

// Open otwiera znaleziony panel.
func Open(f Found) (*Panel, error) {
	file, err := os.OpenFile(f.Dev, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	return New(file, f.Rev), nil
}

// Firmware odczytuje numer oprogramowania panelu; pusty, gdy się nie uda.
func (p *Panel) Firmware() string {
	f, ok := p.rw.(*os.File)
	if !ok {
		return ""
	}
	conn, err := f.SyscallConn()
	if err != nil {
		return ""
	}
	buf := make([]byte, 20)
	buf[0] = 1
	n := uintptr(0)
	_ = conn.Control(func(fd uintptr) {
		// HIDIOCGFEATURE(len) = _IOC(READ|WRITE, 'H', 0x07, len)
		req := uintptr(3)<<30 | uintptr(len(buf))<<16 | uintptr('H')<<8 | 0x07
		r, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(unsafe.Pointer(&buf[0])))
		if e == 0 {
			n = min(r, uintptr(len(buf)))
		}
	})
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7E {
			return -1
		}
		return r
	}, string(buf[:n]))
}
