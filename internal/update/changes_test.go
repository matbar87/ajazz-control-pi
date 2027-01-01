package update

import (
	"os"
	"strings"
	"testing"
)

func TestChanges(t *testing.T) {
	const text = "1.4.7\n- C\n\n1.4.6\n- B1\n- B2\n\n1.4.5\n- A\n"
	for since, want := range map[string]string{
		"1.4.6": "- C",
		"1.4.5": "Wersja 1.4.7\n- C\n\nWersja 1.4.6\n- B1\n- B2",
		"1.4.7": "",
		"dev":   "Wersja 1.4.7\n- C\n\nWersja 1.4.6\n- B1\n- B2\n\nWersja 1.4.5\n- A",
	} {
		if got := Changes(text, since); got != want {
			t.Errorf("od %s: %q", since, got)
		}
	}
	if got := (&Release{Notes: "wspólny"}).NotesSince("1.4.6"); got != "wspólny" {
		t.Errorf("stare wydanie: %q", got)
	}
}

// Plik WERSJA: numery od najnowszego, pod każdym opis.
func TestVersionFile(t *testing.T) {
	b, err := os.ReadFile("../../WERSJA")
	if err != nil {
		t.Fatal(err)
	}
	last, notes := "", 0
	for i, l := range append(strings.Split(strings.TrimSpace(string(b)), "\n"), "0.0.0") {
		switch {
		case versionRE.MatchString(l):
			if last != "" && (notes == 0 || Changes(l+"\n- x", last) != "") {
				t.Errorf("wiersz %d: przed %s nie ma opisu albo kolejność jest zła", i+1, l)
			}
			last, notes = l, 0
		case strings.HasPrefix(l, "- ") && last != "":
			notes++
		case l != "":
			t.Errorf("wiersz %d: %q", i+1, l)
		}
	}
}
