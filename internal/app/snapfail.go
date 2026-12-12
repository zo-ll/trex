package app

import (
	"fmt"
	"time"

	"github.com/zo-ll/trex/internal/pane"
)

// snapRetries is how often trex opens a new stream for a pane whose snapshot
// it cannot use. Each new stream starts with a fresh snapshot. The waits
// between them double from snapWait.
const (
	snapRetries = 3
	snapWait    = time.Second
)

// snapshotFailed stops the stream of pane p, whose snapshot cannot be used,
// and opens a new one later. The failed pane stays in place until then, so
// that a new view does not open a stream at once. After snapRetries it stays
// until its block leaves the view.
func (a *app) snapshotFailed(id string, p *pane.Pane) {
	if p.Cancel != nil {
		p.Cancel() // the worker stops; its queued messages are dropped
		p.Cancel = nil
	}
	if a.snapFails == nil {
		a.snapFails = map[string]int{}
	}
	a.snapFails[id]++
	n := a.snapFails[id]
	if n > snapRetries {
		a.status("snapshot: " + p.Failed().Error())
		return
	}
	a.status(fmt.Sprintf("snapshot: %v; retry %d of %d", p.Failed(), n, snapRetries))
	a.after(snapWait<<(n-1), func() {
		if a.panes[id] != p {
			return // the pane left the view, or trex left the session
		}
		p.Close()
		delete(a.panes, id)
		a.openPane(id)
	})
}

// after runs f in the main loop after d, unless trex ends first. Tests see
// it as a call of afterHook.
func (a *app) after(d time.Duration, f func()) {
	if a.afterHook != nil {
		a.afterHook(d, f)
		return
	}
	time.AfterFunc(d, func() {
		select {
		case a.laterCh <- f:
		case <-a.ctx.Done():
		}
	})
}
