package rexapi

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// AutostartAllowed reports whether a client may start the personal server,
// following the rex CLI: REX_AUTOSTART=0 turns it off.
func AutostartAllowed() bool { return os.Getenv("REX_AUTOSTART") != "0" }

// StartServer runs `rex server start`, which starts the personal server in
// the background and returns once it listens. It succeeds at once if the
// server already runs.
func StartServer() error {
	bin := "rex"
	if dir := os.Getenv("REX_BIN_DIR"); dir != "" {
		bin = filepath.Join(dir, "rex")
	}
	path, err := exec.LookPath(bin)
	if err != nil {
		return fmt.Errorf("rex not found: %w", err)
	}
	out, err := exec.Command(path, "server", "start").CombinedOutput()
	if err != nil {
		return fmt.Errorf("rex server start: %v: %s", err, out)
	}
	return nil
}
