package style

// builtin is the built-in table: every name that the config file can change,
// with its value. It is the only place with the look of trex. A name without
// properties is a parent: what it sets goes to the names that start with it.
var builtin = map[string]entry{
	"pane":                    {kind: Plain, doc: "Every part of the panes.", example: `{ fg = 240 }`},
	"pane.border":             {kind: Lines, part: part(fg(238), glyphs("━┃┏┓┗┛")), doc: "The borders between panes. Lines: horizontal, vertical, top left, top right, bottom left, bottom right."},
	"pane.border.focused":     {kind: Lines, part: part(fg("green")), doc: "The border around the focused pane."},
	"pane.connecting":         {kind: Plain, part: part(dim), doc: "The text of a pane that is not ready."},
	"pane.inactive":           {kind: Plain, alone: true, doc: "Goes over the cells of each pane without the focus, when the window has more than one. What it does not set keeps the look of the cell. It takes nothing from pane.", example: `{ dim = true }`},
	"pane.boxes":              {kind: Setting, values: []string{"false", "true"}, boolean: true, doc: "true: each pane has its own full frame, in the glyphs of pane.border. A pane too small for a frame has none."},
	"pane.gaps":               {kind: Setting, values: []string{"false", "true"}, boolean: true, doc: "true: with pane.boxes, a blank column or row between the frames of two panes."},
	"pane.title":              {kind: Setting, values: []string{"none", "program", "folder"}, doc: "The title in the top line of the frame of each pane, with pane.boxes: the program in the foreground, or the name of its folder."},
	"pane.title.text":         {kind: Plain, part: part(fg(245)), doc: "The title of a pane."},
	"pane.title.text.focused": {kind: Plain, part: part(fg("green"), bold), doc: "The title of the focused pane."},
	"floating":                {kind: Plain, doc: "Every part of the floating panes.", example: `{ fg = 240 }`},
	"floating.border":         {kind: Lines, part: part(fg(238), glyphs("━┃┏┓┗┛")), doc: "The frame of a floating pane."},
	"floating.border.focused": {kind: Lines, part: part(fg("green")), doc: "The frame of the focused floating pane."},

	"status":                {kind: Plain, part: part(fg(245)), doc: "The status line, and what its parts do not set."},
	"status.position":       {kind: Setting, values: []string{"bottom", "top"}, doc: "Where the status line is."},
	"status.session":        {kind: Plain, part: part(fg("green"), reverse), doc: "The name of the session."},
	"status.session.remote": {kind: Plain, part: part(fg("magenta")), doc: "The host and session of a trex in a pane of another trex."},
	"status.mode":           {kind: Plain, part: part(fg("yellow"), reverse), doc: "The name of a key mode or of copy mode, in place of the session."},
	"status.separator":      {kind: Glyphs, part: part(glyphs("│ ")), doc: "Between the session and the windows."},
	"status.window":         {kind: Glyphs, part: part(glyphs("")), doc: "A window: its glyphs go before its number."},
	"status.window.focused": {kind: Glyphs, part: part(fg("white"), bold, glyphs(" •")), doc: "The focused window."},
	"status.notice":         {kind: Plain, part: part(fg("yellow")), doc: "The right side: messages, the keys of an open sequence, the search."},
	"status.mark":           {kind: Glyphs, doc: "The marks after a window name.", example: `{ bold = true }`},
	"status.mark.blocked":   {kind: Glyphs, part: part(fg("red"), bold, glyphs("?")), doc: "A program waits for you."},
	"status.mark.error":     {kind: Glyphs, part: part(fg("red"), bold, glyphs("✗")), doc: "A program ended with an error."},
	"status.mark.working":   {kind: Glyphs, part: part(fg("cyan"), glyphs("…")), doc: "A program works."},
	"status.mark.done":      {kind: Glyphs, part: part(fg("green"), bold, glyphs("✓")), doc: "A program is done."},
	"status.mark.bell":      {kind: Glyphs, part: part(fg("yellow"), bold, glyphs("!")), doc: "A bell rang."},
	"status.mark.activity":  {kind: Glyphs, part: part(fg("yellow"), glyphs("#")), doc: "New output."},

	"copy":               {kind: Plain, doc: "Every part of copy mode.", example: `{ bold = true }`},
	"copy.match":         {kind: Plain, part: part(fg("yellow"), reverse), doc: "A search match."},
	"copy.selection":     {kind: Plain, part: part(reverse), doc: "The selection. reverse flips the reverse video of each cell, so it also shows on reverse text."},
	"copy.search.cursor": {kind: Glyphs, part: part(glyphs("▏")), doc: "The cursor after the search that you type, on the status line: only its glyphs count, in the look of status.notice."},

	"modal":                 {kind: Plain, doc: "Every part of the lists, prompts and questions.", example: `{ bg = 235 }`},
	"modal.border":          {kind: Lines, part: part(glyphs("─│┌┐└┘")), doc: "The box. Lines: horizontal, vertical, top left, top right, bottom left, bottom right."},
	"modal.title":           {kind: Plain, doc: "The title on the box.", example: `{ bold = true }`},
	"modal.text":            {kind: Plain, doc: "The inside of the box and its text.", example: `{ fg = 250 }`},
	"modal.field":           {kind: Plain, doc: "The text field of a prompt.", example: `{ underline = true }`},
	"modal.marker":          {kind: Glyphs, part: part(glyphs("  ")), doc: "Before each item of a list."},
	"modal.marker.selected": {kind: Glyphs, part: part(glyphs("> ")), doc: "Before the selected item. Give it the width of modal.marker."},
	"modal.selected":        {kind: Plain, part: part(reverse), doc: "The selected item of a list, and the selected answer of a question."},
}

// The helpers below make the table short.

type prop func(*Part)

func part(props ...prop) Part {
	var p Part
	for _, set := range props {
		set(&p)
	}
	return p
}

func fg(v any) prop {
	if n, ok := v.(int); ok {
		v = float64(n)
	}
	c, err := ParseColor(v)
	if err != nil {
		panic(err)
	}
	return func(p *Part) { p.FG = c }
}

func flag(f func(*Part) **bool) prop {
	return func(p *Part) {
		on := true
		*f(p) = &on
	}
}

var (
	bold    = flag(func(p *Part) **bool { return &p.Bold })
	dim     = flag(func(p *Part) **bool { return &p.Dim })
	reverse = flag(func(p *Part) **bool { return &p.Reverse })
)

func glyphs(g string) prop { return func(p *Part) { p.Glyphs = &g } }
