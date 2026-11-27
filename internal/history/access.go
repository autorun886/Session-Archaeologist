package history

import "encoding/json"

type ToolResult struct {
	Content  json.RawMessage `json:"content,omitempty"`
	Output   json.RawMessage `json:"output,omitempty"`
	Error    json.RawMessage `json:"error,omitempty"`
	Metadata json.RawMessage `json:"metadata,omitempty"`
	Text     string          `json:"text"`
}

// Access is the common read interface for original SQLite and JSONL histories.
type Access interface {
	Catalogue() ([]Session, error)
	Selected(command, messageID, callID string) ([]Session, error)
	HydrateEntries([]Entry, []Call, bool) error
	HydrateCall(*Call, bool) error
	ForEachMessage(string, string, string, func(Message) error) error
	ForEachCall([]Call, bool, func(Call) error) error
	Close()
	Metrics() ReadStats
}

func (r *Reader) Metrics() ReadStats { return r.Stats }
