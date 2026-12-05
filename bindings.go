package main

// directHelp describes the keys and mouse actions that need no prefix. They
// are matched in handleInput and handleMouse; TestDirectHelpMatchesBehavior
// checks each row against them.
var directHelp = [][2]string{
	{"`M-h/j/k/l`, `M-arrows`", "Focus the pane in that direction"},
	{"`M-H` / `M-L`", "Previous / next window"},
	{"`M-q`", "Start a key sequence from the table below"},
	{"Click", "Focus a pane"},
	{"Mouse in a program that asks for it (vim `mouse=a`, htop)", "Goes to the program"},
	{"Wheel elsewhere, Shift+mouse, or a pane scrolled back", "Local scrollback; trex keeps the mouse"},
	{"Left-button drag that trex keeps", "Select text; the release copies it"},
}
