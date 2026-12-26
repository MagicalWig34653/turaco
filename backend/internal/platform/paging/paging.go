// Package paging holds the limit rules of cursor-paginated lists. It is free of
// HTTP imports so application layers can use it.
package paging

// Page size defaults shared by list operations. Lists with other bounds declare
// their own constants next to their query.
const (
	DefaultLimit = 50
	MaxLimit     = 200
)

// Page is one cursor page request. Each module documents its sort order and
// cursor format next to its alias of this type.
type Page struct {
	Limit  int
	Cursor string
}

// Normalize replaces a missing or negative limit with DefaultLimit and caps it
// at MaxLimit.
func (p Page) Normalize() Page {
	if p.Limit <= 0 {
		p.Limit = DefaultLimit
	}
	if p.Limit > MaxLimit {
		p.Limit = MaxLimit
	}
	return p
}
