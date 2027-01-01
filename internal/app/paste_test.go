package app

import (
	"context"
	"strings"
	"testing"

	"github.com/zo-ll/tide/input"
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
	if err := c.Call(a.ctx, "m", nil, nil); err != nil {
		t.Errorf("the connection is gone: %v", err)
	}
}
