package pane

import (
	"encoding/binary"
	"fmt"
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
		if _, _, err := p.RestoreStep(); err != nil {
			t.Fatal(err)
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

	// A resize in the middle, as Rex sends it in the stream: the rest of the
	// history comes first, then the same text goes into lines of the new width.
	p2 := New("b", 1, nil)
	defer p2.Close()
	p2.Feed(snap)
	restoreAll(t, p2, func(step int) {
		if step == 3 {
			if _, err := p2.Feed([]byte("\x1b_rex1;1;{\"type\":\"resize\",\"cols\":60,\"rows\":20}\x1b\\")); err != nil {
				t.Fatal(err)
			}
			if p2.Restoring() {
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
		_, shift, err := p.RestoreStep()
		if err != nil {
			t.Fatal(err)
		}
		if shift > 0 && p.Gen() == gen {
			t.Fatal("rows moved and Gen stayed")
		}
		gen = p.Gen()
		shifted += shift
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
			_, _, err = p.RestoreStep()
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
