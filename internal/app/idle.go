package app

// findIdle gives the compressor the quiet panes whose scrollback it can
// compress. It runs with the lock of each pane.
func (a *app) findIdle() {
	for _, p := range a.panes {
		if p.WantsCompress() {
			a.compressor.want(p)
		}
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
