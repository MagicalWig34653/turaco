package uuidcheck

import (
	"slices"
	"testing"
)

func TestValid(t *testing.T) {
	lower := "0191f0a2-7b3c-7def-8abc-0123456789af"
	upper := "0191F0A2-7B3C-7DEF-8ABC-0123456789AF"
	for _, c := range []struct {
		in           string
		any, lowerOK bool
	}{
		{lower, true, true},
		{upper, true, false},
		{"0191F0a2-7b3c-7def-8abc-0123456789af", true, false},
		{"00000000-0000-0000-0000-000000000000", true, true},
		{"", false, false},
		{lower[:35], false, false},
		{lower + "0", false, false},
		{lower + "\n", false, false},
		{" " + lower[1:], false, false},
		{"0191f0a27b3c7def8abc0123456789af", false, false},
		{"0191f0a2_7b3c-7def-8abc-0123456789af", false, false},
		{"0191f0a2-7b3c-7def-8abc-0123456789ag", false, false},
		{"0191f0a2-7b3c-7def-8abc-0123456789é", false, false},
		{"{0191f0a2-7b3c-7def-8abc-0123456789}", false, false},
	} {
		if got := Valid(c.in); got != c.any {
			t.Errorf("Valid(%q) = %v, want %v", c.in, got, c.any)
		}
		if got := ValidLower(c.in); got != c.lowerOK {
			t.Errorf("ValidLower(%q) = %v, want %v", c.in, got, c.lowerOK)
		}
	}
}

func TestFilter(t *testing.T) {
	a, b := "0191f0a2-7b3c-7def-8abc-0123456789af", "0191F0A2-7B3C-7DEF-8ABC-0123456789AF"
	if got := Filter([]string{a, "x", b}); !slices.Equal(got, []string{a, b}) {
		t.Errorf("Filter = %v", got)
	}
	if got := Filter(nil); got == nil || len(got) != 0 {
		t.Errorf("Filter(nil) = %#v, want empty non-nil", got)
	}
}
