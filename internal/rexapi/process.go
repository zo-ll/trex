package rexapi

// Process describes a process in a terminal. Script is the script that an
// interpreter runs, and Argv0 is the process's first argument; either can
// be empty.
type Process struct {
	Name   string `json:"name"`
	Argv0  string `json:"argv0"`
	Script string `json:"script"`
}
