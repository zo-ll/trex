package skill

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestInstallAndRemove(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", filepath.Join(home, "bin"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, "other"))
	write := func(name, text string) {
		t.Helper()
		path := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("CODEX_HOME", "")
	if done, err := Install(); len(done) != 0 || err != nil {
		t.Fatalf("without agents: %v, %v", done, err)
	}
	t.Setenv("CODEX_HOME", t.TempDir())
	if done, err := Install(); len(done) != 1 || err != nil {
		t.Fatalf("with CODEX_HOME: %v, %v", done, err)
	}
	t.Setenv("CODEX_HOME", "")

	write(".claude/settings.json", "{}")
	write(".claude-work/.claude.json", "{}") // a second account
	write(".claude-backup/notes", "")        // no account
	write("other/settings.json", "{}")
	write(".codex/config.toml", "")
	want := []string{".agents/skills/trex", ".claude-work/skills/trex", ".claude/skills/trex", "other/skills/trex"}
	for range 2 { // the second one is an update
		done, err := Install()
		for i, dir := range done {
			done[i], _ = filepath.Rel(home, dir)
		}
		if slices.Sort(done); !slices.Equal(done, want) || err != nil {
			t.Fatalf("got %v, %v, want %v", done, err, want)
		}
		for _, dir := range want {
			if got, _ := os.ReadFile(filepath.Join(home, dir, "SKILL.md")); string(got) != Text {
				t.Errorf("%s has %q", dir, got)
			}
		}
	}

	// Skills of the user stay: a file that trex did not write, and a link.
	write(".claude/skills/trex/SKILL.md", "mine")
	write("mine/SKILL.md", Text)
	if err := os.RemoveAll(filepath.Join(home, "other/skills/trex")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "mine"), filepath.Join(home, "other/skills/trex")); err != nil {
		t.Fatal(err)
	}
	for _, do := range []func() ([]string, error){Install, Remove} {
		done, err := do()
		if len(done) != 2 || err == nil || strings.Count(err.Error(), errOther.Error()) != 2 {
			t.Errorf("got %v, %v", done, err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, "linked"), []byte(Text+"more"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(home, want[0], "SKILL.md")
	if err := errors.Join(os.MkdirAll(filepath.Dir(link), 0o755), os.Symlink(filepath.Join(home, "linked"), link)); err != nil {
		t.Fatal(err)
	}
	for _, do := range []func() ([]string, error){Install, Remove} {
		if _, err := do(); err == nil || strings.Count(err.Error(), errOther.Error()) != 3 {
			t.Errorf("with a linked file: %v", err)
		}
	}
	if _, err := os.Lstat(link); err != nil {
		t.Error(err)
	}
	for name, text := range map[string]string{"linked": Text + "more", ".claude/skills/trex/SKILL.md": "mine", "mine/SKILL.md": Text} {
		if got, _ := os.ReadFile(filepath.Join(home, name)); string(got) != text {
			t.Errorf("%s changed", name)
		}
	}
}

// An agent that never ran has no folder yet, but its program is there.
func TestInstallBeforeFirstRun(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	t.Setenv("PATH", filepath.Join(home, "bin"))
	if err := os.Mkdir(filepath.Join(home, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"claude", "codex"} {
		if err := os.WriteFile(filepath.Join(home, "bin", name), nil, 0o755); err != nil {
			t.Fatal(err)
		}
		if done, err := Install(); len(done) != i+1 || err != nil {
			t.Errorf("with %s: %v, %v", name, done, err)
		}
	}
	if done, err := Remove(); len(done) != 2 || err != nil {
		t.Errorf("remove: %v, %v", done, err)
	}
	if left, _ := filepath.Glob(filepath.Join(home, ".*", "skills", "*")); len(left) != 0 {
		t.Errorf("Remove left %v", left)
	}

	// Other files in the folder stay, and do not stop the next Install.
	notes := filepath.Join(home, ".claude", "skills", "trex", "notes.md")
	if err := errors.Join(os.MkdirAll(filepath.Dir(notes), 0o755), os.WriteFile(notes, nil, 0o644)); err != nil {
		t.Fatal(err)
	}
	for _, do := range []func() ([]string, error){Install, Remove, Install} {
		if done, err := do(); len(done) != 2 || err != nil {
			t.Errorf("with notes: %v, %v", done, err)
		}
	}
	if _, err := os.Stat(notes); err != nil {
		t.Error(err)
	}
}

// Agents read the first lines as YAML, and trex knows its own guide by the mark.
func TestText(t *testing.T) {
	head, _, ok := strings.Cut(strings.TrimPrefix(Text, "---\n"), "\n---\n")
	if !ok || !strings.HasPrefix(head, "name: trex\ndescription: ") || strings.Count(head, "\n") != 1 || !strings.Contains(Text, mark) {
		t.Errorf("wrong start: %q", head)
	}
	if _, description, _ := strings.Cut(head, "description: "); len(description) > 1024 || strings.Contains(description, ": ") {
		t.Errorf("a description that agents cannot read: %q", description)
	}
}
