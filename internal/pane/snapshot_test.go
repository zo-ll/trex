package pane

import (
	"encoding/binary"
	"errors"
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

// The collector reserves each growth of its memory before it makes it, holds
// no more than the end of the record that it collects, and gives the same
// snapshot as a pane that collects it itself.
func TestCollector(t *testing.T) {
	snap := helloSnap(t)
	data := append(snap, "live\r\n"...)
	for _, size := range []int{1, 7, 100, len(data)} {
		var c Collector
		reserved, end := 0, -1
		for rest := data; len(rest) > 0 && end < 0; {
			n := min(size, len(rest))
			var err error
			if end, err = c.Add(rest[:n], func(n int) error { reserved += n; return nil }); err != nil {
				t.Fatal(err)
			}
			rest = rest[n:]
		}
		if end != len(snap) {
			t.Fatalf("chunks of %d: end %d, want %d", size, end, len(snap))
		}
		if reserved != c.Held() || c.Held() > 2*len(c.Bytes())+64 {
			t.Errorf("chunks of %d: reserved %d, holds %d for %d bytes", size, reserved, c.Held(), len(c.Bytes()))
		}
		p := New("b", 1, nil)
		if _, err := p.Feed(c.Bytes()); err != nil || !p.Ready() {
			t.Fatalf("chunks of %d: %v", size, err)
		}
		if p.Snap != nil {
			t.Errorf("chunks of %d: the pane keeps the snapshot", size)
		}
		p.Close()
	}
}

// A record that does not come in full makes the buffer grow only to its end;
// a reserve that fails stops the collector.
func TestCollectorBounds(t *testing.T) {
	head := append([]byte("GHOSTSNP\x01\x00"), record(1, 1000)[:10]...) // a record of 1000 bytes
	var c Collector
	reserve := func(int) error { return nil }
	if _, err := c.Add(head, reserve); err != nil {
		t.Fatal(err)
	}
	for range 50 {
		if _, err := c.Add(make([]byte, 10), reserve); err != nil {
			t.Fatal(err)
		}
	}
	if c.Held() > 20+1000 {
		t.Errorf("holds %d bytes for a record that ends at %d", c.Held(), 20+1000)
	}
	stop := errors.New("no memory")
	var d Collector
	if _, err := d.Add(head, func(int) error { return stop }); err != stop || d.Held() != 0 {
		t.Errorf("got %v, holds %d", err, d.Held())
	}
}
