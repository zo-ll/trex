package app

// A pane shows its snapshot as soon as its screen is restored. The history of
// a large snapshot then comes a page at a time, between the other work of the
// main loop, and after it the output that came meanwhile, in its order. A page
// takes up to about a millisecond, the whole history of a full scrollback some
// tens of them. The main loop takes the next of its ready events at random, so
// a key can wait for some of these steps.

// startRestore notes that pane id restores its history.
func (a *app) startRestore(id string) {
	for _, r := range a.restoring {
		if r == id {
			return
		}
	}
	a.restoring = append(a.restoring, id)
}

// restoreWork returns a channel that is ready while a pane restores.
func (a *app) restoreWork() <-chan struct{} {
	if len(a.restoring) == 0 {
		return nil
	}
	return idleReady
}

// restoreStep does one step of the restore of one pane: a pane on the screen
// first. It keeps the copy cursor on its text when a page moves the rows down.
// Its end is the only place that counts a restore as done.
func (a *app) restoreStep() {
	i := 0
	for j, id := range a.restoring {
		if _, shown := a.placedBlock(id); shown {
			i = j
			break
		}
	}
	id := a.restoring[i]
	p := a.panes[id]
	if p == nil || !p.Restoring() || p.Failed() != nil {
		a.restoring = append(a.restoring[:i], a.restoring[i+1:]...) // it went away
		return
	}
	step := p.RestoreStep()
	if step.Shift > 0 && a.copy != nil && a.copy.blockID == id {
		a.cancelScan() // its rows moved
		a.copy.y += step.Shift
		a.copy.ay += step.Shift
		a.dirty = true
	}
	if step.Output { // output that waited: as when it comes
		a.markWindow(id, func(w winMarks) winMarks { w.activity = true; return w })
		a.paneOutput(id, true, false)
	}
	if step.More {
		return
	}
	a.restoring = append(a.restoring[:i], a.restoring[i+1:]...)
	if step.Err != nil {
		a.snapshotFailed(id, p)
		return
	}
	delete(a.snapFails, id) // the whole snapshot is there
	if _, shown := a.placedBlock(id); shown {
		a.dirty = true
	}
}
