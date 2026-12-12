package app

// idleReady is always ready to receive from.
var idleReady = func() chan struct{} { c := make(chan struct{}); close(c); return c }()

// findIdle finds the panes whose scrollback can be compressed: the quiet ones,
// and those that hold a lot of it without a flood of their own output.
func (a *app) findIdle() {
	a.idle = a.idle[:0]
	for id, p := range a.panes {
		if p.WantsCompress() {
			a.idle = append(a.idle, id)
		}
	}
}

// idleWork returns a channel that is ready while there is idle work to do and
// no output waits.
func (a *app) idleWork() <-chan struct{} {
	if len(a.idle) == 0 || len(a.dataCh) > 0 {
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
