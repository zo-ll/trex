package rexapi

// Binding is a key binding of a client.keymap layer or result. Keys holds
// one element per key of a sequence, in the server's spelling, such as
// ["alt+q", "p", "3"].
type Binding struct {
	Keys   []string       `json:"keys"`
	Action string         `json:"action"`
	Args   map[string]any `json:"args,omitempty"`
	Mode   string         `json:"mode,omitempty"`
}
