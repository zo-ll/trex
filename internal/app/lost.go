package app

// refreshLost reads again all that events keep current, if some of them are
// gone. It runs on a tick, so that many lost events cause one refresh. It waits
// for the reads that are open: they can be older than the loss.
//
// A notification, a bell, a copy, or the request of another client that was
// lost does not come back.
func (a *app) refreshLost() {
	if !a.lost || a.fetchIn || a.reading != nil || a.reconnecting {
		return
	}
	a.lost, a.refreshing = false, true
	a.forgetStatus()
	a.fetchView()
	a.refreshOthers()
	a.readKeymap(true)
}
