package app

import (
	"runtime"
	"strings"
	"testing"

	"github.com/zo-ll/tide/input"
	"github.com/zo-ll/tide/screen"
	"github.com/zo-ll/trex/internal/layout"
	"github.com/zo-ll/trex/internal/pane"
	"go.mitchellh.com/libghostty"
)

// lineAt returns the text of the line at the copy cursor, from the cursor on.
func lineAt(t *testing.T, a *app) string {
	t.Helper()
	var sb strings.Builder
	for x := a.copy.x; x < 12; x++ {
		ref, err := a.panes["left"].Term.GridRef(screenPoint(x, a.copy.y))
		if err != nil {
			t.Fatal(err)
		}
		g, _ := ref.Graphemes()
		for _, c := range g {
			sb.WriteRune(rune(c))
		}
	}
	return sb.String()
}

func enter(a *app) {
	a.handleInput(input.Event{Kind: input.EventKey, Key: input.Key{Name: input.KeyEnter}})
}

func TestSearchInCopyMode(t *testing.T) {
	a, _ := copyApp(t) // L00 to L59
	log := 0
	a.sendHook = func(method string, _ map[string]any) {
		if method == "client.key" || method == "block.event" {
			log++
		}
	}
	press(a, "[")
	step := func(keys, want, notice string) {
		t.Helper()
		typeKeys(a, strings.TrimSuffix(keys, "\r"))
		if strings.HasSuffix(keys, "\r") {
			enter(a)
		}
		if a.copy == nil {
			t.Fatalf("%q ended copy mode", keys)
		}
		if got := lineAt(t, a); got != want || !strings.Contains(a.msg, notice) || notice == "" && a.msg != "" {
			t.Errorf("%q: at %q with the notice %q, want %q with %q", keys, got, a.msg, want, notice)
		}
	}
	step("?l5\r", "L59", "")
	step("n", "L58", "")
	step("N", "L59", "")
	step("N", "L50", "top") // the oldest match, after the newest
	step("N", "L51", "")
	step("N", "L52", "")
	step("/3\r", "3", "") // L53, from the 3 on
	step("N", "3", "")    // up: L43
	if a.copy.y != 43 {
		t.Errorf("at row %d, want 43", a.copy.y)
	}
	step("/nothing like it\r", "3", "not found")
	step("?00\r", "00", "")
	if sb, err := a.panes["left"].Term.Scrollbar(); err != nil || a.copy.y < int(sb.Offset) || a.copy.y >= int(sb.Offset+sb.Len) {
		t.Error("the match is not in view")
	}
	step("n", "00", "bottom") // the only one
	typeKeys(a, "q")
	press(a, "[")
	step("n", "00", "") // the text stays for the next copy mode
	if log != 0 {
		t.Errorf("%d keys reached the program", log)
	}
}

// While the user types, every key is text, also those of copy mode and of the
// keymap. The status line shows the text.
func TestTypeSearch(t *testing.T) {
	a, _ := copyApp(t)
	a.bindings = append(a.bindings, bind("x", "pane.zoom"))
	press(a, "[")
	typeKeys(a, "/qvyx")
	if got := statusLine(a, 60); !strings.Contains(got, "/qvyx") {
		t.Errorf("status %q", got)
	}
	a.handleInput(input.Event{Kind: input.EventPaste, Paste: "more\nlines"})
	if got := string(a.search.typed); got != "qvyxmore" {
		t.Errorf("typed %q", got)
	}
	typeKeys(a, "/"+strings.Repeat("long", 40))
	if got := statusLine(a, 40); !strings.Contains(got, "long▏") || len([]rune(got)) != 40 {
		t.Errorf("status %q for a long text", got)
	}
	typeKeys(a, "\x1b")
	if a.copy == nil || a.search.typing {
		t.Error("Escape did not go back to copy mode")
	}
	typeKeys(a, "/ab")
	for range 3 {
		a.handleInput(input.Event{Kind: input.EventKey, Key: input.Key{Name: input.KeyBackspace}})
	}
	if a.copy == nil || a.search.typing {
		t.Error("Backspace without text did not go back to copy mode")
	}
	typeKeys(a, "n")
	if a.msg != "no search yet" {
		t.Errorf("notice %q", a.msg)
	}
}

// A new terminal in the pane, as after a reconnect, gets a new search.
func TestSearchAfterReconnect(t *testing.T) {
	a, _ := copyApp(t)
	press(a, "[")
	typeKeys(a, "?L10")
	enter(a)
	p := testPane(t, "one\r\ntwo L10\r\n")
	p.BlockID = "left"
	a.panes["left"].Close()
	a.panes["left"] = p
	a.copy.x, a.copy.y = 0, 5
	typeKeys(a, "n")
	if a.copy.x != 4 || a.copy.y != 1 {
		t.Errorf("at %d, %d, notice %q", a.copy.x, a.copy.y, a.msg)
	}
}

func TestMarkMatches(t *testing.T) {
	f := screen.NewFrame(20, 2)
	f.Text(0, 0, "x Foo漢foo é FOO", "")
	f.Text(0, 1, "foo", "")
	markMatches(f, layout.Rect{X: 2, Y: 0, W: 18, H: 1}, "foO", noWrap)
	got := ""
	for x := range 20 {
		if f.At(x, 0).SGR == matchSGR {
			got += f.At(x, 0).Ch
		}
	}
	if got != "FoofooFOO" || f.At(0, 1).SGR != "" {
		t.Errorf("marked %q", got)
	}
	markMatches(f, layout.Rect{W: 20, H: 2}, "漢", noWrap)
	if f.At(5, 0).SGR != matchSGR {
		t.Error("a wide character has no mark")
	}
	for _, text := range []string{"", strings.Repeat("y", 50)} {
		markMatches(f, layout.Rect{W: 20, H: 2}, text, noWrap)
	}
}

// A resize while the user types keeps the text, and a paste after it does not
// reach the program.
func TestResizeWhileTyping(t *testing.T) {
	a, _ := copyApp(t)
	var sent []string
	a.sendHook = func(method string, _ map[string]any) {
		if method == "block.event" || method == "client.key" {
			sent = append(sent, method)
		}
	}
	press(a, "[")
	typeKeys(a, "/L1")
	if err := a.panes["left"].Term.Resize(30, 20, 8, 16); err != nil {
		t.Fatal(err)
	}
	if a.copyPane() == nil {
		t.Fatal("copy mode ended")
	}
	paste := func() { a.handleInput(input.Event{Kind: input.EventPaste, Paste: "0"}) }
	paste()
	if got := string(a.search.typed); !a.search.typing || got != "L10" {
		t.Errorf("typing: %v, text %q", a.search.typing, got)
	}
	enter(a)
	if got := lineAt(t, a); got != "L10" {
		t.Errorf("found %q", got)
	}
	paste()
	if len(sent) != 0 {
		t.Errorf("the program got %v", sent)
	}
}

// Cells that no program wrote are no spaces at the end of a line.
func TestNoMarkAfterTheLine(t *testing.T) {
	f := screen.NewFrame(10, 1)
	f.Text(0, 0, "end", "")
	markMatches(f, layout.Rect{W: 10, H: 1}, "end ", noWrap)
	if f.At(0, 0).SGR != "" {
		t.Error("marked text that the search does not find")
	}
	f.Text(5, 0, "x", "")
	markMatches(f, layout.Rect{W: 10, H: 1}, "end  x", noWrap)
	if f.At(0, 0).SGR != matchSGR {
		t.Error("no mark over a gap in the line")
	}
}

// The length of the text does not make the status line slow.
func BenchmarkSearchText(b *testing.B) {
	a := &app{}
	a.search.typed = []rune(strings.Repeat("x", 1<<20))
	for range b.N {
		a.searchText(60)
	}
}

func noWrap(int) bool { return false }

// The marks agree with the search on spaces at the end of a row: those that
// fill a line are no text, and those before a wrap are.
func TestMarksAgreeWithSearch(t *testing.T) {
	r, err := pane.NewRenderer()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, text string
		found      bool
	}{
		{"unwritten", "word", false},
		{"padded", "word      \r\nnext", false},
		{"wrapped", strings.Repeat("x", 35) + "word next", true}, // 40 columns
		{"before a wide character that wraps", strings.Repeat("x", 35) + "word漢", false},
		{"inside", "word next", true},
	} {
		a, _ := testApp(t, twoPanes(), "left")
		p := testPane(t, "")
		p.BlockID = "left"
		a.panes["left"] = p
		a.relayout()
		if err := p.Term.Resize(40, 24, 8, 16); err != nil {
			t.Fatal(err)
		}
		p.Term.VTWrite([]byte(c.text))
		press(a, "[")
		typeKeys(a, "?word ")
		enter(a)
		found := !strings.Contains(a.msg, "not found")
		marked := false
		a.renderer = r
		f := a.frame()
		for y := range f.Rows {
			for x := range f.Cols {
				marked = marked || f.At(x, y).SGR == matchSGR
			}
		}
		if found != marked || found != c.found {
			t.Errorf("%s: found %v, marked %v, want %v", c.name, found, marked, c.found)
		}
	}
}

// feedLeft sends stream bytes to the pane "left", as its stream does.
func feedLeft(a *app, data string) {
	a.handlePane(paneMsg{blockID: "left", data: []byte(data)})
}

// cursorChar returns the character at the copy cursor.
func cursorChar(t *testing.T, a *app) string {
	t.Helper()
	ref, err := a.panes["left"].Term.GridRef(screenPoint(a.copy.x, a.copy.y))
	if err != nil {
		t.Fatal(err)
	}
	g, _ := ref.Graphemes()
	var sb strings.Builder
	for _, c := range g {
		sb.WriteRune(rune(c))
	}
	return sb.String()
}

// n and N read only the rows near the copy cursor: they allocate little, also
// with 100,000 matches, and the compression between them changes nothing.
func TestRepeatedSearchReadsNoMatches(t *testing.T) {
	a, _ := copyApp(t)
	term, err := libghostty.NewTerminal(libghostty.WithSize(80, 24), libghostty.WithMaxScrollbackBytes(64<<20))
	if err != nil {
		t.Fatal(err)
	}
	p := pane.New("left", 1, nil)
	p.SetTerminal(term)
	t.Cleanup(p.Close)
	a.panes["left"] = p
	for range 20000 {
		p.Term.VTWrite([]byte("e e e e e\r\n"))
	}
	press(a, "[")
	typeKeys(a, "?e")
	enter(a)
	if a.search.scan != nil || a.copy.y != 19999 {
		t.Fatalf("the search did not end at the last match: row %d", a.copy.y)
	}
	var want []int // the rows that n goes to
	for range 5 {
		typeKeys(a, "n")
		want = append(want, a.copy.x, a.copy.y)
	}
	for p.CompressStep() {
	}
	a.copy.x, a.copy.y = 0, 0
	typeKeys(a, "?e")
	enter(a) // the same text: no new search
	a.copy.x, a.copy.y = want[0], want[1]
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	for i := 1; i < 5; i++ {
		typeKeys(a, "n")
		if a.copy.x != want[2*i] || a.copy.y != want[2*i+1] {
			t.Errorf("repeat %d at %d, %d; want %d, %d", i, a.copy.x, a.copy.y, want[2*i], want[2*i+1])
		}
	}
	runtime.ReadMemStats(&after)
	if n := after.TotalAlloc - before.TotalAlloc; n > 256<<10 {
		t.Errorf("4 repeats allocated %d KiB", n>>10)
	}
}

// New output, a resize, and a new terminal make the search read the matches
// again.
func TestSearchAfterChanges(t *testing.T) {
	a, _ := copyApp(t)
	press(a, "[")
	typeKeys(a, "?L5")
	enter(a) // L59, the newest
	feedLeft(a, "L5 new\r\n")
	typeKeys(a, "N") // down: the new line, not the oldest at the top
	if got := lineAt(t, a); got != "L5 new" || a.msg != "" {
		t.Errorf("after output at %q with %q, want the new line", got, a.msg)
	}

	// The resize moves the match to the next row.
	feedLeft(a, strings.Repeat(".", 70)+"TAIL\r\n")
	typeKeys(a, "?TAIL")
	enter(a)
	before := a.copy.y
	feedLeft(a, "\x1b_rex1;1;{\"type\":\"resize\",\"cols\":40,\"rows\":24}\x1b\\")
	a.copy.x, a.copy.y = 0, 0
	typeKeys(a, "N")
	if got := cursorChar(t, a); got != "T" || a.copy.y == before {
		t.Errorf("after a resize at %q in row %d (was %d)", got, a.copy.y, before)
	}

	// A terminal from a new stream.
	p := testPane(t, "one\r\ntwo TAIL\r\n")
	p.BlockID = "left"
	a.panes["left"].Close()
	a.panes["left"] = p
	a.copy.x, a.copy.y = 0, 0
	typeKeys(a, "N")
	if a.copy.x != 4 || a.copy.y != 1 {
		t.Errorf("in the new terminal at %d, %d", a.copy.x, a.copy.y)
	}
	typeKeys(a, "q")
	if a.search.on || a.search.scan != nil {
		t.Error("the search stays after copy mode")
	}
}
