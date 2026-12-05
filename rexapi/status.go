package rexapi

// StatusRecord is one program status record of a terminal. Programs report
// a status with OSC 7501, such as state=working or state=blocked; a
// report with an id makes a child record, as id=build/test.
type StatusRecord struct {
	ID    string `json:"id"`
	State string `json:"state"`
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

// Title is the payload of a title_changed block event and the result of
// the terminal's title method.
type Title struct {
	Title string `json:"title"`
}
