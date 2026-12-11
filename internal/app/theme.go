package app

import (
	"fmt"
	"time"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/tide/term"
	"github.com/zo-ll/trex/internal/rexapi"
)

// Programs ask their terminal for its colors, to fit in or to choose between
// light and dark. The Rex server answers them, so trex tells it the colors of
// the host terminal.

// colorWait is how long trex waits for the colors of the host.
const colorWait = time.Second

// queryColors asks the host for its colors.
func (a *app) queryColors() {
	term.QueryColors(a.out)
	a.asked++
	a.askedAt = time.Now()
}

// noHostColors runs after colorWait. If the host did not tell its colors, the
// blocks get the built-in ones: those of the last host may not fit this one. An
// answer that comes later still counts.
func (a *app) noHostColors() {
	if a.theme == nil {
		a.setTheme(map[string]any{})
	}
}

// hostColor takes an answer to term.QueryColors. The background comes last, so
// the theme is complete then.
func (a *app) hostColor(c input.Color) {
	a.colors[c.Index] = c
	if c.Index != input.ColorBackground {
		return
	}
	a.asked = max(a.asked-1, 0)
	theme := map[string]any{}
	hex := func(c input.Color) string { return fmt.Sprintf("%02x%02x%02x", c.R, c.G, c.B) }
	for name, i := range map[string]int{"foreground": input.ColorForeground, "background": input.ColorBackground, "cursor": input.ColorCursor} {
		if c, ok := a.colors[i]; ok {
			theme[name] = hex(c)
		}
	}
	var palette []string
	for i := range 256 {
		if c, ok := a.colors[i]; ok {
			palette = append(palette, fmt.Sprintf("%d=%s", i, hex(c)))
		}
	}
	if palette != nil {
		theme["palette"] = palette
	}
	// No scheme: the server sees from the background whether it is light.
	a.setTheme(theme)
}

// setTheme sends a new theme to all blocks in the view.
func (a *app) setTheme(theme map[string]any) {
	a.theme, a.themed = theme, map[string]bool{}
	inView := map[string]bool{}
	if a.view != nil {
		for i := range a.view.Windows {
			for _, id := range a.view.Windows[i].Blocks() {
				inView[id] = true
			}
		}
	}
	a.sendTheme(inView)
}

// sendTheme sends the theme to the blocks in the view that do not have it. A
// block takes the theme of its owner, and the server keeps that of the others
// for when they become the owner.
func (a *app) sendTheme(inView map[string]bool) {
	for id := range a.themed {
		if !inView[id] {
			delete(a.themed, id)
		}
	}
	if a.theme == nil {
		return
	}
	for id := range inView {
		if !a.themed[id] {
			a.themed[id] = true
			a.send(rexapi.TerminalCreator+".set_theme", map[string]any{"block_id": id, "args": a.theme})
		}
	}
}
