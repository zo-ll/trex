package main

import (
	"slices"
	"strings"
	"unicode"

	"github.com/zo-ll/tide"
)

// keyEvent is a key press in the shape client.key takes.
type keyEvent struct {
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
	tide.KeyEnter: "enter", tide.KeyTab: "tab", tide.KeyBackspace: "backspace",
	tide.KeyEscape: "escape", tide.KeySpace: "space",
	tide.KeyUp: "arrow_up", tide.KeyDown: "arrow_down", tide.KeyLeft: "arrow_left", tide.KeyRight: "arrow_right",
	tide.KeyHome: "home", tide.KeyEnd: "end", tide.KeyInsert: "insert", tide.KeyDelete: "delete",
	tide.KeyPageUp: "page_up", tide.KeyPageDown: "page_down",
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

func rexKey(k tide.Key) (*keyEvent, bool) {
	ev := &keyEvent{Action: "press", Text: k.Text()}
	mods := k.Mods
	if k.Name != "" {
		name, ok := namedKeys[k.Name]
		if !ok {
			return nil, false
		}
		ev.Key = name
		switch k.Name {
		case tide.KeyEnter:
			ev.Unshifted = '\r'
		case tide.KeyTab:
			ev.Unshifted = '\t'
		case tide.KeySpace:
			ev.Unshifted = ' '
		}
	} else {
		key, base, sh := physicalKey(k.Rune)
		// Ctrl+alt on a shifted ASCII character, such as ctrl+alt+<,
		// would reach programs as ESC and the character, which runs
		// another command, such as readline's ESC <. Before #8 it was
		// ESC and its US key; trex cannot know that key on other
		// layouts, so it sends nothing (measured in TestCtrlChordBytes).
		if key == "unidentified" && mods&(tide.ModCtrl|tide.ModAlt) == tide.ModCtrl|tide.ModAlt && strings.ContainsRune(shiftedASCII, k.Rune) {
			return nil, false
		}
		ev.Key, ev.Unshifted = key, int(base)
		if sh {
			mods |= tide.ModShift
			ev.ConsumedMod = "shift"
		}
		// For ctrl+/, ctrl+\ and ctrl+], also with alt, Rex builds the
		// control byte from the text, as it did from their US keys:
		// without the text they would reach no program. Any other text
		// would change what programs get, measured for every ASCII
		// punctuation chord in TestCtrlChordBytes.
		if key == "unidentified" && mods&^tide.ModAlt == tide.ModCtrl && strings.ContainsRune(ctrlText, k.Rune) {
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
	tide.KeyEscape: "esc", tide.KeyPageUp: "pageup", tide.KeyPageDown: "pagedown",
}

// keySpellings returns the spellings of a key that a binding may use, as
// the server spells them: the modifiers in the order ctrl, alt, shift,
// cmd, then the key as it types without shift, such as alt+shift+h for
// both alt+H and alt+shift+h. The second spelling names the physical key,
// such as alt+[KeyH].
func keySpellings(k tide.Key) []string {
	ev, ok := rexKey(k)
	if !ok {
		return nil
	}
	var mods strings.Builder
	for _, m := range []string{"ctrl", "alt", "shift", "super"} {
		if slices.Contains(strings.Split(ev.Mods, "+"), m) {
			mods.WriteString(strings.Replace(m, "super", "cmd", 1) + "+")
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
