package app

import (
	"testing"

	"github.com/zo-ll/trex/internal/rexapi"
)

// floatLayer is a floating layer with one block.
func floatLayer(id, state string) rexapi.Layer {
	return rexapi.Layer{LayerID: id, Kind: "floating", State: state, Bounds: [4]float64{.1, .15, .8, .7},
		Layout: &rexapi.Node{Rect: [4]float64{.1, .15, .8, .7}, BlockID: "in " + id}}
}

func TestToggleFloating(t *testing.T) {
	for _, c := range []struct {
		name    string
		layers  []rexapi.Layer
		focused string
		empty   bool // no tiled pane
		method  string
		layer   any
		state   any
	}{
		{"none", nil, "left", false, "session.new_layer", nil, nil},
		{"shown, with the focus", []rexapi.Layer{floatLayer("a", "")}, "in a", false, "session.set_layer_state", "a", minimized},
		{"shown, without the focus", []rexapi.Layer{floatLayer("a", "")}, "left", false, "session.set_layer_state", "a", "normal"},
		{"hidden", []rexapi.Layer{floatLayer("a", minimized)}, "left", false, "session.set_layer_state", "a", "normal"},
		{"the front one is hidden", []rexapi.Layer{floatLayer("a", ""), floatLayer("b", minimized)}, "in a", false, "session.set_layer_state", "a", minimized},
		{"two hidden", []rexapi.Layer{floatLayer("a", minimized), floatLayer("b", minimized)}, "left", false, "session.set_layer_state", "b", "normal"},
		{"no other pane", []rexapi.Layer{floatLayer("a", "")}, "in a", true, "", nil, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, log := testApp(t, twoPanes(), c.focused)
			w := &a.view.Windows[0]
			w.Layers[0].LayerID = "tiled"
			if c.empty {
				w.Layers[0].Layout = nil
			}
			w.Layers = append(w.Layers, c.layers...)
			a.toggleFloating(nil)
			if c.method == "" {
				if len(*log) != 0 || a.msg == "" {
					t.Fatalf("sent %v, notice %q", *log, a.msg)
				}
				return
			}
			if len(*log) != 1 || (*log)[0].method != c.method || (*log)[0].payload["layer_id"] != c.layer || (*log)[0].payload["state"] != c.state {
				t.Errorf("sent %v", *log)
			}
		})
	}
	a, log := testApp(t, twoPanes(), "left")
	a.changed = 9 // the view does not have the last change yet
	a.toggleFloating(nil)
	if len(*log) != 0 {
		t.Errorf("sent %v before the last change is there", *log)
	}
}

func TestMinimizeFloating(t *testing.T) {
	for _, c := range []struct {
		name    string
		layers  []rexapi.Layer
		focused string
		layer   any
		state   any
	}{
		{"the one with the focus", []rexapi.Layer{floatLayer("a", ""), floatLayer("b", "")}, "in a", "a", minimized},
		{"a hidden one, before one without the focus", []rexapi.Layer{floatLayer("a", minimized), floatLayer("b", "")}, "left", "a", "normal"},
		{"the only one, without the focus", []rexapi.Layer{floatLayer("a", "")}, "left", "a", minimized},
	} {
		a, log := testApp(t, twoPanes(), c.focused)
		a.view.Windows[0].Layers[0].LayerID = "tiled"
		a.view.Windows[0].Layers = append(a.view.Windows[0].Layers, c.layers...)
		a.minimizeFloating()
		if len(*log) != 1 || (*log)[0].payload["layer_id"] != c.layer || (*log)[0].payload["state"] != c.state {
			t.Errorf("%s: sent %v", c.name, *log)
		}
	}
	a, log := testApp(t, twoPanes(), "left")
	a.minimizeFloating()
	if len(*log) != 0 {
		t.Errorf("without any: sent %v", *log)
	}
}
