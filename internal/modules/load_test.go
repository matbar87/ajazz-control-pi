package modules

import "testing"

// Prawdziwa odpowiedź Spotify ma do każdego albumu wszystkie utwory i listy krajów. Moduł ma z niej dostać tylko to, czego używa.
func TestSpotifyBig(t *testing.T) {
	r := newRig(t)
	fake(t, obj{"spotify": obj{"playing": true, "device": true, "track": "Pierwszy", "down": false, "big": true, "context": obj{"uri": "spotify:album:a2"}}})
	defer fake(t, obj{"spotify": obj{"big": false}})
	r.m.Host.Load = func(string) map[string]any { return obj{"auth": obj{"refresh": "R1"}, "client": "ID"} }
	if err := r.m.Configure("spotify", obj{}); err != nil {
		t.Fatal(err)
	}
	r.until("biblioteka", func() bool {
		return len(r.ent("spotify:player").Lists) == 3 && r.ent("spotify:pl.p49").Name != ""
	})
}
