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
//
// A ctrl chord is different: Rex builds its control byte, such as 0x1f
// for ctrl+/, from the physical key, and the byte depends only on the
// character, on every layout. So for ctrl, punctuation names the key
// that types it on a US keyboard.
func physicalKey(r rune, ctrl bool) (key string, base rune, shift bool) {
	switch {
	case r >= 'a' && r <= 'z':
		return "key_" + string(r), r, false
	case r >= 'A' && r <= 'Z':
		lr := unicode.ToLower(r)
		return "key_" + string(lr), lr, true
	case r >= '0' && r <= '9':
		return "digit_" + string(r), r, false
	case !ctrl:
		return "unidentified", r, false
	}
	if k, ok := usPunct[r]; ok {
		return k, r, false
	}
	if b, ok := usShifted[r]; ok {
		k, _, _ := physicalKey(b, ctrl)
		return k, b, true
	}
	return "unidentified", r, false
}

// usPunct names the US keys of ASCII punctuation, and usShifted the
// unshifted character of each shifted one, for ctrl chords.
var usPunct = map[rune]string{
	'`': "backquote", '-': "minus", '=': "equal", '[': "bracket_left", ']': "bracket_right",
	'\\': "backslash", ';': "semicolon", '\'': "quote", ',': "comma", '.': "period", '/': "slash",
}

var usShifted = map[rune]rune{
	'~': '`', '!': '1', '@': '2', '#': '3', '$': '4', '%': '5', '^': '6', '&': '7',
	'*': '8', '(': '9', ')': '0', '_': '-', '+': '=', '{': '[', '}': ']', '|': '\\',
	':': ';', '"': '\'', '<': ',', '>': '.', '?': '/',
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
		key, base, sh := physicalKey(k.Rune, k.Mods&tide.ModCtrl != 0)
		ev.Key, ev.Unshifted = key, int(base)
		if sh {
			mods |= tide.ModShift
			ev.ConsumedMod = "shift"
		}
	}
	ev.Mods = mods.String()
	return ev, true
}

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
