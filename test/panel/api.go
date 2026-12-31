package main

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
)

// api wysyła zapytanie do konfiguratora z wnętrza systemu, gdy test nie ma z nim połączenia sieciowego.
func api(method, url, body string) {
	const jar = "/tmp/ciastko"
	r, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		fmt.Println("000", err)
		return
	}
	r.Header.Set("X-Ajazz", "1")
	r.Header.Set("Content-Type", "application/json")
	if b, err := os.ReadFile(jar); err == nil {
		r.Header.Set("Cookie", string(b))
	}
	p, err := http.DefaultClient.Do(r)
	if err != nil {
		fmt.Println("000", err)
		return
	}
	for _, c := range p.Cookies() {
		_ = os.WriteFile(jar, []byte(c.Name+"="+c.Value), 0o600)
	}
	b, _ := io.ReadAll(p.Body)
	fmt.Printf("%d %s\n", p.StatusCode, strings.TrimSpace(string(b)))
}
