package httpx

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MagicalWig34653/turaco/backend/internal/platform/paging"
)

func TestParsePage(t *testing.T) {
	for _, c := range []struct {
		query string
		want  paging.Page
		ok    bool
	}{
		{"", paging.Page{Limit: 50}, true},
		{"?limit=10&cursor=abc", paging.Page{Limit: 10, Cursor: "abc"}, true},
		{"?limit=1000", paging.Page{Limit: 200}, true},
		{"?limit=0", paging.Page{}, false},
		{"?limit=-1", paging.Page{}, false},
		{"?limit=x&cursor=abc", paging.Page{}, false},
	} {
		w := httptest.NewRecorder()
		got, ok := ParsePage(w, httptest.NewRequest(http.MethodGet, "/"+c.query, nil), "things.invalid_limit")
		if ok != c.ok || got != c.want {
			t.Errorf("ParsePage(%q) = %+v, %v; want %+v, %v", c.query, got, ok, c.want, c.ok)
		}
		if ok {
			continue
		}
		body := w.Body.String()
		if w.Code != http.StatusBadRequest || !strings.Contains(body, `"things.invalid_limit"`) || !strings.Contains(body, "The limit must be a positive integer.") {
			t.Errorf("ParsePage(%q) answered %d %s", c.query, w.Code, body)
		}
	}
}
