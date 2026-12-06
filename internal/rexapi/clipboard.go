package rexapi

import (
	"context"
	"encoding/json"
)

// TerminalCreator names the terminal block creator in block events.
const TerminalCreator = "com.superlogical.terminal"

// Clipboard is the payload of a terminal's clipboard_written block event:
// a program in the terminal copied text (OSC 52). Text is left out when the
// copy is large; read it with ReadClipboard.
type Clipboard struct {
	ID    int64   `json:"id"`
	Bytes int     `json:"bytes"`
	Text  *string `json:"text"`
}

// BlockEvent is the payload of a block_event event.
type BlockEvent struct {
	BlockID string          `json:"block_id"`
	Creator string          `json:"creator_name"`
	Name    string          `json:"name"`
	Payload json.RawMessage `json:"payload"`
}

// ReadClipboard reads the whole text of copy id from a terminal block, in
// parts. The server keeps a copy for about a minute.
func (c *Control) ReadClipboard(ctx context.Context, sid, blockID string, id int64) (string, error) {
	var text []byte
	for {
		var r struct {
			ID   int64  `json:"id"`
			Data string `json:"data"`
			EOF  bool   `json:"eof"`
		}
		err := c.Call(ctx, TerminalCreator+".clipboard_read", map[string]any{
			"session_id": sid, "block_id": blockID,
			"args": map[string]any{"id": id, "offset": len(text), "max_bytes": 960 << 10},
		}, &r)
		if err != nil {
			return "", err
		}
		text = append(text, r.Data...)
		if r.EOF {
			return string(text), nil
		}
		id = r.ID
	}
}
