package web

import (
	"encoding/json"
	"net/http"

	"github.com/matbar87/klikaros/internal/lang"
)

// manifest opisuje konfigurator jako aplikację do zainstalowania. Przy kilku panelach w domu ikony różnią się nazwą.
func (s *Server) manifest(w http.ResponseWriter, _ *http.Request) {
	name, short := "KlikarOS", "KlikarOS"
	if n := s.Cfg.Get().Home.Name; n != "" {
		name, short = name+" – "+n, n
	}
	icon := func(src, size, typ, purpose string) map[string]string {
		return map[string]string{"src": src, "sizes": size, "type": typ, "purpose": purpose}
	}
	link := func(name, part string) map[string]string { return map[string]string{"name": name, "url": "/#" + part} }
	w.Header().Set("Content-Type", "application/manifest+json")
	w.Header().Set("Cache-Control", "no-cache")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"id": "/", "start_url": "/", "scope": "/", "name": name, "short_name": short, "lang": lang.Get(),
		"display": "standalone", "background_color": "#14202e", "theme_color": "#14202e",
		"icons":     []any{icon("icon-512.png", "512x512", "image/png", "any"), icon("icon.png", "192x192", "image/png", "any"), icon("icon-mask.png", "512x512", "image/png", "maskable")},
		"shortcuts": []any{link(lang.T("Układ"), "uklad"), link(lang.T("Urządzenia"), "urzadzenia"), link("System", "system")},
	})
}
