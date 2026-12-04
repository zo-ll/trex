package main

import (
	"reflect"
	"testing"

	"github.com/zo-ll/trex/rexapi"
)

func window(layout *rexapi.Node) *rexapi.Window {
	return &rexapi.Window{Layers: []rexapi.Layer{{Kind: "tiled", Layout: layout}}}
}

func split(dir string, a, b string) *rexapi.Node {
	before := [4]float64{0, 0, 0.5, 1}
	after := [4]float64{0.5, 0, 0.5, 1}
	if dir == "vertical" {
		before = [4]float64{0, 0, 1, 0.5}
		after = [4]float64{0, 0.5, 1, 0.5}
	}
	return &rexapi.Node{Rect: [4]float64{0, 0, 1, 1}, Split: &rexapi.Split{
		Direction: dir,
		Before:    &rexapi.Node{Rect: before, BlockID: a},
		After:     &rexapi.Node{Rect: after, BlockID: b},
	}}
}

func TestPlaceWindowSideBySide(t *testing.T) {
	got := placeWindow(window(split("horizontal", "a", "b")), 80, 24)
	want := []placed{
		// a has a right border column at x 39; b reaches the edge.
		{blockID: "a", r: rect{0, 0, 39, 24}, outer: rect{0, 0, 40, 24}},
		{blockID: "b", r: rect{40, 0, 40, 24}, outer: rect{40, 0, 40, 24}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestPlaceWindowStacked(t *testing.T) {
	got := placeWindow(window(split("vertical", "top", "bottom")), 80, 24)
	want := []placed{
		{blockID: "top", r: rect{0, 0, 80, 11}, outer: rect{0, 0, 80, 12}},
		{blockID: "bottom", r: rect{0, 12, 80, 12}, outer: rect{0, 12, 80, 12}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

// A zoomed block fills the window, and the others are not placed.
func TestPlaceWindowZoomed(t *testing.T) {
	w := window(split("horizontal", "a", "b"))
	w.TiledZoomedBlockID = "b"
	got := placeWindow(w, 80, 24)
	want := []placed{{blockID: "b", r: rect{0, 0, 80, 24}, outer: rect{0, 0, 80, 24}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}
