package core

import (
	"fmt"
	"unicode/utf8"

	"github.com/matbar87/klikaros/internal/config"
	"github.com/matbar87/klikaros/internal/lang"
	"github.com/matbar87/klikaros/internal/render"
)

// Ustawianie klawiszy i sterowanie urządzeniem działają tak samo: naciska się to, co widać. Lewy dolny klawisz
// i lewy okrągły przycisk cofają, a dalsze kafelki są pod prawym dolnym klawiszem.

const (
	backKey = 3
	nextKey = 5
)

type tile struct {
	look render.Look
	do   func() // nil: kafelek tylko informuje
}

func back(label string) render.Look { return render.Look{State: "nav", Icon: "prev", Label: label} }

// grid rozkłada kafelki na strony. Pola z first są na pierwszej stronie zajęte. Zwraca stronę page i liczbę stron.
func grid(tiles []tile, first [config.Keys]bool, page int, stepBack func()) (out [config.Keys]tile, shown, pages int) {
	free := func(p int, all bool) (list []int) {
		for i := range config.Keys {
			if i != backKey && (all || i != nextKey) && (p > 0 || !first[i]) {
				list = append(list, i)
			}
		}
		return
	}
	pages = 1
	if head := len(free(0, false)); len(tiles) > len(free(0, true)) {
		per := len(free(1, false))
		pages += (len(tiles) - head + per - 1) / per
	}
	shown = min(max(page, 0), pages-1)
	for p := 0; p <= shown; p++ {
		for _, i := range free(p, pages == 1) {
			if len(tiles) == 0 {
				break
			}
			if p == shown {
				out[i] = tiles[0]
			}
			tiles = tiles[1:]
		}
	}
	out[backKey] = tile{back(lang.T("Wstecz")), stepBack}
	if pages > 1 {
		out[nextKey].look = render.Look{State: "nav", Icon: "next", Label: fmt.Sprintf("%d z %d", shown+1, pages)}
	}
	return
}

func (e *Engine) gridLooks(tiles [config.Keys]tile) (o Looks) {
	for i, t := range tiles {
		if o[i] = t.look; o[i].State == "" {
			o[i].State = "empty"
		}
		o[i].Theme = e.pcfg.Theme
	}
	return
}

// named to kafelek z ikoną, a gdy nazwa się pod nią nie zmieści, sama nazwa w kilku wierszach.
func named(icon, name string) render.Look {
	if icon == "" || utf8.RuneCountInString(name) > 12 {
		return render.Look{State: "info", Text: name}
	}
	return render.Look{State: "info", Icon: icon, Label: name}
}
