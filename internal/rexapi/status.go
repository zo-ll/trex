package rexapi

import "time"

// StatusRecord is one program status record of a terminal. Programs report
// a status with OSC 7501, such as state=working or state=blocked; a
// report with an id makes a child record, as id=build/test.
type StatusRecord struct {
	ID    string `json:"id"`
	State string `json:"state"`
	Title string `json:"title"`
	Msg   string `json:"msg"`
	// App is the name that the program gave itself or a record above this one,
	// such as claude-code, or "".
	App string `json:"effective_app"`
	// Kind is what a blocked program waits for: permission, question or auth,
	// or "" if it did not say. Another value counts as "".
	Kind string `json:"kind"`
	// Progress is the percentage of the work that is done, or nil. Only
	// working and blocked programs can have it.
	Progress  *int      `json:"progress"`
	UpdatedAt time.Time `json:"updated_at"`
	// Owner is the process that reported it.
	Owner struct {
		PID int `json:"pid"`
	} `json:"owner"`
}

// StatusChanged is the payload of a program_status_changed block event.
// ID is empty for the root record.
type StatusChanged struct {
	ID     string       `json:"id"`
	Record StatusRecord `json:"record"`
}

// StatusRemoved is the payload of a program_status_removed block event. Reason
// is "clear" if the program removed its status itself.
type StatusRemoved struct {
	IDs    []string `json:"ids"`
	Reason string   `json:"reason"`
}

// Notification is the payload of a desktop_notification block event. A program
// asks for one with OSC 9, which has no title, or OSC 777.
type Notification struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}
