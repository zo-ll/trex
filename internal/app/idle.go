package app

// idleReady is always ready to receive from.
var idleReady = func() chan struct{} { c := make(chan struct{}); close(c); return c }()

// findIdle finds the quiet panes whose scrollback can be compressed.
func (a *app) findIdle() {
	a.idle = a.idle[:0]
	for id, p := range a.panes {
		if p.WantsCompress() {
			a.idle = append(a.idle, id)
		}
	}
}

// idleWork returns a channel that is ready while there is idle work to do.
func (a *app) idleWork() <-chan struct{} {
	if len(a.idle) == 0 {
		return nil
	}
	return idleReady
}

// idleStep does one short step of idle work, so a key never waits long.
func (a *app) idleStep() {
	last := len(a.idle) - 1
	if p := a.panes[a.idle[last]]; p == nil || !p.Ready() || !p.CompressStep() {
		a.idle = a.idle[:last]
	}
}

// lockPanes takes the lock of each pane for a handler of the main loop, which
// can use the terminal of any pane. unlockPanes gives them back, also those of
// the panes that the handler closed.
func (a *app) lockPanes() {
	for _, p := range a.panes {
		p.Lock()
		a.lockedPanes = append(a.lockedPanes, p)
	}
}

func (a *app) unlockPanes() {
	for _, p := range a.lockedPanes {
		p.Unlock()
	}
	clear(a.lockedPanes)
	a.lockedPanes = a.lockedPanes[:0]
}
