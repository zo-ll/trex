package main

import (
	"bytes"
	"fmt"
	"os"

	"github.com/zo-ll/tide/term"
)

// The characters that the harness looks for in what reaches the terminal.
// Nothing else on the screen has them, and they cannot be part of an escape
// sequence.
const readyMark = 'Ω'

func echoMark(i int) string { return string(rune('а' + i%26)) } // Cyrillic
func doneMark(i int) string { return string(rune('α' + i%16)) } // Greek

// paneMain is the program in a pane. With "echo", it answers each key with
// one character, or with a payload for the keys 1 to 3. With "flood", it
// writes output without end.
func paneMain(mode string) {
	if mode == "flood" {
		line := payload("plain", 64<<10)
		for {
			if _, err := os.Stdout.Write(line); err != nil {
				return
			}
		}
	}
	t, err := term.Open(os.Stdin, os.Stdout)
	if err != nil {
		os.Exit(1)
	}
	if err := t.EnterRaw(); err != nil {
		os.Exit(1)
	}
	defer t.Close()
	data := map[byte][]byte{}
	for i, k := range payloadKinds {
		data['1'+byte(i)] = payload(k, payloadSize)
	}
	fmt.Printf("\x1b[2J\x1b[H%c\r\n", readyMark)
	runs := 0
	buf := make([]byte, 64)
	for {
		n, err := os.Stdin.Read(buf)
		if err != nil {
			return
		}
		for _, b := range buf[:n] {
			switch {
			case b >= 'a' && b <= 'z':
				os.Stdout.WriteString("\r" + echoMark(int(b-'a')))
			case data[b] != nil:
				os.Stdout.WriteString("\x1b[2J\x1b[H")
				os.Stdout.Write(data[b])
				os.Stdout.WriteString("\x1b[0m\r\n" + doneMark(runs) + "\r\n")
				runs++
			}
		}
	}
}

const payloadSize = 10 << 20

var payloadKinds = []string{"plain", "color", "wide"}

// payload returns about size bytes of output lines of one kind.
func payload(kind string, size int) []byte {
	var b bytes.Buffer
	b.Grow(size + 256)
	for i := 0; b.Len() < size; i++ {
		switch kind {
		case "plain":
			fmt.Fprintf(&b, "%08d the quick brown fox jumps over the lazy dog, again and again\r\n", i)
		case "color":
			for j := 0; j < 8; j++ {
				fmt.Fprintf(&b, "\x1b[%d;38;5;%dmword%d ", j%2, (i+j)%256, j)
			}
			b.WriteString("\x1b[0m\r\n")
		case "wide":
			fmt.Fprintf(&b, "%08d 漢字仮名交じり文の端末出力を測定する\r\n", i)
		}
	}
	return b.Bytes()
}
