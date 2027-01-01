package update

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// Repozytorium zmienia nazwę po wydaniu 2.0.0, więc panel musi je znaleźć przed zmianą i po niej.
func TestRepoName(t *testing.T) {
	for name, want := range map[string][]string{Repo: {Repo}, OldRepo: {Repo, OldRepo}, "nikt/nic": {Repo, OldRepo}} {
		var asked []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			repo := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/repos/"), "/plik")
			asked = append(asked, repo)
			if repo != name {
				http.NotFound(w, r)
				return
			}
			w.Write([]byte("dane"))
		}))
		c := &Client{HTTP: srv.Client(), API: srv.URL}
		b, err := c.get(context.Background(), srv.URL+"/repos/"+Repo+"/plik", 100)
		srv.Close()
		if found := name != "nikt/nic"; (err == nil) != found || found && string(b) != "dane" {
			t.Errorf("%s: %q, %v", name, b, err)
		}
		if !slices.Equal(asked, want) {
			t.Errorf("%s: pytania %q", name, asked)
		}
	}
}
