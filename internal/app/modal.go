package app

import (
	"context"
	"time"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/tide/screen"
	"github.com/zo-ll/tide/widget"
	"github.com/zo-ll/trex/internal/rexapi"
)

// dialog is a tide modal: Picker, Prompt or Confirm.
type dialog interface {
	Key(input.Key) (done, ok bool)
	Draw(*screen.Frame)
}

// modal is the open dialog and what to do when the user is done with it.
type modal struct {
	w    dialog
	done func(ok bool)
}

// open shows a dialog over the panes. It takes every key until the user
// confirms or cancels; then done runs.
// A mouse selection ends, and the press that trex kept is forgotten, so
// its release over the modal does not leave trex in copy mode.
func (a *app) open(w dialog, done func(ok bool)) {
	lookOf(w)
	if a.copy != nil && a.copy.mouse {
		a.exitCopy()
	}
	for b, d := range a.held {
		if !d.program {
			delete(a.held, b)
		}
	}
	a.modal = &modal{w, done}
	a.dirty = true
}

func (a *app) modalKey(k input.Key) {
	m := a.modal
	if isList(m.w) {
		k = listKey(k)
	}
	if done, ok := m.w.Key(k); done {
		a.modal = nil
		m.done(ok)
	}
	a.dirty = true
}

// isList reports whether a dialog is a list to move through.
func isList(w dialog) bool {
	switch w.(type) {
	case *widget.Picker, *keyList, *paletteList:
		return true
	}
	return false
}

// listKey turns Tab into Down and Shift+Tab into Up, for a list. A phone
// keyboard often has Tab, but no arrows and no Ctrl.
func listKey(k input.Key) input.Key {
	if k.Name != input.KeyTab {
		return k
	}
	if k.Mods&input.ModShift != 0 {
		return input.Key{Name: input.KeyUp}
	}
	return input.Key{Name: input.KeyDown}
}

// confirm asks a yes/no question and runs yes only on yes.
func (a *app) confirm(question string, yes func()) {
	a.open(&widget.Confirm{Question: question}, func(ok bool) {
		if ok {
			yes()
		}
	})
}

// prompt asks for one line of text, with initial filled in.
func (a *app) prompt(title, initial string, then func(text string)) {
	p := widget.NewPrompt(title, "", initial)
	a.open(p, func(ok bool) {
		if ok {
			then(p.Text())
		}
	})
}

// call sends a request off the main loop, for the current session unless
// payload names one, and then runs then with its error on the main loop.
// Tests see it as a send.
func (a *app) call(method string, payload map[string]any, then func(error)) {
	if payload["session_id"] == nil {
		payload["session_id"] = a.sid
	}
	if a.sendHook != nil {
		a.sendHook(method, payload)
		then(nil)
		return
	}
	a.later(func(ctx context.Context, c *rexapi.Control) func() {
		err := c.Call(ctx, method, payload, nil)
		return func() { then(err) }
	})
}

// later runs work off the main loop, where it may wait for the server, and
// then runs the func it returns on the main loop.
func (a *app) later(work func(ctx context.Context, c *rexapi.Control) func()) {
	c := a.c // read on the main loop, which is the only writer of a.c
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
		defer cancel()
		then := work(ctx, c)
		select {
		case a.laterCh <- then:
		case <-a.ctx.Done():
		}
	}()
}

// dialogLook is the look of the dialogs. tide has none of its own, so trex
// gives this one, the look that tide had before.
var dialogLook = widget.Style{
	Border: screen.BoxGlyphs{
		Horizontal: "─", Vertical: "│",
		TopLeft: "┌", TopRight: "┐", BottomLeft: "└", BottomRight: "┘",
	},
	Marker:         "  ",
	SelectedMarker: "> ",
	SelectedSGR:    "\x1b[7m",
}

// lookOf gives a dialog the look of trex.
func lookOf(w dialog) {
	switch w := w.(type) {
	case *widget.Picker:
		w.Style = dialogLook
	case *widget.Prompt:
		w.Style = dialogLook
	case *widget.Confirm:
		w.Style = dialogLook
	case *keyList:
		w.Style = dialogLook
	case *paletteList:
		w.Style = dialogLook
	}
}
