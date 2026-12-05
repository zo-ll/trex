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
	Actions []struct {
		Name string `json:"name"`
	} `json:"actions"`
	Config struct {
		Hash string `json:"hash"`
	} `json:"config"`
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
