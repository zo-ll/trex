package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"

	"github.com/zo-ll/tide/widget"
	"github.com/zo-ll/trex/internal/rexapi"
	"github.com/zo-ll/trex/internal/session"
)

// The user can save the windows, panes and folders of a session under its
// label, and create the session from that again at any time, also after the
// server lost it.

// loadSaved reads the saved sessions, by label. Unlike the visits, the user
// made them, so a file that trex cannot read is an error: a save would replace it.
func loadSaved(path string) (map[string]session.Saved, error) {
	if path == "" {
		return nil, errors.New("no home folder")
	}
	saved := map[string]session.Saved{}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return saved, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &saved); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return saved, nil
}

// changeSaved changes the file with the saved sessions.
func (a *app) changeSaved(change func(map[string]session.Saved)) error {
	saved, err := loadSaved(a.savedFile)
	if err != nil {
		return err
	}
	change(saved)
	b, err := json.MarshalIndent(saved, "", "  ")
	if err != nil {
		return err
	}
	return writeState(a.savedFile, b)
}

// saveSession saves the current session. It replaces an earlier save with the
// same label.
func (a *app) saveSession() {
	sid := a.sid
	a.later(func(ctx context.Context, c *rexapi.Control) func() {
		label, s, err := session.Save(ctx, c, sid)
		return func() {
			if err == nil {
				err = a.changeSaved(func(saved map[string]session.Saved) { saved[label] = *s })
			}
			if err != nil {
				a.status("save session: " + err.Error())
				return
			}
			a.status("saved session " + label)
		}
	})
}

// pickSaved lists the saved sessions in a picker, and runs then with the one
// that the user picks.
func (a *app) pickSaved(title string, then func(label string, s session.Saved)) {
	saved, err := loadSaved(a.savedFile)
	if err != nil {
		a.status("saved sessions: " + err.Error())
		return
	}
	if len(saved) == 0 {
		a.status("no saved sessions")
		return
	}
	p := &widget.Picker{Title: title}
	labels := map[string]string{}
	for i, label := range slices.Sorted(maps.Keys(saved)) {
		windows := "1 window"
		if n := len(saved[label].Windows); n != 1 {
			windows = fmt.Sprintf("%d windows", n)
		}
		item := fmt.Sprintf("%d  %s  (%s)", i+1, label, windows)
		p.Items = append(p.Items, item)
		labels[item] = label
	}
	a.open(p, func(ok bool) {
		if ok {
			label := labels[p.Choice()]
			then(label, saved[label])
		}
	})
}

// deleteSaved deletes a saved session. A session that runs stays.
func (a *app) deleteSaved() {
	a.pickSaved("Delete saved session", func(label string, _ session.Saved) {
		if err := a.changeSaved(func(saved map[string]session.Saved) { delete(saved, label) }); err != nil {
			a.status("delete saved session: " + err.Error())
			return
		}
		a.status("deleted saved session " + label)
	})
}

// restoreSession creates a saved session again and switches to it. If a session
// with its label runs, trex asks first, and then replaces that one.
func (a *app) restoreSession() {
	a.pickSaved("Restore session", func(label string, s session.Saved) {
		a.later(func(ctx context.Context, c *rexapi.Control) func() {
			var list struct {
				Sessions []struct {
					ID    string `json:"session_id"`
					Label string `json:"label"`
				} `json:"sessions"`
			}
			err := c.Call(ctx, "session.list", map[string]any{}, &list)
			return func() {
				if err != nil {
					a.status("restore session: " + err.Error())
					return
				}
				old := ""
				for _, r := range list.Sessions {
					// Labels can repeat. The current session goes first.
					if r.Label == label && (old == "" || r.ID == a.sid) {
						old = r.ID
					}
				}
				if old == "" {
					a.createSaved(label, s, "")
					return
				}
				a.confirm("Replace session "+label+"? Its programs end.", func() { a.createSaved(label, s, old) })
			}
		})
	})
}

// createSaved creates a session from s, switches to it, and then destroys the
// session old, if there is one. If it cannot create the session, old stays.
func (a *app) createSaved(label string, s session.Saved, old string) {
	theme := a.theme
	a.later(func(ctx context.Context, c *rexapi.Control) func() {
		sid, v, err := session.Restore(ctx, c, label, &s, theme)
		return func() {
			if err != nil {
				a.status("restore session: " + err.Error())
				return
			}
			a.enterSession(sid, v)
			if old != "" {
				a.destroyReplaced(old)
			}
		}
	})
}

// destroyReplaced destroys session old, which trex does not show any more. The
// user can undo it. Only an attached client may destroy a session, and the
// detach of enterSession can arrive after the attach here, so it tries twice.
func (a *app) destroyReplaced(old string) {
	a.later(func(ctx context.Context, c *rexapi.Control) func() {
		var err error
		for range 2 {
			req := map[string]any{"session_id": old}
			if err = c.Call(ctx, "session.attach", req, nil); err == nil {
				err = c.Call(ctx, "session.destroy", undoable(req), nil)
			}
			var e *rexapi.Error
			if !errors.As(err, &e) || e.Code != "conflict" {
				break
			}
		}
		return func() {
			var e *rexapi.Error
			if err != nil && !(errors.As(err, &e) && e.Code == "session_not_found") {
				a.status("the old session still runs: " + err.Error())
			}
		}
	})
}
