package database

import "testing"

func TestEscapeLike(t *testing.T) {
	for in, want := range map[string]string{
		"":        "",
		"printer": "printer",
		"100%":    `100\%`,
		"a_b":     `a\_b`,
		`a\b`:     `a\\b`,
		`\%_`:     `\\\%\_`,
		"Ä%ß":     `Ä\%ß`,
	} {
		if got := EscapeLike(in); got != want {
			t.Errorf("EscapeLike(%q) = %q, want %q", in, got, want)
		}
	}
}
