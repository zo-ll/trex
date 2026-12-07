package rexapi

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// socketCase is an environment for DefaultSocket and the socket that rex uses
// there, in the folder dir. An empty want is the one in /run/user.
type socketCase struct {
	env  map[string]string
	want string
}

func socketCases(t *testing.T, dir string) []socketCase {
	t.Helper()
	p := func(name string) string { return filepath.Join(dir, name) }
	for name, mode := range map[string]os.FileMode{"private": 0o700, "open": 0o755, "read-only": 0o500} {
		if err := os.Mkdir(p(name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p(name), mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(p("file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return []socketCase{
		{map[string]string{"XDG_RUNTIME_DIR": p("private")}, p("private/rex/server.sock")},
		{map[string]string{"XDG_RUNTIME_DIR": p("private"), "REX_RUNTIME_DIR": p("new")}, p("new/server.sock")},
		{map[string]string{"XDG_RUNTIME_DIR": p("private"), "REX_SERVER": "unix://" + p("x.sock")}, p("x.sock")},
		{map[string]string{}, ""},
		{map[string]string{"XDG_RUNTIME_DIR": p("missing")}, ""},
		{map[string]string{"XDG_RUNTIME_DIR": p("open")}, ""},
		{map[string]string{"XDG_RUNTIME_DIR": p("read-only")}, ""},
		{map[string]string{"XDG_RUNTIME_DIR": p("file")}, ""},
		{map[string]string{"XDG_RUNTIME_DIR": "relative"}, ""},
	}
}

func setSocketEnv(t *testing.T, home string, env map[string]string) {
	t.Helper()
	t.Setenv("HOME", home)
	for _, k := range []string{"REX_SERVER", "REX_RUNTIME_DIR", "XDG_RUNTIME_DIR", "XDG_STATE_HOME"} {
		t.Setenv(k, env[k])
	}
}

func TestDefaultSocket(t *testing.T) {
	dir := t.TempDir()
	users := filepath.Join(dir, "users")
	old := runUser
	t.Cleanup(func() { runUser = old })
	user := filepath.Join(users, fmt.Sprint(os.Getuid()))
	for _, c := range socketCases(t, dir) {
		t.Run(fmt.Sprint(c.env), func(t *testing.T) {
			setSocketEnv(t, dir, c.env)
			check := func(want string) {
				t.Helper()
				if c.want != "" {
					want = c.want
				}
				if got := DefaultSocket(); got != want {
					t.Errorf("got %s, want %s", got, want)
				}
			}
			runUser = filepath.Join(dir, "no-users")
			check(filepath.Join(dir, ".local/state/rex/run/server.sock"))
			t.Setenv("XDG_STATE_HOME", "relative")
			check(filepath.Join(dir, ".local/state/rex/run/server.sock"))
			t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
			check(filepath.Join(dir, "state/rex/run/server.sock"))
			runUser = users
			if err := os.MkdirAll(user, 0o700); err != nil {
				t.Fatal(err)
			}
			check(filepath.Join(user, "rex/server.sock"))
		})
	}
}
