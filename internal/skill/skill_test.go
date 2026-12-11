package skill

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestInstallAndRemove(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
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
	if done, err := Install(); len(done) != 0 || err != nil {
		t.Fatalf("without agents: %v, %v", done, err)
	}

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
	for name, text := range map[string]string{".claude/skills/trex/SKILL.md": "mine", "mine/SKILL.md": Text} {
		if got, _ := os.ReadFile(filepath.Join(home, name)); string(got) != text {
			t.Errorf("%s changed", name)
		}
	}
	if _, err := os.Stat(filepath.Join(home, want[0])); !os.IsNotExist(err) {
		t.Errorf("Remove left %s: %v", want[0], err)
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
