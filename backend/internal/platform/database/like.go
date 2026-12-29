package database

import "strings"

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// EscapeLike makes s match literally inside a LIKE or ILIKE pattern using the
// default backslash escape. Callers add their own wildcards around the result.
func EscapeLike(s string) string { return likeEscaper.Replace(s) }
