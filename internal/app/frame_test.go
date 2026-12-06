package app

import (
	"io"
	"testing"
	"time"
)

// A change after a quiet time shows at once; during continuous output, a
// frame waits for the rest of the interval.
func TestFrameWait(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	now := time.Now()
	a.drawn = now.Add(-time.Second)
	if w := a.frameWait(now); w > 0 {
		t.Errorf("after a quiet time: wait %v", w)
	}
	a.drawn = now.Add(-6 * time.Millisecond)
	if w := a.frameWait(now); w != frameInterval-6*time.Millisecond {
		t.Errorf("after a recent frame: wait %v", w)
	}
	a.urgent = true
	if w := a.frameWait(now); w > 0 {
		t.Errorf("urgent: wait %v", w)
	}
}

// The first output of the focused pane after a key is urgent, once. Output
// of another pane is not, so a busy pane cannot use up the key's frame.
func TestAnswerToKeyIsUrgent(t *testing.T) {
	a, _ := testApp(t, twoPanes(), "left")
	a.out = io.Discard
	a.panes["left"], a.panes["right"] = testPane(t, ""), testPane(t, "")
	withRenderer(t, a)
	a.relayout()
	a.render()
	out := func(block string) bool {
		a.handlePane(paneMsg{blockID: block, data: []byte("x")})
		u := a.urgent
		a.render()
		return u
	}
	if out("left") {
		t.Error("output without a key is urgent")
	}
	typeKeys(a, "l")
	if out("right") {
		t.Error("output of another pane is urgent")
	}
	if !out("left") {
		t.Error("the answer to the key is not urgent")
	}
	if out("left") {
		t.Error("later output is still urgent")
	}
}
