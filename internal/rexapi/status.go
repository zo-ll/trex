package rexapi

import "time"

// StatusRecord is one program status record of a terminal. Programs report
// a status with OSC 7501, such as state=working or state=blocked; a
// report with an id makes a child record, as id=build/test.
type StatusRecord struct {
	ID        string    `json:"id"`
	State     string    `json:"state"`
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
