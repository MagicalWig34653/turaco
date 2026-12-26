package paging

import "testing"

func TestNormalize(t *testing.T) {
	for _, c := range []struct{ in, want int }{
		{-1, 50}, {0, 50}, {1, 1}, {50, 50}, {199, 199}, {200, 200}, {201, 200}, {100000, 200},
	} {
		got := Page{Limit: c.in, Cursor: "c"}.Normalize()
		if got.Limit != c.want || got.Cursor != "c" {
			t.Errorf("Normalize(%d) = %+v, want limit %d and cursor kept", c.in, got, c.want)
		}
	}
}
