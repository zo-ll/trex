package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/zo-ll/tide/widget"
	"github.com/zo-ll/trex/internal/rexapi"
	"github.com/zo-ll/trex/internal/style"
)

// look returns the look of a part of the screen, such as status.session.
func (a *app) look(name string) style.Look { return a.style().Look(name) }

// style returns the style in use: the built-in one until the config file
// gives another.
func (a *app) style() *style.Style {
	if a.st == nil {
		a.st = style.Builtin()
	}
	return a.st
}

// loadStyle asks the config file for the style: the result of its trex_style
// action. Without the action, trex uses the built-in style. The keymap and the
// style come from the same file, so trex loads them at the same times.
func (a *app) loadStyle() {
	req := map[string]any{"action": style.Action}
	a.styleLoads++
	if a.sendHook != nil {
		a.sendHook("client.action", req)
		return
	}
	n := a.styleLoads
	a.later(func(ctx context.Context, c *rexapi.Control) func() {
		var r struct {
			Result any `json:"result"`
		}
		err := c.Call(ctx, "client.action", req, &r)
		return func() {
			if n == a.styleLoads { // else a newer load is on its way
				a.applyStyle(r.Result, err)
			}
		}
	})
}

// applyStyle uses the result of the trex_style action, or err. It shows the
// first problem on the status line, and keeps the built-in value of each part
// with a problem.
func (a *app) applyStyle(result any, err error) {
	var rerr *rexapi.Error
	var cfg map[string]any
	msg := ""
	switch {
	case errors.As(err, &rerr) && rerr.Code == "not_found": // no trex_style: the built-in style
	case err != nil:
		msg = "style: " + err.Error()
	case result == nil: // the action returned nothing
	default:
		var ok bool
		if cfg, ok = result.(map[string]any); !ok {
			msg = fmt.Sprintf("style: %s returned %T, not a table of names", style.Action, result)
		}
	}
	s, errs := style.Parse(cfg)
	if len(errs) > 0 {
		msg = "style: " + errs[0].Error()
		if n := len(errs) - 1; n > 0 {
			msg += fmt.Sprintf(" (+%d more)", n)
		}
	}
	moved := false // a setting that changes where the panes are
	for _, name := range []string{"status.position", "pane.boxes", "pane.gaps"} {
		moved = moved || s.Setting(name) != a.style().Setting(name)
	}
	a.st = s
	a.lookRenderer()
	for _, p := range a.panes {
		p.Reread() // the rows hold the look of the selection
	}
	a.prev = nil // every cell may change
	a.dirty = true
	if moved {
		a.relayout()
	}
	if msg != "" || a.msg == a.styleMsg {
		a.status(msg)
	}
	a.styleMsg = msg
}

// modalStyle returns the style of the lists, prompts and questions.
func (a *app) modalStyle() widget.Style {
	return widget.Style{
		Border:         a.look("modal.border").Box(),
		BorderSGR:      a.look("modal.border").SGR,
		TitleSGR:       a.look("modal.title").SGR,
		TextSGR:        a.look("modal.text").SGR,
		FieldSGR:       a.look("modal.field").SGR,
		Marker:         a.look("modal.marker").Glyphs,
		SelectedMarker: a.look("modal.marker.selected").Glyphs,
		SelectedSGR:    a.look("modal.selected").SGR,
	}
}

// styleDialog gives a dialog the style in use, so a new style shows also in a
// dialog that is open.
func (a *app) styleDialog(w dialog) {
	var s *widget.Style
	switch w := w.(type) {
	case *widget.Picker:
		s = &w.Style
	case *widget.Prompt:
		s = &w.Style
	case *widget.Confirm:
		s = &w.Style
	case *keyList:
		s = &w.Style
	case *paletteList:
		s = &w.Style
	default:
		return
	}
	*s = a.modalStyle()
}

// lookRenderer gives the pane renderer the looks that it draws itself.
func (a *app) lookRenderer() {
	sel := a.look("copy.selection")
	a.renderer.SetLooks(a.look("pane.connecting").SGR, sel.Flip, sel.Reverse)
}
