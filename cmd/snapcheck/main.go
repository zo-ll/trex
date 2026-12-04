// snapcheck decodes a captured Rex terminal stream: the GHOSTSNP snapshot,
// then the rest as VT bytes, and prints the screen as plain text.
package main

import (
	"fmt"
	"os"

	"go.mitchellh.com/libghostty"
)

func main() {
	data, err := os.ReadFile(os.Args[1])
	must(err)
	d, err := libghostty.NewSnapshotDecoderBytes(data)
	must(err)
	term, err := d.Decode()
	must(err)
	off, err := d.SourceOffset()
	must(err)
	d.Close()
	fmt.Printf("snapshot: %d of %d bytes\nrest: %q\n", off, len(data), data[off:])
	term.Write(data[off:])
	f, err := libghostty.NewFormatter(term,
		libghostty.WithFormatterFormat(libghostty.FormatterFormatPlain),
		libghostty.WithFormatterTrim(true))
	must(err)
	s, _ := f.FormatString()
	fmt.Println("---- screen ----\n" + s)
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
