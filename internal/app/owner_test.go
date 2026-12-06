package app

import (
	"testing"
	"time"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/trex/internal/rexapi"
)

const own = "session.own_block"

// ownedBy returns the view of a with its blocks owned by a client.
func ownedBy(a *app, client string) *rexapi.View {
	v := *a.view
	v.Windows = nil
	for _, w := range a.view.Windows {
		layers := w.Layers
		w.Layers = nil
		for _, l := range layers {
			l.Blocks = nil
			for _, lf := range l.Layout.Leaves() {
				l.Blocks = append(l.Blocks, rexapi.Block{BlockID: lf.BlockID, Owner: client})
			}
			w.Layers = append(w.Layers, l)
		}
		v.Windows = append(v.Windows, w)
	}
	return &v
}

func TestTakeBackPanesOnUse(t *testing.T) {
	a, log := twoWindows(t)
	a.c = &rexapi.Control{ClientID: "me"}
	a.owned["other"] = true
	key := input.Event{Kind: input.EventKey, Key: input.Key{Rune: 'x'}}
	a.applyView(ownedBy(a, "me"))
	a.handleInput(key)
	if n := count(*log, own); n != 0 {
		t.Fatalf("%d claims of own panes", n)
	}

	*log = nil
	a.actedAt = time.Time{} // some time ago
	a.applyView(ownedBy(a, "you"))
	a.handleInput(input.Event{Kind: input.EventMouse, Mouse: input.Mouse{Button: 3, Press: true, Motion: true}})
	a.applyView(ownedBy(a, "you"))
	if n := count(*log, own); n != 0 {
		t.Errorf("%d claims without use", n)
	}
	a.handleInput(key)
	a.handleInput(key)
	if n := count(*log, own); n != 1 || (*log)[0].method != own {
		t.Errorf("%d claims for two keys, want one, before the keys: %v", n, methods(*log))
	}

	// After a switch, the other window's panes belong to this client too, if
	// the user switched here.
	show := func(w string) {
		v := ownedBy(a, "you")
		v.ActiveWindowID = w
		a.applyView(v)
	}
	*log = nil
	show("w2") // after typed text only
	if n := count(*log, own); n != 0 {
		t.Errorf("%d claims after a switch in the other client", n)
	}
	show("w")
	a.focusWindow(map[string]any{"number": 2.0})
	*log = nil
	show("w2")
	if n := count(*log, own); n != 1 {
		t.Errorf("%d claims after a switch by the user", n)
	}
	*log = nil
	a.actedAt = time.Time{}
	show("w")
	if n := count(*log, own); n != 0 {
		t.Errorf("%d claims after a later switch in the other client", n)
	}
}

// The client in use takes new panes, and an idle one only gets in line.
func TestNewPanesOfOtherClients(t *testing.T) {
	for _, c := range []struct {
		used time.Time
		want string
	}{{time.Now(), "take"}, {time.Time{}, "request"}} {
		a, log := twoWindows(t)
		a.actedAt = c.used
		delete(a.owned, "left")
		a.relayout()
		if n := count(*log, own); n != 1 || (*log)[0].payload["mode"] != c.want {
			t.Errorf("sent %v, want mode %s", *log, c.want)
		}
	}
}

// A click in the old window does not make a switch in another client this one's.
func TestClickIsNoWindowSwitch(t *testing.T) {
	a, log := twoWindows(t)
	a.c = &rexapi.Control{ClientID: "me"}
	a.owned["other"] = true
	a.applyView(ownedBy(a, "me"))
	a.handleInput(input.Event{Kind: input.EventMouse, Mouse: input.Mouse{Press: true, X: 60, Y: 5}})
	if count(*log, "session.focus_block") != 1 {
		t.Fatal("the click did not focus the pane")
	}
	*log = nil
	v := ownedBy(a, "you")
	v.ActiveWindowID = "w2"
	a.applyView(v)
	if n := count(*log, own); n != 0 {
		t.Errorf("%d claims", n)
	}
}

// A zoom that ends here shows panes that another client owns: they get the size
// of this client at once. A zoom that ends in the other client changes nothing.
func TestUnzoomTakesThePanes(t *testing.T) {
	for _, here := range []bool{true, false} {
		a, log := testApp(t, twoPanes(), "left")
		a.c = &rexapi.Control{ClientID: "me"}
		zoomed := ownedBy(a, "you")
		zoomed.Windows[0].ZoomedBlockID, zoomed.Windows[0].TiledZoomedBlockID = "left", "left"
		a.applyView(zoomed)
		a.actedAt, a.changedAt = time.Time{}, time.Time{}
		if here {
			actions["pane.zoom"].run(a, nil)
		}
		*log = nil
		all := ownedBy(a, "you")
		all.Windows[0].ZoomedBlockID, all.Windows[0].TiledZoomedBlockID = "", ""
		a.applyView(all)
		if n := count(*log, own); (n == 1) != here {
			t.Errorf("zoom ended here: %v, %d claims", here, n)
		}
	}
}
