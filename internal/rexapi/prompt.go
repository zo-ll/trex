package rexapi

// PromptRequest is the payload of a client_prompt_requested event: an action of
// the config file asks the user a question with rex.ui. Answer it with
// client.reply and CallID.
type PromptRequest struct {
	CallID    string `json:"call_id"`
	Action    string `json:"action"`
	Prompt    Prompt `json:"prompt"`
	TimeoutMS int64  `json:"timeout_ms"`
}

// Prompt is a question: for a line of text (Kind input), or for a choice from
// Items (Kind pick). With Multiple, any number of items is the answer, and with
// AllowOther, typed text can be.
type Prompt struct {
	Kind       string       `json:"kind"`
	Title      string       `json:"title"`
	Value      string       `json:"value"`
	Multiple   bool         `json:"multiple"`
	AllowOther bool         `json:"allow_other"`
	Items      []PromptItem `json:"items"`
}

// PromptItem is a choice of a question. ID is the answer.
type PromptItem struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle"`
	Detail   string `json:"detail"`
	Selected bool   `json:"selected"` // chosen at the start, with Multiple
}
