package main

import (
	"io"
	"net/http"
	"os/exec"
)

// shell wykonuje polecenie testu w systemie gościa. Atrapa nigdy nie trafia do prawdziwego obrazu.
func shell(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	c := exec.Command("/bin/sh", "-c", string(b))
	c.Stdout, c.Stderr = w, w
	if err := c.Run(); err != nil {
		_, _ = io.WriteString(w, "\n[błąd: "+err.Error()+"]")
	}
}
