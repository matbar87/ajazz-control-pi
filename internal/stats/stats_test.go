package stats

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestRead(t *testing.T) {
	dir := t.TempDir()
	put := func(f, s string) {
		t.Helper()
		p := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	l := &Log{root: dir, data: dir}
	if s := l.read(); s[CPU] != none || s[RAM] != none || s[Temp] != none || s[Disk] < 0 || s[Disk] > 100 {
		t.Errorf("bez plików: %v", s)
	}
	put("proc/stat", "cpu  100 0 100 700 100 0 0 0 0 0\ncpu0 1 1\n")
	put("proc/meminfo", "MemTotal:         400000 kB\nMemFree:           1000 kB\nMemAvailable:     300000 kB\n")
	put("sys/class/thermal/thermal_zone0/temp", "47160\n")
	put("proc/uptime", "3661.5 100.0\n")
	l.read()
	put("proc/stat", "cpu  130 0 110 740 120 0 0 0 0 0\n") // 40 ze 100
	s := l.read()
	if s[CPU] != 40 || s[RAM] != 25 || s[Temp] != 47.16 || l.memUsed != 100000<<10 {
		t.Errorf("pomiar: %v", s)
	}
	l.add(s)
	if v := l.View(); v.Uptime != 3661 || v.Step != 1 || v.Temp.Now != 47.2 || v.RAM.Total != 400000<<10 || !slices.Equal(v.CPU.Points, []float64{40}) {
		t.Errorf("widok: %+v", v)
	}
}

func TestDay(t *testing.T) {
	l := New(".")
	if v := l.View(); v.CPU != nil {
		t.Error("nie ma jeszcze pomiaru")
	}
	minute := func(cpu float64) {
		for i := range 12 {
			s := sample{1, 20, 30, none}
			if i == 5 {
				s[CPU] = cpu
			}
			l.add(s)
		}
	}
	minute(99)
	for range 9 {
		minute(2)
	}
	if v := l.View(); v.Step != 1 || len(v.CPU.Points) != 10 || v.CPU.Points[0] != 99 || v.CPU.Now != 1 || v.Temp != nil {
		t.Errorf("%+v", v)
	}
	for range minutes - 10 {
		minute(2)
	}
	if v := l.View(); v.Step != 5 || len(v.CPU.Points) != points || v.CPU.Points[0] != 99 || v.CPU.Points[1] != 2 {
		t.Errorf("doba: %d %d %v", v.Step, len(v.CPU.Points), v.CPU.Points[:2])
	}
	l.add(sample{77, 20, 30, none}) // niepełna minuta
	minute(2)
	if v := l.View(); v.CPU.Points[0] == 99 || v.CPU.Points[len(v.CPU.Points)-1] != 77 || len(l.rows) != minutes || len(v.CPU.Points) > points+1 {
		t.Errorf("po dobie: %v", v.CPU.Points[len(v.CPU.Points)-2:])
	}
}
