package app

import "testing"

// Text in the status line is cut between characters, not inside an emoji that
// is a sequence of runes.
func TestCutWholeCharacters(t *testing.T) {
	const thumb = "👍🏽" // two cells
	for w, want := range []string{"", "a", "a", "a" + thumb, "a" + thumb + "b", "a" + thumb + "b"} {
		if got := fit("a"+thumb+"b", w); got != want {
			t.Errorf("fit in %d cells: %+q, want %+q", w, got, want)
		}
	}
	a := &app{}
	a.search.typed = []rune("a" + thumb + "b")
	for w, want := range []string{"", "b", "b", thumb + "b", "a" + thumb + "b", "a" + thumb + "b"} {
		if got := a.searchText(w); got != "/"+want+"▏" {
			t.Errorf("search text in %d cells: %+q, want %+q", w, got, want)
		}
	}
}
