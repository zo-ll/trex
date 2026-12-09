// Package style holds the look of trex: the colors, attributes and glyphs of
// each part of the screen, and the settings of the layout. trex has no look in
// its draw code: it asks this package for each part by its name.
//
// The built-in table (builtin.go) gives every part its value. The config file
// changes any of them with the trex_style action, whose result Parse reads.
package style

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/zo-ll/tide/screen"
	"github.com/zo-ll/tide/text"
)

// Action is the name of the config file action that returns the style.
const Action = "trex_style"

// Part is the look of a part of the screen. A nil or empty field is not set:
// the part takes it from its parent, the part whose name it starts with, such
// as pane.border for pane.border.focused.
type Part struct {
	FG, BG                                *Color
	Bold, Dim, Italic, Underline, Reverse *bool
	Glyphs                                *string
}

// Color is a color as the config file gives it: a name, such as green or
// bright-red, a number from 0 to 255, #rrggbb, or default.
type Color struct {
	text   string // as given, for errors and to print the table
	params string // its SGR parameters for the foreground, such as 32 or 38;5;238
}

var colorNames = []string{"black", "red", "green", "yellow", "blue", "magenta", "cyan", "white"}

// ParseColor reads a color of the config file: a string or a number.
func ParseColor(v any) (*Color, error) {
	switch v := v.(type) {
	case float64: // JSON numbers decode as float64
		if v != float64(int(v)) || v < 0 || v > 255 {
			return nil, fmt.Errorf("%v is not a color number from 0 to 255", v)
		}
		return &Color{strconv.Itoa(int(v)), "38;5;" + strconv.Itoa(int(v))}, nil
	case string:
		s := strings.ToLower(strings.TrimSpace(v))
		if n, err := strconv.Atoi(s); err == nil {
			return ParseColor(float64(n))
		}
		if s == "default" {
			return &Color{s, "39"}, nil
		}
		if i := slices.Index(colorNames, s); i >= 0 {
			return &Color{s, strconv.Itoa(30 + i)}, nil
		}
		if i := slices.Index(colorNames, strings.TrimPrefix(s, "bright-")); i >= 0 && strings.HasPrefix(s, "bright-") {
			return &Color{s, strconv.Itoa(90 + i)}, nil
		}
		if len(s) == 7 && s[0] == '#' {
			if rgb, err := strconv.ParseUint(s[1:], 16, 32); err == nil {
				return &Color{s, fmt.Sprintf("38;2;%d;%d;%d", rgb>>16, rgb>>8&0xff, rgb&0xff)}, nil
			}
		}
		return nil, fmt.Errorf("%q is not a color: use a name such as green or bright-red, a number from 0 to 255, #rrggbb, or default", v)
	}
	return nil, fmt.Errorf("%v is not a color", v)
}

// bg returns the SGR parameters of the color as a background.
func (c *Color) bg() string {
	p := c.params
	switch {
	case strings.HasPrefix(p, "38;"):
		return "48;" + p[3:]
	case p == "39":
		return "49"
	}
	n, _ := strconv.Atoi(p)
	return strconv.Itoa(n + 10)
}

// Kind says what a name holds.
type Kind int

const (
	Plain   Kind = iota // colors and attributes, no glyphs
	Lines               // also a line set: see Look.Box
	Glyphs              // also a text, such as a mark or a marker
	Setting             // one of the values of the setting, not a style
)

// entry is a name of the table: what it holds, its built-in value, and a
// line about it for the printed table.
type entry struct {
	kind    Kind
	part    Part
	values  []string // of a setting; the first is the built-in one
	alone   bool     // the part takes nothing from its parent
	boolean bool     // the setting is true or false
	doc     string
	example string // an example value, for a part with no built-in value
}

// Style is the look of trex: the built-in table with the changes of the
// config file. A Style does not change once made.
type Style struct {
	parts    map[string]Part
	settings map[string]string
	looks    map[string]Look
}

// Look is the resolved look of a part: its SGR, a full escape sequence such as
// "\x1b[1;32m" or "" for the terminal's default, and its glyphs.
type Look struct {
	SGR     string
	Glyphs  string
	Reverse bool   // reverse video is set
	Flip    string // SGR without reverse video, for a part that flips it in each cell
	box     screen.BoxGlyphs
}

// Box returns the glyphs of a line set, in the order of the table:
// horizontal, vertical, top left, top right, bottom left, bottom right, then,
// if given, the joins left, right, top, bottom and cross.
func (l Look) Box() screen.BoxGlyphs { return l.box }

// Builtin returns the built-in style.
func Builtin() *Style {
	s, _ := Parse(nil)
	return s
}

// Parse returns the built-in style with the changes of the config file: the
// result of the trex_style action, which maps names to a table of properties,
// or to the value of a setting. A name or a value that is wrong keeps its
// built-in value, and gives an error.
func Parse(cfg map[string]any) (*Style, []error) {
	s := &Style{parts: map[string]Part{}, settings: map[string]string{}, looks: map[string]Look{}}
	for name, e := range builtin {
		if e.kind == Setting {
			s.settings[name] = e.values[0]
		} else {
			s.parts[name] = e.part
		}
	}
	var errs []error
	for _, name := range slices.Sorted(maps.Keys(cfg)) {
		if err := s.set(name, cfg[name]); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
		}
	}
	return s, errs
}

// set changes name to the value v of the config file.
func (s *Style) set(name string, v any) error {
	e, ok := builtin[name]
	if !ok {
		return fmt.Errorf("no such name; trex --print-style lists them")
	}
	if e.kind == Setting {
		str, _ := v.(string)
		if b, ok := v.(bool); ok && e.boolean {
			str = strconv.FormatBool(b)
		} else if e.boolean {
			return fmt.Errorf("%v is not true or false", v)
		}
		if !slices.Contains(e.values, str) {
			return fmt.Errorf("%v is not one of %s", v, strings.Join(e.values, ", "))
		}
		s.settings[name] = str
		return nil
	}
	props, ok := v.(map[string]any)
	if !ok {
		return fmt.Errorf("give a table, such as { fg = \"green\" }")
	}
	p := s.parts[name]
	var errs []string
	for _, key := range slices.Sorted(maps.Keys(props)) {
		if err := p.setProp(e.kind, key, props[key]); err != nil {
			errs = append(errs, key+": "+err.Error())
		}
	}
	if errs != nil { // the whole entry keeps its built-in value
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	s.parts[name] = p
	return nil
}

// setProp sets the property key of a part of kind k to v.
func (p *Part) setProp(k Kind, key string, v any) error {
	flags := map[string]**bool{"bold": &p.Bold, "dim": &p.Dim, "italic": &p.Italic, "underline": &p.Underline, "reverse": &p.Reverse}
	switch {
	case key == "fg" || key == "bg":
		c, err := ParseColor(v)
		if err != nil {
			return err
		}
		if key == "fg" {
			p.FG = c
		} else {
			p.BG = c
		}
	case flags[key] != nil:
		b, ok := v.(bool)
		if !ok {
			return fmt.Errorf("%v is not true or false", v)
		}
		*flags[key] = &b
	case key == "glyphs" && k != Plain:
		g, ok := v.(string)
		if !ok {
			return fmt.Errorf("%v is not a string", v)
		}
		if err := checkGlyphs(k, g); err != nil {
			return err
		}
		p.Glyphs = &g
	case key == "glyphs":
		return fmt.Errorf("this part has no glyphs")
	default:
		return fmt.Errorf("no such property: use fg, bg, bold, dim, italic, underline, reverse or glyphs")
	}
	return nil
}

// checkGlyphs checks the glyphs of a part of kind k.
func checkGlyphs(k Kind, g string) error {
	if k != Lines {
		return nil
	}
	chars := graphemes(g)
	if len(chars) != 6 && len(chars) != 11 {
		return fmt.Errorf("a line set has 6 characters (horizontal, vertical, the corners top left, top right, bottom left, bottom right) or 11 (then the joins left, right, top, bottom, cross), not %d", len(chars))
	}
	for _, ch := range chars {
		if text.DisplayWidth(ch) != 1 {
			return fmt.Errorf("%q is not one column wide", ch)
		}
	}
	return nil
}

func graphemes(s string) []string {
	var out []string
	for s != "" {
		ch, _ := text.Grapheme(s)
		out = append(out, ch)
		s = s[len(ch):]
	}
	return out
}

// Setting returns the value of a setting, such as status.position.
func (s *Style) Setting(name string) string { return s.settings[name] }

// Look returns the look of a part, with what it takes from its parents. The
// name must be in the built-in table.
func (s *Style) Look(name string) Look {
	if l, ok := s.looks[name]; ok {
		return l
	}
	if _, ok := builtin[name]; !ok {
		panic("style: no part " + name)
	}
	var p Part
	for n := name; n != ""; n = parent(n) {
		p = p.under(s.parts[n])
		if builtin[n].alone {
			break
		}
	}
	l := Look{SGR: p.sgr(), Reverse: p.Reverse != nil && *p.Reverse}
	noReverse := p
	noReverse.Reverse = nil
	l.Flip = noReverse.sgr()
	if p.Glyphs != nil {
		l.Glyphs = *p.Glyphs
	}
	if builtin[name].kind == Lines {
		g := append(graphemes(l.Glyphs), make([]string, 11)...)
		l.box = screen.BoxGlyphs{
			Horizontal: g[0], Vertical: g[1],
			TopLeft: g[2], TopRight: g[3], BottomLeft: g[4], BottomRight: g[5],
			LeftJoin: g[6], RightJoin: g[7],
		}
	}
	s.looks[name] = l
	return l
}

// parent returns the name that name starts with, or "".
func parent(name string) string {
	i := strings.LastIndexByte(name, '.')
	if i < 0 {
		return ""
	}
	return name[:i]
}

// under returns p with the fields that it does not set taken from q.
func (p Part) under(q Part) Part {
	p.FG, p.BG = cmp.Or(p.FG, q.FG), cmp.Or(p.BG, q.BG)
	for _, f := range []struct{ to, from **bool }{
		{&p.Bold, &q.Bold}, {&p.Dim, &q.Dim}, {&p.Italic, &q.Italic}, {&p.Underline, &q.Underline}, {&p.Reverse, &q.Reverse},
	} {
		*f.to = cmp.Or(*f.to, *f.from)
	}
	p.Glyphs = cmp.Or(p.Glyphs, q.Glyphs)
	return p
}

// sgr returns the escape sequence of the colors and attributes of p.
func (p Part) sgr() string {
	var ps []string
	for _, f := range []struct {
		on    *bool
		param string
	}{{p.Bold, "1"}, {p.Dim, "2"}, {p.Italic, "3"}, {p.Underline, "4"}, {p.Reverse, "7"}} {
		if f.on != nil && *f.on {
			ps = append(ps, f.param)
		}
	}
	if p.FG != nil { // default too: it can reset a color under it, as in pane.inactive
		ps = append(ps, p.FG.params)
	}
	if p.BG != nil {
		ps = append(ps, p.BG.bg())
	}
	if ps == nil {
		return ""
	}
	return "\x1b[" + strings.Join(ps, ";") + "m"
}

// Lua returns the built-in table as the config file action that gives it, so
// that it can go into the config file as it is.
func Lua() string {
	var b strings.Builder
	b.WriteString("-- The built-in style of trex. Change what you want and remove the rest.\n")
	b.WriteString("-- A part takes what it does not set from its parent: pane.border.focused\n")
	b.WriteString("-- from pane.border. Colors: a name such as green or bright-red, a number\n")
	b.WriteString("-- from 0 to 255, \"#rrggbb\", or \"default\". Attributes: bold, dim,\n")
	b.WriteString("-- italic, underline, reverse.\n")
	b.WriteString("rex.action{ name = \"" + Action + "\", title = \"trex Style\", run = function()\n  return {\n")
	for _, name := range slices.Sorted(maps.Keys(builtin)) {
		e := builtin[name]
		b.WriteString("    -- " + e.doc + "\n")
		val := ""
		if e.kind == Setting && e.boolean {
			val = e.values[0]
		} else if e.kind == Setting {
			val = lua(e.values[0])
			b.WriteString("    -- One of: " + strings.Join(e.values, ", ") + ".\n")
		} else {
			val = e.part.lua()
		}
		line := fmt.Sprintf("    [%s] = %s,\n", lua(name), val)
		if val == "{}" && e.example != "" {
			line = fmt.Sprintf("    -- for example: [%s] = %s,\n    [%s] = {},\n", lua(name), e.example, lua(name))
		}
		b.WriteString(line)
	}
	b.WriteString("  }\nend }\n")
	return b.String()
}

// lua returns s as a Lua string.
func lua(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r < 0x20:
			fmt.Fprintf(&b, "\\%d", r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// lua returns p as a Lua table.
func (p Part) lua() string {
	var ps []string
	if p.FG != nil {
		ps = append(ps, "fg = "+luaColor(p.FG))
	}
	if p.BG != nil {
		ps = append(ps, "bg = "+luaColor(p.BG))
	}
	for _, f := range []struct {
		on   *bool
		name string
	}{{p.Bold, "bold"}, {p.Dim, "dim"}, {p.Italic, "italic"}, {p.Underline, "underline"}, {p.Reverse, "reverse"}} {
		if f.on != nil {
			ps = append(ps, fmt.Sprintf("%s = %t", f.name, *f.on))
		}
	}
	if p.Glyphs != nil {
		ps = append(ps, "glyphs = "+lua(*p.Glyphs))
	}
	if ps == nil {
		return "{}"
	}
	return "{ " + strings.Join(ps, ", ") + " }"
}

func luaColor(c *Color) string {
	if _, err := strconv.Atoi(c.text); err == nil {
		return c.text
	}
	return lua(c.text)
}
