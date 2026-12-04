package main

import (
	"github.com/zo-ll/tide"
	"go.mitchellh.com/libghostty"
)

// Cell size used to turn pane cells into the pixel positions the encoder
// takes. Any non-zero size works, because positions sit in cell centers.
const mouseCellW, mouseCellH = 10, 20

// encodeMouse returns the bytes the program in the pane expects for a mouse
// event at pane cell x, y, following the program's tracking mode and
// format. It returns nil when the program wants no report for this event.
func (p *pane) encodeMouse(m tide.Mouse, x, y int) ([]byte, error) {
	if !p.ready() {
		return nil, nil
	}
	if p.menc == nil {
		enc, err := libghostty.NewMouseEncoder()
		if err != nil {
			return nil, err
		}
		p.menc = enc
	}
	if err := p.menc.SetFromTerminal(p.term); err != nil {
		return nil, err
	}
	cols, _ := p.term.Cols()
	rows, _ := p.term.Rows()
	if err := p.menc.SetSize(libghostty.MouseEncoderSize{
		ScreenWidth: uint32(cols) * mouseCellW, ScreenHeight: uint32(rows) * mouseCellH,
		CellWidth: mouseCellW, CellHeight: mouseCellH,
	}); err != nil {
		return nil, err
	}

	ev, err := libghostty.NewMouseEvent()
	if err != nil {
		return nil, err
	}
	defer ev.Close()

	action, button := libghostty.MouseActionPress, libghostty.MouseButtonLeft
	switch {
	case m.Wheel < 0:
		button = libghostty.MouseButtonFour
	case m.Wheel > 0:
		button = libghostty.MouseButtonFive
	case m.Motion:
		action = libghostty.MouseActionMotion
	case !m.Press:
		action = libghostty.MouseActionRelease
	}
	if m.Wheel == 0 {
		switch m.Button {
		case 1:
			button = libghostty.MouseButtonMiddle
		case 2:
			button = libghostty.MouseButtonRight
		case 3: // motion with no button held
			button = libghostty.MouseButtonUnknown
		}
	}
	if err := ev.SetAction(action); err != nil {
		return nil, err
	}
	if button == libghostty.MouseButtonUnknown {
		err = ev.ClearButton()
	} else {
		err = ev.SetButton(button)
	}
	if err != nil {
		return nil, err
	}
	if err := ev.SetMods(ghosttyMods(m.Mods)); err != nil {
		return nil, err
	}
	if err := ev.SetPosition(libghostty.MousePosition{
		X: float32(x*mouseCellW + mouseCellW/2),
		Y: float32(y*mouseCellH + mouseCellH/2),
	}); err != nil {
		return nil, err
	}
	return p.menc.Encode(ev)
}

func ghosttyMods(m tide.Mods) libghostty.Mods {
	var g libghostty.Mods
	if m&tide.ModShift != 0 {
		g |= libghostty.ModShift
	}
	if m&tide.ModCtrl != 0 {
		g |= libghostty.ModCtrl
	}
	if m&tide.ModAlt != 0 {
		g |= libghostty.ModAlt
	}
	if m&tide.ModSuper != 0 {
		g |= libghostty.ModSuper
	}
	return g
}
