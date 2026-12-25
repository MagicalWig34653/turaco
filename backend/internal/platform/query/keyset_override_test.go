package query

import (
	"strings"
	"testing"
)

// A plain list endpoint keeps its own order, cursor and page size while the engine builds the statement.
func TestPrepareWithModuleKeyset(t *testing.T) {
	cat := MustCatalog(Resource{Key: "things", Module: "m", Schema: "m", Table: "things", Alias: "t", IDColumn: "id",
		DefaultSort: []SortSpec{{Field: "created_at", Dir: "desc"}},
		Fields: []Field{{Key: "created_at", Type: TypeDateTime, Column: Col("t", "created_at"),
			Operators: []Op{OpBefore}, Filterable: true, Sortable: true, SortIndexed: true}}})
	e := NewEphemeralEngine()
	subj := Subject{UserID: "00000000-0000-7000-8000-000000000001"}
	ks := &Keyset{Keys: []Key{{Expr: "t.rank", Cast: "integer"}, {Expr: "t.id", Cast: "uuid"}},
		After: []string{"2", "00000000-0000-7000-8000-000000000002"}, Limit: 150}
	plan, err := e.Prepare(cat, subj, Request{}, "all", Options{Keyset: ks, RateLimited: true})
	if err != nil {
		t.Fatal(err)
	}
	sql, args := plan.Statement(Select{Columns: "t.id"})
	if !strings.Contains(sql, "ORDER BY t.rank ASC, t.id ASC LIMIT") {
		t.Errorf("order: %s", sql)
	}
	if !strings.Contains(sql, "t.rank > $1::text::integer") || !strings.Contains(sql, "t.id > $3::text::uuid") {
		t.Errorf("continuation: %s", sql)
	}
	if plan.Limit() != 150 || args[len(args)-1] != 151 {
		t.Errorf("limit %d, args %v", plan.Limit(), args)
	}
	for name, req := range map[string]Request{"sort": {Sort: []SortSpec{{Field: "created_at", Dir: "asc"}}}, "cursor": {Cursor: "x.y"}, "limit": {Limit: 5}} {
		if _, err := e.Prepare(cat, subj, req, "all", Options{Keyset: ks, RateLimited: true}); err == nil {
			t.Errorf("a keyset must not be combined with a request %s", name)
		}
	}
	if _, err := e.Prepare(cat, subj, Request{}, "all", Options{Keyset: &Keyset{Keys: ks.Keys, After: []string{"2"}, Limit: 5}, RateLimited: true}); err == nil {
		t.Error("the continuation needs one value per key")
	}
}
