package pane

import (
	"encoding/binary"
	"fmt"
	"slices"
	"strings"
	"testing"

	"go.mitchellh.com/libghostty"
)

// snapshotOf returns the snapshot of a terminal of cols×rows after output,
// with a scrollback of 64 MiB.
func snapshotOf(t testing.TB, cols, rows uint16, output string) []byte {
	t.Helper()
	src, err := libghostty.NewTerminal(libghostty.WithSize(cols, rows), libghostty.WithMaxScrollbackBytes(64<<20))
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	src.VTWrite([]byte(output))
	data, err := src.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// state is all that a test compares of a terminal: its screen and history as
// VT output with all extras, its scrollbar, and a new snapshot of it.
func state(t *testing.T, term *libghostty.Terminal) string {
	t.Helper()
	f, err := libghostty.NewFormatter(term, libghostty.WithFormatterFormat(libghostty.FormatterFormatVT), libghostty.WithFormatterExtras(libghostty.FormatterExtrasAll))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	vt, err := f.FormatString()
	if err != nil {
		t.Fatal(err)
	}
	sb, err := term.Scrollbar()
	if err != nil {
		t.Fatal(err)
	}
	snap, err := term.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%s\nscrollbar %+v\nsnapshot %x", vt, sb, snap)
}

// fullDecode is the decode before #101: all of the snapshot in one call.
func fullDecode(t *testing.T, snap []byte) *libghostty.Terminal {
	t.Helper()
	d, err := libghostty.NewSnapshotDecoderBytes(snap)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	d.SetCompressHistory(true)
	term, err := d.Decode()
	if err != nil {
		t.Fatal(err)
	}
	return term
}

// restoreAll runs the restore of p to its end, and returns the steps.
func restoreAll(t *testing.T, p *Pane, between func(step int)) int {
	t.Helper()
	steps := 0
	for p.Restoring() {
		if step := p.RestoreStep(); step.Err != nil {
			t.Fatal(step.Err)
		}
		steps++
		if between != nil {
			between(steps)
		}
	}
	return steps
}

// outputs are terminal outputs with history of several kinds.
func outputs() map[string]string {
	var colored strings.Builder
	for i := range 78 {
		fmt.Fprintf(&colored, "\x1b[38;2;%d;13;54m%c", i, 'a'+i%26)
	}
	return map[string]string{
		"plain":   strings.Repeat(strings.Repeat("x", 78)+"\r\n", 5000),
		"colored": strings.Repeat(colored.String()+"\x1b[0m\r\n", 3000),
		"unicode": strings.Repeat("中文 éが 🇮🇹 👍🏽 é \x1b[1;4mbold\x1b[0m\r\n", 3000),
		"wrapped": strings.Repeat(strings.Repeat("w", 200)+"\r\n", 2000), // 3 rows each
		"links":   strings.Repeat("\x1b]8;;https://x.org\x1b\\link\x1b]8;;\x1b\\ text\r\n", 2000),
		"cursor":  strings.Repeat("line\r\n", 3000) + "\x1b[5;7H\x1b[?25l\x1b[3 q",
		"alt":     strings.Repeat("main\r\n", 3000) + "\x1b[?1049h\x1b[2;2Halt screen",
	}
}

// The terminal after all restore steps is the terminal of a full decode, also
// with the live output that came with the end of the snapshot.
func TestRestoreAsFullDecode(t *testing.T) {
	for name, out := range outputs() {
		snap := snapshotOf(t, 80, 24, out)
		live := "\x1b[31mlive output\x1b[0m\r\n"
		want := fullDecode(t, snap)
		want.VTWrite([]byte(live))
		p := New("b", 1, nil)
		if _, err := p.Feed(append(append([]byte(nil), snap...), live...)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !p.Ready() {
			t.Fatalf("%s: no terminal after the snapshot", name)
		}
		steps := restoreAll(t, p, nil)
		if got, wanted := state(t, p.Term), state(t, want); got != wanted {
			t.Errorf("%s: after %d steps the terminal differs from a full decode", name, steps)
		}
		want.Close()
		p.Close()
	}
}

// Live output and a resize between the steps go where they go after a full
// decode: below the history, which the steps add above it.
func TestRestoreWithInputAndResize(t *testing.T) {
	snap := snapshotOf(t, 80, 24, outputs()["colored"])
	input := func(term interface{ VTWrite([]byte) }, step int) {
		term.VTWrite(fmt.Appendf(nil, "input %d\r\n", step))
	}
	p := New("b", 1, nil)
	defer p.Close()
	if _, err := p.Feed(snap); err != nil {
		t.Fatal(err)
	}
	var lines []int
	steps := restoreAll(t, p, func(step int) {
		if step%5 == 0 {
			p.Feed(fmt.Appendf(nil, "input %d\r\n", step))
			lines = append(lines, step)
		}
	})
	want := fullDecode(t, snap)
	defer want.Close()
	for _, step := range lines {
		input(want, step)
	}
	if got, wanted := state(t, p.Term), state(t, want); got != wanted {
		t.Errorf("with input between %d steps the terminal differs from a full decode", steps)
	}

	// A resize in the middle, as Rex sends it in the stream: it waits for the
	// rest of the history, then the same text goes into lines of the new width.
	p2 := New("b", 1, nil)
	defer p2.Close()
	p2.Feed(snap)
	restoreAll(t, p2, func(step int) {
		if step == 3 {
			if _, err := p2.Feed([]byte("\x1b_rex1;1;{\"type\":\"resize\",\"cols\":60,\"rows\":20}\x1b\\")); err != nil {
				t.Fatal(err)
			}
			if cols, _ := p2.Term.Cols(); cols != 80 {
				t.Error("the resize came before the rest of the history")
			}
		}
	})
	want2 := fullDecode(t, snap)
	defer want2.Close()
	want2.Resize(60, 20, 8, 16)
	// The pages of the history lie in other memory then, so a new snapshot of
	// the terminals differs; what they show, with all extras, does not.
	visible := func(term *libghostty.Terminal) string {
		s, _, _ := strings.Cut(state(t, term), "\nsnapshot ")
		return s
	}
	if got, wanted := visible(p2.Term), visible(want2); got != wanted {
		t.Errorf("after a resize during the restore the text differs (%d and %d bytes)", len(got), len(wanted))
	}
}

// plainText returns the text of the terminal, its lines joined.
func plainText(t *testing.T, term *libghostty.Terminal) string {
	t.Helper()
	f, err := libghostty.NewFormatter(term, libghostty.WithFormatterUnwrap(true))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	s, err := f.FormatString()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// The screen comes at once, and the history in many steps; each step that adds
// rows above the screen says how many and changes Gen.
func TestRestoreSteps(t *testing.T) {
	p := New("b", 1, nil)
	defer p.Close()
	if _, err := p.Feed(snapshotOf(t, 80, 24, outputs()["plain"])); err != nil {
		t.Fatal(err)
	}
	if !p.Restoring() {
		t.Fatal("no restore after a snapshot with history")
	}
	shifted, gen := 0, p.Gen()
	for p.Restoring() {
		step := p.RestoreStep()
		if step.Err != nil {
			t.Fatal(step.Err)
		}
		if step.Shift > 0 && p.Gen() == gen {
			t.Fatal("rows moved and Gen stayed")
		}
		gen = p.Gen()
		shifted += step.Shift
	}
	sb, _ := p.Term.Scrollbar()
	if shifted == 0 || uint64(shifted) > sb.Total {
		t.Errorf("the steps moved the rows by %d, of %d", shifted, sb.Total)
	}
}

// recordStarts returns where the records of a snapshot start, and their tags.
func recordStarts(snap []byte) (offs []int, tags []uint16) {
	for off := 10; off+10 <= len(snap); {
		offs = append(offs, off)
		tags = append(tags, binary.LittleEndian.Uint16(snap[off:]))
		off += 10 + int(binary.LittleEndian.Uint32(snap[off+2:]))
	}
	return offs, tags
}

// A history page that is not valid, or one that is missing, fails the
// restore, as it fails a full decode: the pane fails as for a snapshot that is
// not valid, and the restore frees what it holds, once.
func TestRestoreLateError(t *testing.T) {
	snap := snapshotOf(t, 80, 24, outputs()["plain"])
	offs, tags := recordStarts(snap)
	if tags[len(tags)-1] != 6 || tags[len(tags)-2] != 3 {
		t.Fatalf("the records end with tags %v, not a history page and FINISH", tags[len(tags)-2:])
	}
	last := offs[len(offs)-2] // the last history page
	corrupt := append([]byte(nil), snap...)
	corrupt[last+10+5] ^= 0xff // a byte of its payload: its CRC does not hold
	missing := append(append([]byte(nil), snap[:last]...), snap[offs[len(offs)-1]:]...)
	for name, bad := range map[string][]byte{"corrupt page": corrupt, "missing page": missing} {
		if d, err := libghostty.NewSnapshotDecoderBytes(bad); err == nil {
			if term, err := d.Decode(); err == nil {
				term.Close()
				t.Errorf("%s: a full decode takes it", name)
			}
			d.Close()
		}
		p := New("b", 1, nil)
		if _, err := p.Feed(bad); err != nil || !p.Ready() {
			t.Fatalf("%s: the screen did not come: %v", name, err)
		}
		freed := 0
		p.WhenRestored(func() { freed++ })
		var err error
		for p.Restoring() && err == nil {
			err = p.RestoreStep().Err
		}
		if err == nil || p.Failed() == nil {
			t.Fatalf("%s: gave %v, pane failed %v", name, err, p.Failed())
		}
		if out, _ := p.Feed([]byte("more")); out {
			t.Errorf("%s: the failed pane takes output", name)
		}
		p.Close()
		if freed != 1 {
			t.Errorf("%s: freed %d times", name, freed)
		}
	}
}

// What the restore holds is freed once: at its end, or with Close in the
// middle, and not again by a second Close.
func TestRestoreFreesOnce(t *testing.T) {
	snap := snapshotOf(t, 80, 24, outputs()["plain"])
	for _, stop := range []int{0, 3, -1} { // close before any step, in the middle, after the end
		p := New("b", 1, nil)
		p.Feed(snap)
		freed := 0
		p.WhenRestored(func() { freed++ })
		for step := 0; p.Restoring() && step != stop; step++ {
			p.RestoreStep()
		}
		p.Close()
		p.Close()
		if freed != 1 || p.Restoring() {
			t.Errorf("stop at %d: freed %d times, restoring %v", stop, freed, p.Restoring())
		}
	}
	q := New("b", 1, nil) // a pane without a restore frees at once
	freed := 0
	q.WhenRestored(func() { freed++ })
	if freed != 1 {
		t.Errorf("without a restore: freed %d times", freed)
	}
}

// Output that comes during the restore acts as after a full decode: an erase
// of the scrollback or a reset leaves no old history, a resize reflows all of
// it, and a sequence in two parts stays one. It waits for the history, also
// the output that came with the end of the snapshot.
func TestRestoreHoldsOutputForAfterTheHistory(t *testing.T) {
	snap := snapshotOf(t, 80, 24, strings.Repeat("original line\r\n", 20000))
	resize := func(cols, rows int) string {
		return fmt.Sprintf("\x1b_rex1;1;{\"type\":\"resize\",\"cols\":%d,\"rows\":%d}\x1b\\", cols, rows)
	}
	for name, parts := range map[string][]string{
		"erase scrollback":  {"\x1b[3J"},
		"erase all":         {"\x1b[H\x1b[2J\x1b[3J"},
		"reset":             {"\x1bc"},
		"split erase":       {"\x1b[", "3J"},
		"alternate screen":  {"\x1b[?1049hOTHER\x1b[?1049l"},
		"ordinary":          {strings.Repeat("out\r\n", 1000)},
		"same size":         {resize(80, 24), "after\r\n"},
		"new width":         {resize(70, 24), "after\r\n"},
		"with the snapshot": {}, // the erase comes in the snapshot's message
		"resize then erase": {resize(60, 20), "\x1b[3J"},
	} {
		for _, at := range []int{0, 3} {
			want := fullDecode(t, snap)
			first := snap
			if name == "with the snapshot" {
				first = append(append([]byte(nil), snap...), "\x1b[3J"...)
				want.VTWrite([]byte("\x1b[3J"))
			}
			p := New("b", 1, nil)
			if _, err := p.Feed(first); err != nil {
				t.Fatal(err)
			}
			for range at {
				p.RestoreStep()
			}
			for _, part := range parts {
				if out, err := p.Feed([]byte(part)); err != nil || out {
					t.Fatalf("%s: the output did not wait: %v, %v", name, out, err)
				}
			}
			// The reference gets the same bytes through a pane that has all
			// of the history already.
			ref := New("b", 1, nil)
			ref.SetTerminal(want)
			for _, part := range parts {
				ref.Feed([]byte(part))
			}
			restoreAll(t, p, nil)
			if got, wanted := state(t, p.Term), state(t, want); got != wanted {
				gv, _, _ := strings.Cut(got, "\nsnapshot ")
				wv, _, _ := strings.Cut(wanted, "\nsnapshot ")
				t.Errorf("%s after %d steps: differs from a full decode (visible state equal: %v); original lines %d and %d",
					name, at, gv == wv, strings.Count(plainText(t, p.Term), "original"), strings.Count(plainText(t, want), "original"))
			}
			p.Close()
			ref.Close()
		}
	}
}

// A late error drops the output that waited: none of it reaches the terminal.
func TestRestoreErrorDropsHeldOutput(t *testing.T) {
	snap := snapshotOf(t, 80, 24, outputs()["plain"])
	offs, _ := recordStarts(snap)
	snap[offs[len(offs)-2]+15] ^= 0xff
	p := New("b", 1, nil)
	defer p.Close()
	p.Feed(append(snap, "HELD OUTPUT"...))
	p.Feed([]byte("MORE"))
	if p.Held() != len("HELD OUTPUT")+len("MORE") {
		t.Fatalf("%d bytes wait", p.Held())
	}
	var err error
	for p.Restoring() && err == nil {
		err = p.RestoreStep().Err
	}
	if err == nil || p.Held() != 0 || strings.Contains(plainText(t, p.Term), "HELD") {
		t.Errorf("error %v, %d bytes wait, the output reached the terminal: %v", err, p.Held(), strings.Contains(plainText(t, p.Term), "HELD"))
	}
}

// The output that waited reaches the terminal in parts of heldStep, a step
// each, so that much output does not stop the main loop.
func TestRestoreWritesHeldOutputInParts(t *testing.T) {
	snap := snapshotOf(t, 80, 24, outputs()["plain"])
	steps := func(held int) int {
		p := New("b", 1, nil)
		defer p.Close()
		p.Feed(snap)
		p.Feed([]byte(strings.Repeat("x", held)))
		return restoreAll(t, p, nil)
	}
	if without, with := steps(0), steps(200<<10); with-without != 3 { // 4 parts of 64 KiB for 200 KiB, instead of an empty one
		t.Errorf("%d steps without output, %d with 200 KiB", without, with)
	}
}

// Each message of Rex that waited, such as a resize, has a step of its own:
// a resize reflows all the history. Their order stays, also for one that
// comes in two parts, and so does the final state.
func TestRestoreOneResizePerStep(t *testing.T) {
	snap := snapshotOf(t, 80, 24, outputs()["colored"])
	resize := func(cols int) string {
		return fmt.Sprintf("\x1b_rex1;1;{\"type\":\"resize\",\"cols\":%d,\"rows\":24}\x1b\\", cols)
	}
	var all string
	for cols := 79; cols >= 74; cols-- {
		all += resize(cols) + fmt.Sprintf("at %d\r\n", cols)
	}
	split := strings.Index(all, "\"cols\":77")
	for name, parts := range map[string][]string{
		"separate":      strings.SplitAfter(all, "\r\n"),
		"one message":   {all},
		"split message": {all[:split], all[split:]},
	} {
		p := New("b", 1, nil)
		p.Feed(snap)
		for _, part := range parts {
			p.Feed([]byte(part))
		}
		var widths []int
		for p.Restoring() {
			before, _ := p.Term.Cols()
			if step := p.RestoreStep(); step.Err != nil {
				t.Fatal(step.Err)
			}
			if after, _ := p.Term.Cols(); after != before {
				widths = append(widths, int(after))
			}
		}
		if want := []int{79, 78, 77, 76, 75, 74}; !slices.Equal(widths, want) {
			t.Errorf("%s: the widths after the steps are %v, want %v", name, widths, want)
		}
		want := fullDecode(t, snap)
		ref := New("b", 1, nil)
		ref.SetTerminal(want)
		ref.Feed([]byte(all))
		if got, wanted := state(t, p.Term), state(t, want); got != wanted {
			t.Errorf("%s: the state differs from a full decode with the same resizes", name)
		}
		p.Close()
		ref.Close()
	}
}

// Output that waited goes in parts of at most heldStep, wherever a sequence
// lies: an ordinary one or a message of Rex that ends or begins at the edge of
// a part, or one that the edge cuts. A resize still has a step of its own, and
// the final state is that of a full decode.
func TestRestoreHeldPartsAtTheEdge(t *testing.T) {
	snap := snapshotOf(t, 80, 24, strings.Repeat(strings.Repeat("h", 78)+"\r\n", 1500)) // some pages
	resize := func(cols int) string {
		return fmt.Sprintf("\x1b_rex1;1;{\"type\":\"resize\",\"cols\":%d,\"rows\":24}\x1b\\", cols)
	}
	sequences := map[string]string{
		"color":       "\x1b[31m",
		"resize":      resize(70),
		"two resizes": resize(70) + resize(60),
		"link":        "\x1b]8;;https://x.org\x1b\\link\x1b]8;;\x1b\\",
	}
	for name, seq := range sequences {
		resizes := strings.Count(seq, "resize")
		// The edge before, at and after the sequence; in the start of a Rex
		// message, in its middle and in its ST; and an ESC at the edge.
		marker := len("\x1b_rex1;1;")
		for _, k := range []int{len(seq) + 1, len(seq), len(seq) - 1, len(seq) - 2, len(seq) / 2, marker, marker - 1, 2, 1, 0, -1} {
			off := heldStep - k
			data := []byte(strings.Repeat("x", off) + seq + strings.Repeat("y\r\n", 1<<16))[:160<<10]
			p := New("b", 1, nil)
			p.Feed(snap)
			ref := New("b", 1, nil)
			ref.SetTerminal(fullDecode(t, snap))
			for rest := data; len(rest) > 0; rest = rest[min(len(rest), 64<<10):] {
				msg := rest[:min(len(rest), 64<<10)]
				p.Feed(msg)
				ref.Feed(msg)
			}
			seen := 0
			for p.Restoring() {
				held, cols := p.Held(), 0
				if c, err := p.Term.Cols(); err == nil {
					cols = int(c)
				}
				if step := p.RestoreStep(); step.Err != nil {
					t.Fatal(step.Err)
				}
				if n := held - p.Held(); n > heldStep {
					t.Fatalf("%s at %d: a step wrote %d bytes", name, off, n)
				}
				if c, _ := p.Term.Cols(); int(c) != cols {
					seen++ // two resizes in one step count as one
				}
			}
			if seen != resizes {
				t.Errorf("%s at %d: %d steps changed the width, want %d", name, off, seen, resizes)
			}
			if got, want := visibleState(t, p.Term), visibleState(t, ref.Term); got != want {
				t.Errorf("%s at %d: the state differs from a full decode", name, off)
			}
			p.Close()
			ref.Close()
		}
	}
}

// visibleState is state without a new snapshot: what the terminal shows, with
// all extras, and its scrollbar.
func visibleState(t *testing.T, term *libghostty.Terminal) string {
	t.Helper()
	f, err := libghostty.NewFormatter(term, libghostty.WithFormatterFormat(libghostty.FormatterFormatVT), libghostty.WithFormatterExtras(libghostty.FormatterExtrasAll))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	vt, err := f.FormatString()
	if err != nil {
		t.Fatal(err)
	}
	sb, _ := term.Scrollbar()
	return fmt.Sprintf("%s\nscrollbar %+v", vt, sb)
}
