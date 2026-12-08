package rexapi

// Binding is a key binding of a client.keymap layer or result. Keys holds
// one element per key of a sequence, in the server's spelling, such as
// ["alt+q", "p", "3"].
type Binding struct {
	Keys   []string       `json:"keys"`
	Action string         `json:"action"`
	Args   map[string]any `json:"args,omitempty"`
	Mode   string         `json:"mode,omitempty"`
	Source string         `json:"source,omitempty"` // in a result: the layer or file:line
}

// Keymap is the result of client.keymap.
type Keymap struct {
	Bindings    []Binding    `json:"bindings"`
	Diagnostics []Diagnostic `json:"diagnostics"`
	// Actions lists the server's actions: those of the config file and
	// of the blocks. A client runs them with client.action.
	Actions []Action `json:"actions"`
	Modes   []Mode   `json:"modes"`
	Config  struct {
		Hash string `json:"hash"`
	} `json:"config"`
}

// Action is an action of the server. Some have no title.
type Action struct {
	Name  string `json:"name"`
	Title string `json:"title"`
}

// Mode is a key mode: bindings that work only while it is active. In an
// exclusive one, other keys do nothing. Blocked holds the keys that do nothing
// in one that is not exclusive, spelled like those of a Binding.
type Mode struct {
	Name      string     `json:"name"`
	Exclusive bool       `json:"exclusive"`
	Blocked   [][]string `json:"blocked"`
}

// Diagnostic is a problem in the keymap, such as an unknown key in the
// config file.
type Diagnostic struct {
	Source  string `json:"source"`
	Message string `json:"message"`
}

// QueuedAction is a client action that a config file action asked the
// client to perform, in the result of client.action.
type QueuedAction struct {
	Action string         `json:"action"`
	Args   map[string]any `json:"args"`
}
