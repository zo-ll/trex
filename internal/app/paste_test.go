package app

import (
	"context"
	"strings"
	"testing"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/trex/internal/pane"
	"github.com/zo-ll/trex/internal/rexapi"
)

// A paste that is too large for the server goes nowhere, and trex says so. The
// connection stays.
func TestPasteTooLarge(t *testing.T) {
	c, err := rexapi.Dial(context.Background(), rexPeer(t, nil), "trex-test", "0", "")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	a := &app{ctx: context.Background(), c: c, sid: "s", view: &rexapi.View{
		SessionID: "s", ActiveWindowID: "w", Windows: []rexapi.Window{{WindowID: "w", FocusedBlockID: "b"}},
	}}
	paste := func(n int) {
		a.msg, a.typed = "", false
		a.handleInput(input.Event{Kind: input.EventPaste, Paste: strings.Repeat("<", n)})
	}
	paste(60 << 10) // the server takes 64 KiB
	if a.msg != "" || !a.typed {
		t.Errorf("small paste: message %q, typed %v", a.msg, a.typed)
	}
	paste(65 << 10)
	if want := "not pasted: the text is too large (Rex takes at most 64 KiB at once)"; a.msg != want || a.typed {
		t.Errorf("large paste: message %q, typed %v", a.msg, a.typed)
	}
	a.handleInput(input.Event{Kind: input.EventPaste, Paste: "short"})
	if a.msg != "" {
		t.Errorf("after the next paste: message %q", a.msg)
	}
	if err := c.Call(a.ctx, "m", nil, nil); err != nil {
		t.Errorf("the connection is gone: %v", err)
	}
}

// The user sees the refusal also while a key sequence is open, and while trex
// passes the keys and has no status line. The next key clears it.
func TestRefusedPasteShows(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	a.bindings = testKeymap
	a.renderer, _ = pane.NewRenderer()
	defer a.renderer.Close()
	lastRow := func() string {
		f := a.frame()
		var s strings.Builder
		for _, c := range f.Cells[(f.Rows-1)*f.Cols:] {
			s.WriteString(max(c.Ch, " "))
		}
		return s.String()
	}
	const notice = "not pasted"
	key := func(k input.Key) { a.handleInput(input.Event{Kind: input.EventKey, Key: k}) }

	key(input.Key{Rune: 'q', Mods: input.ModAlt})
	a.status(notice)
	if row := lastRow(); !strings.Contains(row, notice) || !strings.Contains(row, "[alt+q]") {
		t.Errorf("in a key sequence: %q", row)
	}
	key(input.Key{Name: input.KeyEscape})

	a.passKeys(true)
	a.status(notice)
	if row := lastRow(); !strings.Contains(row, notice) {
		t.Errorf("while trex passes the keys: %q", row)
	}
	key(input.Key{Rune: 'x'})
	if row := lastRow(); strings.Contains(row, notice) {
		t.Errorf("after the next key: %q", row)
	}
}
