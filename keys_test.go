package main

import (
	"testing"

	"github.com/zo-ll/tide"
)

func TestRexKey(t *testing.T) {
	cases := []struct {
		in              tide.Key
		key, mods, text string
		unshifted       int
	}{
		{tide.Key{Rune: 'a'}, "key_a", "", "a", 'a'},
		{tide.Key{Rune: 'A'}, "key_a", "shift", "A", 'a'},
		{tide.Key{Rune: '?'}, "slash", "shift", "?", '/'},
		{tide.Key{Rune: 'c', Mods: tide.ModCtrl}, "key_c", "ctrl", "", 'c'},
		{tide.Key{Rune: 'é'}, "unidentified", "", "é", 'é'},
		{tide.Key{Name: tide.KeyUp, Mods: tide.ModAlt}, "arrow_up", "alt", "", 0},
		{tide.Key{Name: tide.KeyEnter}, "enter", "", "", '\r'},
		{tide.Key{Name: tide.KeySpace}, "space", "", " ", ' '},
	}
	for _, c := range cases {
		got, ok := rexKey(c.in)
		if !ok {
			t.Fatalf("%v: not mapped", c.in)
		}
		if got.Key != c.key || got.Mods != c.mods || got.Text != c.text || got.Unshifted != c.unshifted {
			t.Errorf("%v: got %+v", c.in, *got)
		}
	}
}
