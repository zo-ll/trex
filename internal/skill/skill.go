// Package skill tells agents, such as Claude Code, Codex and pi, about trex: it
// puts a guide where they look for skills.
package skill

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Text is the guide.
//
//go:embed SKILL.md
var Text string

// mark is in each guide that trex wrote. trex leaves other files alone.
const mark = "<!-- Installed by trex."

// folders returns the skill folders of the agents that this user has: an agent
// that has a folder for its settings, or a program that never ran yet.
func folders() ([]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	isDir := func(path string) bool {
		info, err := os.Stat(path)
		return err == nil && info.IsDir()
	}
	isProgram := func(name string) bool {
		_, err := exec.LookPath(name)
		return err == nil
	}
	var dirs []string
	// A user can have more than one Claude Code account, each with a folder of
	// its own. Their names often start like that of the first.
	first := filepath.Join(home, ".claude")
	claude := []string{first, os.Getenv("CLAUDE_CONFIG_DIR")}
	more, _ := filepath.Glob(filepath.Join(home, ".claude-*", ".claude.json"))
	for _, file := range more {
		claude = append(claude, filepath.Dir(file))
	}
	for _, dir := range claude {
		if dir != "" && (isDir(dir) || dir == first && isProgram("claude")) {
			dirs = append(dirs, filepath.Join(filepath.Clean(dir), "skills"))
		}
	}
	// Most other agents share one folder.
	if slices.ContainsFunc([]string{".agents", ".codex", ".pi", ".config/opencode"}, func(dir string) bool {
		return isDir(filepath.Join(home, dir))
	}) || isDir(os.Getenv("CODEX_HOME")) || slices.ContainsFunc([]string{"codex", "pi", "opencode"}, isProgram) {
		dirs = append(dirs, filepath.Join(home, ".agents", "skills"))
	}
	slices.Sort(dirs)
	return slices.Compact(dirs), nil
}

// errOther is the error for a skill that trex did not write.
var errOther = errors.New("another skill with the name trex is there")

// check returns whether trex wrote the skill in dir, or errOther if another one
// is there.
func check(dir string) (bool, error) {
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.IsDir() { // also a link to the folder of another skill
		return false, errOther
	}
	file := filepath.Join(dir, "SKILL.md")
	info, err = os.Lstat(file)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil // other files of the user are no skill
	}
	if err != nil || !info.Mode().IsRegular() { // a link to a file of the user
		return false, errOther
	}
	old, err := os.ReadFile(file)
	if err != nil || !strings.Contains(string(old), mark) {
		return false, errOther
	}
	return true, nil
}

// Install writes the guide for each agent, and returns its folders. One folder
// with an error does not stop the others.
func Install() (done []string, err error) {
	return each(func(dir string, _ bool) (bool, error) {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return false, err
		}
		return true, os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(Text), 0o644)
	})
}

// Remove deletes the guides that Install wrote, and returns their folders.
func Remove() (done []string, err error) {
	return each(func(dir string, ours bool) (bool, error) {
		if !ours {
			return false, nil
		}
		if err := os.Remove(filepath.Join(dir, "SKILL.md")); err != nil {
			return false, err
		}
		_ = os.Remove(dir) // it stays if the user has more files there
		return true, nil
	})
}

// each runs do for the folder of the trex skill of each agent. It skips those
// that hold another skill.
func each(do func(dir string, ours bool) (bool, error)) (done []string, err error) {
	dirs, err := folders()
	for _, skills := range dirs {
		dir := filepath.Join(skills, "trex")
		ours, e := check(dir)
		ok := false
		if e == nil {
			ok, e = do(dir, ours)
		}
		if e != nil {
			err = errors.Join(err, fmt.Errorf("%s: %w", dir, e))
		}
		if ok {
			done = append(done, dir)
		}
	}
	return done, err
}
