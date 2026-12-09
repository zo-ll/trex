package app

import (
	"os"

	"github.com/zo-ll/tide/input"
)

// client.pass_keys is for a trex in a pane of another trex, such as one on
// another machine over ssh (#47). The outer trex hides its status line and
// gives every key to the pane, so only the inner status line shows. A key
// bound to client.pass_keys outside every mode ends it.

// passKeys starts or ends passing the keys to the pane.
func (a *app) passKeys(on bool) {
	if on == a.passing {
		return
	}
	if on {
		// Their keys would not reach them.
		a.pending = nil
		a.modes = nil
		if a.copy != nil {
			a.exitCopy()
		}
	}
	a.passing = on
	a.dirty = true
	a.relayout() // the panes get the row of the status line, or give it back
}

// passKey gives a key to the pane, unless it is bound to client.pass_keys.
func (a *app) passKey(k input.Key) {
	keys := []input.Key{k}
	if b := a.findBinding("", keys); b != nil && b.Action == "client.pass_keys" && len(b.Keys) == 1 {
		a.perform(*b, keys)
		return
	}
	a.sendKey(k, nil)
}

// paneRows is the number of rows for the panes in a host terminal of rows rows.
func (a *app) paneRows(rows int) int {
	if a.passing {
		return rows
	}
	return rows - 1 // the last row is the status line
}

// statusRow returns the row of the status line on a screen of rows rows: the
// last one, or the first with status.position top.
func (a *app) statusRow(rows int) int {
	if a.style().Setting("status.position") == "top" {
		return 0
	}
	return rows - 1
}

// paneTop returns the first row of the panes: 1 under a status line at the
// top, else 0.
func (a *app) paneTop() int {
	if !a.passing && a.style().Setting("status.position") == "top" {
		return 1
	}
	return 0
}

// remoteHost is the name of this machine if the user works on it from
// another one, or "". TREX_HOST gives it; else trex uses the host name when
// it runs over ssh. Some ssh logins, such as one into WSL through Windows,
// do not pass SSH_CONNECTION on, so they must set TREX_HOST.
func remoteHost() string {
	if h := os.Getenv("TREX_HOST"); h != "" {
		return h
	}
	if os.Getenv("SSH_CONNECTION") == "" {
		return ""
	}
	h, _ := os.Hostname()
	return h
}
