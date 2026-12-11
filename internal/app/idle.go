package app

// idleReady is always ready to receive from.
var idleReady = func() chan struct{} { c := make(chan struct{}); close(c); return c }()

// flood is the output between two calls of findIdle from which on the panes
// with output are not compressed. They need the memory again at once, so the
// compression makes trex slower than the output, and a key waits behind it.
const flood = 2 << 20

// findIdle finds the panes whose scrollback can be compressed: the quiet ones,
// and without a flood of output also those that hold a lot of it.
func (a *app) findIdle() {
	busy := a.fed < flood
	a.fed = 0
	a.idle = a.idle[:0]
	for id, p := range a.panes {
		if p.WantsCompress(busy) {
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
