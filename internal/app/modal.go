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
	if p := listOf(m.w); p != nil {
		if p.Ticked == nil { // else Tab ticks an item
			k = listKey(k)
		}
		if step := listStep(k); step != 0 {
			moveWrapping(p, step)
			a.dirty = true
			return
		}
	}
	done, ok := m.w.Key(k)
	a.modalStep(done, ok)
}

// modalMouse gives a mouse event to a list. The other dialogs take no mouse.
func (a *app) modalMouse(m input.Mouse) {
	if p := listOf(a.modal.w); p != nil {
		a.modalStep(p.Mouse(m))
	}
}

// modalStep closes the dialog after the key or the click that ended it.
func (a *app) modalStep(done, ok bool) {
	if m := a.modal; done {
		a.modal = nil
		m.done(ok)
	}
	a.dirty = true
}

// listOf returns the list of a dialog that is one, or nil.
func listOf(w dialog) *widget.Picker {
	switch w := w.(type) {
	case *widget.Picker:
		return w
	case *keyList:
		return &w.Picker
	case *paletteList:
		return &w.Picker
	case *questionList:
		return &w.Picker
	}
	return nil
}

// listStep is 1 for a key that moves down a list, -1 for one that moves up,
// and 0 for any other key.
func listStep(k input.Key) int {
	ctrl := k.Mods&input.ModCtrl != 0
	switch {
	case k.Name == input.KeyDown || ctrl && k.Rune == 'n':
		return 1
	case k.Name == input.KeyUp || ctrl && k.Rune == 'p':
		return -1
	}
	return 0
}

// moveWrapping moves the selection one item, and from the last item down to
// the first, or from the first up to the last. The list keeps its index to
// itself, so a move that leaves the choice as it was is one at the end.
func moveWrapping(p *widget.Picker, step int) {
	one, page := input.Key{Name: input.KeyDown}, input.Key{Name: input.KeyPageUp}
	if step < 0 {
		one, page = input.Key{Name: input.KeyUp}, input.Key{Name: input.KeyPageDown}
	}
	before := p.Choice()
	p.Key(one)
	if p.Choice() != before {
		return
	}
	for range len(p.Items)/10 + 1 { // to the other end, ten items a page
		p.Key(page)
	}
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
	a.laterWithin(30*time.Second, work)
}

// laterWithin is later with another limit. With 0, only the end of the connection
// or of trex ends a wait for the server.
func (a *app) laterWithin(limit time.Duration, work func(ctx context.Context, c *rexapi.Control) func()) {
	c := a.c // read on the main loop, which is the only writer of a.c
	go func() {
		ctx := a.ctx
		if limit > 0 {
			var cancel func()
			ctx, cancel = context.WithTimeout(ctx, limit)
			defer cancel()
		}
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
	case *questionList:
		w.Style = dialogLook
	}
}
