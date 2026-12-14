package session

import (
	"context"
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

// Each shell reads the line of a program as its variables and the words of its
// command.
func TestProgramLine(t *testing.T) {
	words := []string{"", "plain", "two words", "it's", `back\slash`, `\'`, `\\`, "a=b", "$HOME", "*", "~",
		"%self", "new\nline", "tab\there", "ünï", "-flag", `"dq"`, "!x", "{a,b}", "#c", ";", "|", "&", "`id`"}
	p := &SavedProgram{Env: []string{"A=1", "B=it's $x"},
		Command: append([]string{"/bin/sh", "-c", `printf '%s\0' "$A" "$B" "$@"`, "sh"}, words...)}
	want := "1\x00it's $x\x00" + strings.Join(words, "\x00") + "\x00"
	ran := 0
	for _, shell := range []string{"sh", "bash", "dash", "zsh", "fish"} {
		path, err := exec.LookPath(shell)
		if err != nil {
			continue
		}
		ran++
		got, err := exec.Command(path, "-c", p.Line()).Output()
		if err != nil {
			t.Errorf("%s: %v", shell, err)
		} else if string(got) != want {
			t.Errorf("%s read %q, want %q", shell, got, want)
		}
	}
	if ran == 0 {
		t.Skip("no shell")
	}
}

// A save keeps the program of the record that Rex chose, and the variables of a
// trusted one. A restore types its line into the new shell.
func TestSaveProgram(t *testing.T) {
	f := &fakeServer{results: map[string]string{
		"session.view": `{"session_id": "s", "windows": [{"window_id": "w", "focused_block_id": "b",
			"layers": [{"kind": "tiled", "layout": {"block_id": "b"}}]}]}`,
		"com.superlogical.terminal.process": `{"child": {"cwd": "/shell"}}`,
		"com.superlogical.terminal.program_resume_records": `{"records": [
			{"program": "old", "command": ["old"], "owner": {"pid": 1, "name": "old"}},
			{"program": "claude", "cwd": "/work", "chosen": true, "trusted": true, "rule": "claude",
				"command": ["claude", "--resume", "x y"], "env": ["K=v"], "owner": {"pid": 2, "name": "claude"}}]}`,
	}}
	_, s, err := Save(context.Background(), f, "s")
	if err != nil {
		t.Fatal(err)
	}
	want := &SavedNode{Cwd: "/work", Focused: true,
		Program: &SavedProgram{Name: "claude", Command: []string{"claude", "--resume", "x y"}, Env: []string{"K=v"}, Trusted: true}}
	if got := s.Windows[0].Layout; !reflect.DeepEqual(got, want) {
		t.Fatalf("saved %+v, program %+v", got, got.Program)
	}
	opts := want.layout(nil)["block"].(map[string]any)["options"].(map[string]any)
	if got := opts["initial_input"]; got != "env 'K=v' claude --resume 'x y'\n" {
		t.Errorf("typed %q", got)
	}
	if got := s.Untrusted(); got != nil {
		t.Errorf("untrusted %q", got)
	}

	// An untrusted record keeps no variables, and a restore can leave it out.
	f.results["com.superlogical.terminal.program_resume_records"] = `{"records": [
		{"program": "tool", "chosen": true, "command": ["tool"], "env": ["K=v"], "owner": {"pid": 2, "name": "tool"}}]}`
	_, s, err = Save(context.Background(), f, "s")
	if err != nil {
		t.Fatal(err)
	}
	if p := s.Windows[0].Layout.Program; p == nil || p.Trusted || p.Env != nil || s.Windows[0].Layout.Cwd != "/shell" {
		t.Fatalf("untrusted program %+v", p)
	}
	if got := s.Untrusted(); !reflect.DeepEqual(got, []string{"tool"}) {
		t.Errorf("untrusted %q", got)
	}
	if c := s.WithoutUntrusted(); c.Windows[0].Layout.Program != nil || s.Windows[0].Layout.Program == nil {
		t.Error("WithoutUntrusted did not copy, or kept the program")
	}

	// A block without records, and an older server that refuses the method.
	f.results["com.superlogical.terminal.program_resume_records"] = `{"records": []}`
	if _, s, err = Save(context.Background(), f, "s"); err != nil || s.Windows[0].Layout.Program != nil {
		t.Fatalf("no records: %v, %+v", err, s)
	}
	f.errs = map[string]error{"com.superlogical.terminal.program_resume_records": errGone}
	if _, s, err = Save(context.Background(), f, "s"); err != nil || s.Windows[0].Layout.Program != nil {
		t.Fatalf("refused: %v", err)
	}
}

// A restore does not type a program with a control character: the line editor
// of the shell would read it. A newline is safe in quotes.
func TestUntypableProgram(t *testing.T) {
	prog := func(name string, trusted bool, words ...string) *SavedNode {
		return &SavedNode{Program: &SavedProgram{Name: name, Trusted: trusted, Command: words}}
	}
	s := &Saved{Windows: []SavedWindow{{Layout: &SavedNode{Direction: "horizontal", Ratio: 0.5,
		Before: prog("tab", false, "x", "a\tb"),
		After: &SavedNode{Direction: "vertical", Ratio: 0.5, Before: prog("del", true, "x", "a\x7fb"),
			After: prog("lines", false, "x", "a\nb")}}}}}
	if got := s.Untypable(); !reflect.DeepEqual(got, []string{"tab", "del"}) {
		t.Errorf("untypable %q", got)
	}
	if got := s.Untrusted(); !reflect.DeepEqual(got, []string{"lines"}) {
		t.Errorf("untrusted %q", got)
	}
	env := &SavedNode{Program: &SavedProgram{Name: "env", Trusted: true, Command: []string{"x"}, Env: []string{"K=\x03"}}}
	for _, n := range []*SavedNode{s.Windows[0].Layout.Before, env} {
		if _, typed := n.layout(nil)["block"].(map[string]any)["options"].(map[string]any)["initial_input"]; typed {
			t.Errorf("%s: typed", n.Program.Name)
		}
	}
}
