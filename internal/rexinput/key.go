// Package rexinput translates key and mouse events from the host terminal to
// the events that Rex takes.
package rexinput

import (
	"slices"
	"strings"
	"unicode"

	"github.com/zo-ll/tide/input"
)

// KeyEvent is a key press in the shape client.key takes.
type KeyEvent struct {
	Key         string `json:"key"`
	Mods        string `json:"mods"`
	ConsumedMod string `json:"consumed_mods"`
	Text        string `json:"text"`
	Unshifted   int    `json:"unshifted_codepoint"`
	Composing   bool   `json:"composing"`
	Action      string `json:"action"`
}

// Rex names physical keys after W3C KeyboardEvent codes in snake_case.
var namedKeys = map[string]string{
	input.KeyEnter: "enter", input.KeyTab: "tab", input.KeyBackspace: "backspace",
	input.KeyEscape: "escape", input.KeySpace: "space",
	input.KeyUp: "arrow_up", input.KeyDown: "arrow_down", input.KeyLeft: "arrow_left", input.KeyRight: "arrow_right",
	input.KeyHome: "home", input.KeyEnd: "end", input.KeyInsert: "insert", input.KeyDelete: "delete",
	input.KeyPageUp: "page_up", input.KeyPageDown: "page_down",
	"f1": "f1", "f2": "f2", "f3": "f3", "f4": "f4", "f5": "f5", "f6": "f6",
	"f7": "f7", "f8": "f8", "f9": "f9", "f10": "f10", "f11": "f11", "f12": "f12",
}

// physicalKey maps a typed rune to its physical key, the rune that key
// types without shift, and whether shift produced r. The terminal sends
// a typed character, not the key that typed it, so trex knows the key only
// where layouts agree: letters and digits are where they are on a US
// keyboard on the user's layouts. Every other rune, such as punctuation,
// is "unidentified", with the rune itself as its unshifted rune: on an
// Italian keyboard "?" is shift+' and "[" is AltGr+è, so a US guess, such
// as shift+/, would be a wrong key. The server then uses the text.
func physicalKey(r rune) (key string, base rune, shift bool) {
	switch {
	case r >= 'a' && r <= 'z':
		return "key_" + string(r), r, false
	case r >= 'A' && r <= 'Z':
		lr := unicode.ToLower(r)
		return "key_" + string(lr), lr, true
	case r >= '0' && r <= '9':
		return "digit_" + string(r), r, false
	}
	return "unidentified", r, false
}

// Key converts a key press. ok is false for a key that trex does not send.
func Key(k input.Key) (*KeyEvent, bool) {
	ev := &KeyEvent{Action: "press", Text: k.Text()}
	mods := k.Mods
	if k.Name != "" {
		name, ok := namedKeys[k.Name]
		if !ok {
			return nil, false
		}
		ev.Key = name
		switch k.Name {
		case input.KeyEnter:
			ev.Unshifted = '\r'
		case input.KeyTab:
			ev.Unshifted = '\t'
		case input.KeySpace:
			ev.Unshifted = ' '
		}
	} else {
		key, base, sh := physicalKey(k.Rune)
		// Ctrl+alt on a shifted ASCII character, such as ctrl+alt+<,
		// would reach programs as ESC and the character, which runs
		// another command, such as readline's ESC <. Before #8 it was
		// ESC and its US key; trex cannot know that key on other
		// layouts, so it sends nothing (measured in TestCtrlChordBytes).
		if key == "unidentified" && mods&(input.ModCtrl|input.ModAlt) == input.ModCtrl|input.ModAlt && strings.ContainsRune(shiftedASCII, k.Rune) {
			return nil, false
		}
		ev.Key, ev.Unshifted = key, int(base)
		if sh {
			mods |= input.ModShift
			ev.ConsumedMod = "shift"
		}
		// For ctrl+/, ctrl+\ and ctrl+], also with alt, Rex builds the
		// control byte from the text, as it did from their US keys:
		// without the text they would reach no program. Any other text
		// would change what programs get, measured for every ASCII
		// punctuation chord in TestCtrlChordBytes.
		if key == "unidentified" && mods&^input.ModAlt == input.ModCtrl && strings.ContainsRune(ctrlText, k.Rune) {
			ev.Text = string(k.Rune)
		}
	}
	ev.Mods = mods.String()
	return ev, true
}

// shiftedASCII holds the ASCII punctuation that a US keyboard types with
// shift.
const shiftedASCII = "!\"#$%&()*+:<>?@^_{|}~"

// ctrlText holds the punctuation whose ctrl chords carry their text.
const ctrlText = "/\\]"

// Rex spells these keys by name; tide names the others the same way.
var keyNames = map[string]string{
	input.KeyEscape: "esc", input.KeyPageUp: "pageup", input.KeyPageDown: "pagedown",
}

// Spellings returns the spellings of a key that a binding may use, as
// the server spells them: the modifiers in the order ctrl, alt, shift,
// cmd, then the key as it types without shift, such as alt+shift+h for
// both alt+H and alt+shift+h. The second spelling names the physical key,
// such as alt+[KeyH].
func Spellings(k input.Key) []string {
	ev, ok := Key(k)
	if !ok {
		return nil
	}
	var mods strings.Builder
	held := strings.Split(ev.Mods, "+")
	for _, m := range [...]struct{ name, spelled string }{{"ctrl", "ctrl+"}, {"alt", "alt+"}, {"shift", "shift+"}, {"super", "cmd+"}} {
		if slices.Contains(held, m.name) {
			mods.WriteString(m.spelled)
		}
	}
	base := k.Name
	if base == "" {
		base = string(unicode.ToLower(rune(ev.Unshifted)))
	} else if n, ok := keyNames[base]; ok {
		base = n
	}
	out := []string{mods.String() + base}
	if ev.Key != "unidentified" {
		var code strings.Builder
		for _, w := range strings.Split(ev.Key, "_") {
			code.WriteString(strings.ToUpper(w[:1]) + w[1:])
		}
		out = append(out, mods.String()+"["+code.String()+"]")
	}
	return out
}

// spelled has the keys without modifiers, by their spellings.
var spelled = func() map[string]input.Key {
	keys := map[string]input.Key{}
	add := func(k input.Key) {
		for _, s := range Spellings(k) {
			keys[s] = k
		}
	}
	for name := range namedKeys {
		add(input.Key{Name: name})
	}
	for _, r := range "abcdefghijklmnopqrstuvwxyz0123456789" {
		add(input.Key{Rune: r})
	}
	return keys
}()

// Parse returns the key of a spelling in a binding, as the terminal tells it. ok
// is false for a key that trex cannot know, such as [BracketLeft].
func Parse(spelling string) (k input.Key, ok bool) {
	var mods input.Mods
	base := spelling
	for _, m := range []struct {
		name string
		mod  input.Mods
	}{{"ctrl+", input.ModCtrl}, {"alt+", input.ModAlt}, {"shift+", input.ModShift}, {"cmd+", input.ModSuper}} {
		if rest, found := strings.CutPrefix(base, m.name); found {
			base, mods = rest, mods|m.mod
		}
	}
	if k, ok = spelled[base]; !ok {
		r := []rune(base)
		if len(r) != 1 {
			return input.Key{}, false
		}
		k = input.Key{Rune: r[0]}
	}
	if unicode.IsLower(k.Rune) && mods&input.ModShift != 0 {
		k.Rune, mods = unicode.ToUpper(k.Rune), mods&^input.ModShift
	}
	k.Mods = mods
	return k, len(Spellings(k)) > 0
}
