package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/tide/screen"
	"github.com/zo-ll/trex/internal/rexapi"
)

// With client.pass_keys, every key goes to the pane, also those of trex, and
// the panes get the row of the status line. Its key ends it (#47).
func TestPassKeys(t *testing.T) {
	a, log := testApp(t, twoPanes(), "left")
	a.bindings = append(slices.Clone(testKeymap), bind("f12", "client.pass_keys"))
	key := func(k input.Key) { a.handleInput(input.Event{Kind: input.EventKey, Key: k}) }
	f12 := input.Key{Name: "f12"}
	rows := func() int {
		a.relayout()
		bottom := 0
		for _, pl := range a.layout {
			bottom = max(bottom, pl.R.Y+pl.R.H)
		}
		return bottom
	}
	if got := rows(); got != 24 {
		t.Fatalf("the panes take %d rows, want 24", got)
	}

	key(f12)
	if !a.passing || rows() != 25 {
		t.Fatalf("after F12: passing %v, rows %d", a.passing, rows())
	}
	*log = nil
	key(input.Key{Rune: 'q', Mods: input.ModAlt}) // starts a sequence of trex
	key(input.Key{Rune: 'x'})
	key(input.Key{Name: input.KeyEscape})
	if got := methods(*log); got != "client.key client.key client.key" || len(a.pending) > 0 {
		t.Fatalf("passed keys: sent %q, pending %v", got, a.pending)
	}

	*log = nil
	key(f12)
	if a.passing || rows() != 24 || strings.Contains(methods(*log), "client.key") {
		t.Fatalf("after F12 again: passing %v, rows %d, sent %q", a.passing, rows(), methods(*log))
	}
	key(input.Key{Rune: 'q', Mods: input.ModAlt})
	if len(a.pending) == 0 {
		t.Error("the keys of trex do not work again")
	}
}

// F12 leaves the key modes, whose keys would not reach them.
func TestPassKeysLeavesModes(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	a.modeInfo = map[string]rexapi.Mode{"resize": {}}
	a.enterMode(map[string]any{"name": "resize"})
	a.passKeys(true)
	if a.modeName() != "" {
		t.Errorf("mode %q is still active", a.modeName())
	}
}

// A trex on a remote machine shows the host before the session.
func TestRemoteHostLabel(t *testing.T) {
	t.Setenv("TREX_HOST", "work")
	if h := remoteHost(); h != "work" {
		t.Fatalf("remoteHost() = %q", h)
	}
	t.Setenv("TREX_HOST", "")
	t.Setenv("SSH_CONNECTION", "")
	if h := remoteHost(); h != "" {
		t.Fatalf("a local trex has the host %q", h)
	}
	a, _ := testApp(t, twoPanes(), "left")
	a.view.Label, a.host = "main", "work"
	f := screen.NewFrame(40, 3)
	a.drawStatus(f)
	if got := rowText(f, 2); !strings.HasPrefix(got, " work:main ") {
		t.Errorf("the status line is %q", got)
	}
}

// rowText is the text of row y of f.
func rowText(f *screen.Frame, y int) string {
	var b strings.Builder
	for x := 0; x < f.Cols; x++ {
		if c := f.At(x, y); !c.Cont {
			b.WriteString(c.Ch)
		}
	}
	return b.String()
}
