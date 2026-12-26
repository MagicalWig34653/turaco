package application

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"time"

	"github.com/MagicalWig34653/turaco/backend/internal/platform/uuidcheck"
)

// ListCursor is the keyset position of the shared task order (due date with none last, priority rank, id): the sort
// key of the last returned task. My Work (public) encodes it per item.
type ListCursor struct {
	Due  string `json:"d"`
	Rank int    `json:"p"`
	ID   string `json:"i"`
}

// PriorityRank is the position of a priority in the shared order (urgent first).
func PriorityRank(priority string) int {
	switch priority {
	case PriorityUrgent:
		return 0
	case PriorityHigh:
		return 1
	case PriorityNormal:
		return 2
	}
	return 3
}

// EncodeCursor returns the list cursor that continues after the task.
func EncodeCursor(t Task) string {
	c := ListCursor{Due: "infinity", ID: t.ID, Rank: PriorityRank(t.Priority)}
	if t.DueAt != nil {
		c.Due = t.DueAt.UTC().Format(time.RFC3339Nano)
	}
	raw, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(raw)
}

// decodeCursor reads a cursor of EncodeCursor; anything else is ErrInvalidCursor.
func decodeCursor(s string) (ListCursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return ListCursor{}, ErrInvalidCursor
	}
	var c ListCursor
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil || c.Rank < 0 || c.Rank > 3 || !uuidcheck.Valid(c.ID) {
		return ListCursor{}, ErrInvalidCursor
	}
	if c.Due != "infinity" {
		if _, err := time.Parse(time.RFC3339Nano, c.Due); err != nil {
			return ListCursor{}, ErrInvalidCursor
		}
	}
	return c, nil
}
