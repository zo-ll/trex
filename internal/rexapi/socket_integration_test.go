//go:build integration

package rexapi

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"
)

// The rex command names the socket where it finds no server. It starts none here.
func TestDefaultSocketIsThatOfRex(t *testing.T) {
	if _, err := exec.LookPath("rex"); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	for _, c := range socketCases(t, dir) {
		t.Run(fmt.Sprint(c.env), func(t *testing.T) {
			setSocketEnv(t, dir, c.env)
			out, err := exec.Command("rex", "--autostart=false", "ls").CombinedOutput()
			got := DefaultSocket()
			if err == nil { // the user's server runs, and rex does not name it
				if c.want != "" || !private(strings.TrimSuffix(got, "/rex/server.sock")) {
					t.Errorf("rex found a server, and trex looks at %s", got)
				}
				return
			}
			if !strings.Contains(string(out), " "+got+",") {
				t.Errorf("trex looks at %s, and rex says: %s", got, out)
			}
		})
	}
}
