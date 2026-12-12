package app

// A pane shows its snapshot as soon as its screen is restored. The history of
// a large snapshot then comes a page at a time, between the other work of the
// main loop: one page takes about a millisecond, the whole history of a full
// scrollback some tens of them.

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

// restoreStep restores one page of one pane: a pane on the screen first. It
// keeps the copy cursor on its text when the page moves the rows down.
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
	more, shift, err := p.RestoreStep()
	if shift > 0 && a.copy != nil && a.copy.blockID == id {
		a.copy.y += shift
		a.copy.ay += shift
		a.dirty = true
	}
	if more {
		return
	}
	a.restoring = append(a.restoring[:i], a.restoring[i+1:]...)
	if err != nil {
		a.snapshotFailed(id, p)
		return
	}
	delete(a.snapFails, id) // the whole snapshot is there
	if _, shown := a.placedBlock(id); shown {
		a.dirty = true
	}
}
