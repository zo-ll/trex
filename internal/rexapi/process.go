package rexapi

// Process describes a process in a terminal. Script is the script that an
// interpreter runs, Argv0 is the process's first argument, and Cwd is its
// folder. Each can be empty.
type Process struct {
	Name   string `json:"name"`
	Argv0  string `json:"argv0"`
	Script string `json:"script"`
	Cwd    string `json:"cwd"`
}

// ProcessChanged is the payload of a process_changed block event, and the part
// of the result of the process method that trex needs. Foreground is nil if
// the server could not find the process.
type ProcessChanged struct {
	Foreground *Process `json:"foreground"`
}
