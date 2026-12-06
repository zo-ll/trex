package rexapi

// PerformRequest is the payload of a client_perform_requested event:
// another client asks this one to perform one of the actions it declared,
// with client.perform. Answer it with client.reply and CallID.
type PerformRequest struct {
	CallID    string         `json:"call_id"`
	Action    string         `json:"action"`
	Args      map[string]any `json:"args"`
	SessionID string         `json:"session_id"`
	BlockID   string         `json:"block_id"`
	Requester struct {
		Principal struct {
			Kind string `json:"kind"`
			UID  *int   `json:"uid"`
		} `json:"principal"`
	} `json:"requester"`
}
