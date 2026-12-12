package pane

import (
	"encoding/binary"
	"os"
	"strings"
	"testing"

	"go.mitchellh.com/libghostty"
)

// hello.snap is a snapshot from Rex of a block that printed one line.
func helloSnap(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/hello.snap")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// screenText returns the text of the terminal of p.
func screenText(t *testing.T, p *Pane) string {
	t.Helper()
	f, err := libghostty.NewFormatter(p.Term)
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

// record returns a snapshot record with tag and a payload of n bytes.
func record(tag uint16, n int) []byte {
	b := make([]byte, 10+n)
	binary.LittleEndian.PutUint16(b, tag)
	binary.LittleEndian.PutUint32(b[2:], uint32(n))
	return b
}

// A snapshot in many small messages works, with live output after its
// FINISH record in the same message.
func TestSnapshotInChunks(t *testing.T) {
	for _, size := range []int{1, 7, 100, 1 << 20} {
		p := New("b", 1, nil)
		data := append(helloSnap(t), "live output\r\n"...)
		for len(data) > 0 {
			n := min(size, len(data))
			if _, err := p.Feed(data[:n]); err != nil {
				t.Fatalf("chunks of %d: %v", size, err)
			}
			data = data[n:]
		}
		if !p.Ready() {
			t.Fatalf("chunks of %d: no terminal", size)
		}
		if p.Snap != nil {
			t.Errorf("chunks of %d: keeps %d snapshot bytes", size, len(p.Snap))
		}
		text := screenText(t, p)
		if !strings.Contains(text, "hello from the snapshot") || !strings.Contains(text, "live output") {
			t.Errorf("chunks of %d: screen %q", size, text)
		}
		if out, err := p.Feed([]byte("more\r\n")); err != nil || !out {
			t.Errorf("chunks of %d: live output %v, %v", size, out, err)
		}
		p.Close()
	}
}

// Input that is no snapshot fails as early as it can, and frees its bytes.
func TestSnapshotFailsEarly(t *testing.T) {
	defer func(n int) { snapLimit = n }(snapLimit)
	snapLimit = 1 << 20
	header := []byte("GHOSTSNP\x01\x00")
	cases := map[string][][]byte{
		"not a snapshot":   {[]byte("GHOST"), []byte("XYZ")},
		"record too large": {header, record(1, snapLimit)[:10]},
		"too large in all": {header, record(1, snapLimit/2), record(1, snapLimit/2)},
		"decoder error":    {header, record(6, 0)}, // FINISH without contents
	}
	for name, chunks := range cases {
		p := New("b", 1, nil)
		var err error
		for i, c := range chunks {
			if _, err = p.Feed(c); err != nil {
				if i != len(chunks)-1 {
					t.Errorf("%s: fails at chunk %d: %v", name, i, err)
				}
				break
			}
		}
		if err == nil || p.Failed() == nil {
			t.Errorf("%s: no error", name)
		}
		if p.Snap != nil || p.Ready() {
			t.Errorf("%s: keeps %d bytes, ready %v", name, len(p.Snap), p.Ready())
		}
		p.Close()
	}
}

// After a failed snapshot, the pane drops what its stream sends, also what
// looks like a new snapshot, and reports the error only once.
func TestFailedSnapshotDropsData(t *testing.T) {
	p := New("b", 1, nil)
	defer p.Close()
	if _, err := p.Feed([]byte("GHOSTSNP\x01\x00\x06\x00\x00\x00\x00\x00\x00\x00\x00\x00")); err == nil {
		t.Fatal("no error for a snapshot without contents")
	}
	chunk := make([]byte, 64<<10)
	for range 256 {
		if _, err := p.Feed(chunk); err != nil {
			t.Fatalf("error again: %v", err)
		}
	}
	if _, err := p.Feed(helloSnap(t)); err != nil {
		t.Fatal(err)
	}
	if p.Snap != nil || p.Ready() {
		t.Errorf("keeps %d bytes (capacity %d), ready %v", len(p.Snap), cap(p.Snap), p.Ready())
	}
}

// Only the snapshot counts for the limit: live output after FINISH in the
// same message does not, and reaches the terminal once. A snapshot one byte
// over the limit fails.
func TestSnapshotLimitEndsAtFinish(t *testing.T) {
	defer func(n int) { snapLimit = n }(snapLimit)
	snap := helloSnap(t)
	data := append(snap, "live\r\n"...)
	snapLimit = len(snap)
	for name, cut := range map[string]int{"apart": len(snap), "together": len(data), "split": 5} {
		p := New("b", 1, nil)
		if _, err := p.Feed(data[:cut]); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := p.Feed(data[cut:]); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !p.Ready() {
			t.Fatalf("%s: no terminal", name)
		}
		if n := strings.Count(screenText(t, p), "live"); n != 1 {
			t.Errorf("%s: the live output is on the screen %d times", name, n)
		}
		p.Close()
	}
	snapLimit = len(snap) - 1
	p := New("b", 1, nil)
	defer p.Close()
	if _, err := p.Feed(data); err == nil || p.Ready() {
		t.Error("a snapshot over the limit works")
	}
}
