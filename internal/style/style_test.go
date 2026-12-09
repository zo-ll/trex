package style

import (
	"strings"
	"testing"

	"github.com/zo-ll/tide/screen"
)

// The built-in table gives the look that trex had before it had a table.
func TestBuiltinIsTheOldLook(t *testing.T) {
	s := Builtin()
	for name, want := range map[string]string{
		"pane.border":           "\x1b[38;5;238m",
		"pane.border.focused":   "\x1b[32m",
		"floating.border":       "\x1b[38;5;238m",
		"pane.connecting":       "\x1b[2m",
		"status":                "\x1b[38;5;245m",
		"status.separator":      "\x1b[38;5;245m",
		"status.window":         "\x1b[38;5;245m",
		"status.session":        "\x1b[7;32m",
		"status.session.remote": "\x1b[7;35m",
		"status.mode":           "\x1b[7;33m",
		"status.window.focused": "\x1b[1;37m",
		"status.notice":         "\x1b[33m",
		"status.mark.blocked":   "\x1b[1;31m",
		"status.mark.error":     "\x1b[1;31m",
		"status.mark.working":   "\x1b[36m",
		"status.mark.done":      "\x1b[1;32m",
		"status.mark.bell":      "\x1b[1;33m",
		"status.mark.activity":  "\x1b[33m",
		"copy.match":            "\x1b[7;33m",
		"copy.selection":        "\x1b[7m",
		"modal.selected":        "\x1b[7m",
		"modal.text":            "",
	} {
		if got := s.Look(name).SGR; got != want {
			t.Errorf("%s: SGR %q, want %q", name, got, want)
		}
	}
	if got := s.Look("pane.border.focused").Box(); got != (screen.BoxGlyphs{Horizontal: "━", Vertical: "┃", TopLeft: "┏", TopRight: "┓", BottomLeft: "┗", BottomRight: "┛"}) {
		t.Errorf("the focused border does not take the glyphs of pane.border: %+v", got)
	}
	if got := s.Look("status.window.focused").Glyphs; got != " •" {
		t.Errorf("status.window.focused glyphs %q", got)
	}
	if got := s.Setting("status.position"); got != "bottom" {
		t.Errorf("status.position %q", got)
	}
}

// The config file changes what it names; a part takes what it does not set
// from its parent.
func TestParseAndInherit(t *testing.T) {
	s, errs := Parse(map[string]any{
		"pane":                []any{"bold"},
		"pane.border":         map[string]any{"fg": "#3b3b3b", "glyphs": "─│╭╮╰╯├┤┬┴┼"},
		"pane.border.focused": map[string]any{"fg": float64(2), "bg": "bright-black", "italic": true},
		"status.session":      map[string]any{"reverse": false, "fg": "default"},
		"status.position":     "top",
		"modal.marker":        map[string]any{"glyphs": "· "},
	})
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "pane: give a table") {
		t.Fatalf("errors %v", errs)
	}
	for name, want := range map[string]string{
		"pane.border":         "\x1b[38;2;59;59;59m",
		"pane.border.focused": "\x1b[3;38;5;2;100m",
		"status.session":      "\x1b[39m", // default is a color: it resets one under it
		"pane.connecting":     "\x1b[2m",  // pane is wrong, so nothing comes from it
	} {
		if got := s.Look(name).SGR; got != want {
			t.Errorf("%s: SGR %q, want %q", name, got, want)
		}
	}
	box := s.Look("pane.border.focused").Box()
	if box.TopLeft != "╭" || box.LeftJoin != "├" || box.RightJoin != "┤" {
		t.Errorf("box %+v", box)
	}
	if got := s.Look("modal.marker.selected").Glyphs; got != "> " {
		t.Errorf("modal.marker.selected glyphs %q: its own value goes before the parent's", got)
	}
	if s.Setting("status.position") != "top" {
		t.Error("status.position is not top")
	}
	if Builtin().Look("pane.border").SGR != "\x1b[38;5;238m" {
		t.Error("Parse changed the built-in table")
	}
}

// A wrong name or value keeps the built-in value, and the error names the
// part and the problem.
func TestParseErrors(t *testing.T) {
	cases := map[string]struct {
		v    any
		want string
	}{
		"pane.boder":          {map[string]any{"fg": "red"}, "pane.boder: no such name"},
		"pane.border":         {map[string]any{"fg": "rose"}, `pane.border: fg: "rose" is not a color`},
		"pane.border.focused": {map[string]any{"glyphs": "abc"}, "pane.border.focused: glyphs: a line set has 6 characters"},
		"floating.border":     {map[string]any{"glyphs": "━┃┏┓┗界"}, `floating.border: glyphs: "界" is not one column wide`},
		"status":              {map[string]any{"bold": "yes"}, "status: bold: yes is not true or false"},
		"status.notice":       {map[string]any{"glyphs": "x"}, "status.notice: glyphs: this part has no glyphs"},
		"copy.match":          {map[string]any{"colour": "red"}, "copy.match: colour: no such property"},
		"modal.text":          {map[string]any{"fg": float64(256)}, "modal.text: fg: 256 is not a color number"},
		"status.position":     {"left", "status.position: left is not one of bottom, top"},
		"status.session":      {map[string]any{"fg": "rose", "bold": true}, `status.session: fg: "rose" is not a color`},
	}
	for name, c := range cases {
		s, errs := Parse(map[string]any{name: c.v})
		if len(errs) != 1 || !strings.HasPrefix(errs[0].Error(), c.want) {
			t.Errorf("%s: errors %v, want %q", name, errs, c.want)
		}
		// The whole entry keeps its built-in value, also its good properties.
		if e, ok := builtin[name]; ok && e.kind != Setting && s.Look(name) != Builtin().Look(name) {
			t.Errorf("a bad entry changed %s: %+v", name, s.Look(name))
		}
	}
}

// The printed table names every part, with its value.
func TestLuaListsEveryName(t *testing.T) {
	out := Lua()
	for name := range builtin {
		if !strings.Contains(out, `["`+name+`"] = `) {
			t.Errorf("%s is not in the printed table", name)
		}
	}
	for _, want := range []string{
		`["pane.border"] = { fg = 238, glyphs = "━┃┏┓┗┛" },`,
		`["status.session"] = { fg = "green", reverse = true },`,
		`["status.position"] = "bottom",`,
		`name = "trex_style"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %s in\n%s", want, out)
		}
	}
}
