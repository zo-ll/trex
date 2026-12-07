package app

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"time"
)

// The server keeps the status of a program until another one replaces it. So
// that a mark for old news does not come back after a detach, trex saves when
// the user was last in each window.

// statePath is the file name that trex keeps between runs, or "" if there is no
// place for it.
func statePath(name string) string {
	dir := os.Getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(dir) {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(dir, "trex", name)
}

// forgetVisits is the age at which a visit is dropped from the file. Windows
// rarely live that long.
const forgetVisits = 90 * 24 * time.Hour

// loadVisits reads the visits. A file that is missing or broken has none.
func loadVisits(path string) map[string]time.Time {
	v := map[string]time.Time{}
	if b, err := os.ReadFile(path); err == nil && json.Unmarshal(b, &v) != nil {
		return map[string]time.Time{}
	}
	return v
}

// saveVisits saves that the user is in the shown window now, and the earlier
// visits. It keeps newer visits that another trex saved. Without the file,
// trex works too, so an error is not worth a message.
func (a *app) saveVisits() {
	now := time.Now()
	if a.shown != "" {
		a.visited[a.shown] = now
	}
	if a.visitsFile == "" {
		return
	}
	v := loadVisits(a.visitsFile)
	for id, t := range a.visited {
		if t.After(v[id]) {
			v[id] = t
		}
	}
	maps.DeleteFunc(v, func(_ string, t time.Time) bool { return now.Sub(t) > forgetVisits })
	b, err := json.Marshal(v)
	if err == nil {
		_ = writeState(a.visitsFile, b)
	}
}

// writeState replaces the file path with b, at once or not at all.
func writeState(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path))
	if err != nil {
		return err
	}
	_, err = tmp.Write(b)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return err
}
