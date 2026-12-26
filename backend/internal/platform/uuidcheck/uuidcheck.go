// Package uuidcheck checks UUID strings. It is free of HTTP and database
// imports so application, repository and transport layers share one rule.
package uuidcheck

// Valid reports whether s is a hyphenated 8-4-4-4-12 UUID in either letter
// case. Version and variant bits are not checked.
func Valid(s string) bool { return check(s, true) }

// ValidLower is the stricter rule for canonical values: upper-case hex digits
// are rejected.
func ValidLower(s string) bool { return check(s, false) }

// Filter returns the entries of in that pass Valid, in order. The result
// is never nil.
func Filter(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		if Valid(s) {
			out = append(out, s)
		}
	}
	return out
}

func check(s string, upper bool) bool {
	if len(s) != 36 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		switch {
		case i == 8 || i == 13 || i == 18 || i == 23:
			if c != '-' {
				return false
			}
		case !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || upper && c >= 'A' && c <= 'F'):
			return false
		}
	}
	return true
}
