package app

// hostFocus handles a report of the host terminal. The program in the focused
// pane gets it too, as it does when the user changes the pane.
func (a *app) hostFocus(focused bool) {
	a.unfocused = !focused
	a.tellFocus()
}

// tellFocus tells the focused program whether the host terminal has the focus.
// trex does it also when it enters a session: the program can have lost the focus
// with a trex that ended. If another client owns the pane, the user may be there,
// so trex does not take the focus from the program then.
func (a *app) tellFocus() {
	b := a.focusedBlock()
	if b == "" || a.unfocused && a.otherOwner(b) {
		return
	}
	action := "in"
	if a.unfocused {
		action = "out"
	}
	a.send("block.event", map[string]any{"block_id": b,
		"event": map[string]any{"type": "focus", "payload": map[string]any{"action": action}}})
}
