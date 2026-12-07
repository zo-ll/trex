package rexapi

import "time"

// StatusRecord is one program status record of a terminal. Programs report
// a status with OSC 7501, such as state=working or state=blocked; a
// report with an id makes a child record, as id=build/test.
type StatusRecord struct {
	ID        string    `json:"id"`
	State     string    `json:"state"`
	Title     string    `json:"title"`
	Msg       string    `json:"msg"`
	UpdatedAt time.Time `json:"updated_at"`
}

// StatusChanged is the payload of a program_status_changed block event.
// ID is empty for the root record.
type StatusChanged struct {
	ID     string       `json:"id"`
	Record StatusRecord `json:"record"`
}

// StatusRemoved is the payload of a program_status_removed block event.
type StatusRemoved struct {
	IDs []string `json:"ids"`
}

// Notification is the payload of a desktop_notification block event. A program
// asks for one with OSC 9, which has no title, or OSC 777.
type Notification struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}
