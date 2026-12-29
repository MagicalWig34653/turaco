package wiring_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	orgpublic "github.com/MagicalWig34653/turaco/backend/internal/modules/organization/public"
	orgrepository "github.com/MagicalWig34653/turaco/backend/internal/modules/organization/repository"
	servicedeskapp "github.com/MagicalWig34653/turaco/backend/internal/modules/servicedesk/application"
	servicedesktransport "github.com/MagicalWig34653/turaco/backend/internal/modules/servicedesk/transport"
	tasksapp "github.com/MagicalWig34653/turaco/backend/internal/modules/tasks/application"
	tasksrepository "github.com/MagicalWig34653/turaco/backend/internal/modules/tasks/repository"
	taskstransport "github.com/MagicalWig34653/turaco/backend/internal/modules/tasks/transport"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/audit"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/authorization"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/database/dbtest"
	"github.com/MagicalWig34653/turaco/backend/internal/wiring"
)

// The plain ticket list, task list and My Work answer the same way for every role and Location. The golden file was
// recorded from the separate list SQL before the lists moved to the query engine (ADR-0033); -update-list-golden
// records it again after an intended behaviour change.
var updateListGolden = flag.Bool("update-list-golden", false, "record testdata/list_compat.golden")

const listGolden = "testdata/list_compat.golden"

type listAuth struct{ p authorization.Principal }

func (a listAuth) Authenticate(*http.Request) (authorization.Principal, bool, error) {
	return a.p, true, nil
}

type listCaller struct {
	name string
	p    authorization.Principal
	// narrow callers see only fixture rows, so they also walk small pages.
	narrow bool
}

// listRun drives the real HTTP list routes and writes one golden line per request.
type listRun struct {
	t     *testing.T
	out   strings.Builder
	label map[string]string // fixture id -> label
	muxes map[string]*http.ServeMux
	build func(authorization.Principal) *http.ServeMux
}

func (r *listRun) mux(c listCaller) *http.ServeMux {
	key := fmt.Sprint(c.p.UserID, c.p.Permissions, c.p.ScopedPermissions())
	if r.muxes[key] == nil {
		r.muxes[key] = r.build(c.p)
	}
	return r.muxes[key]
}

type listPage struct {
	status int
	Items  []map[string]any `json:"items"`
	Next   string           `json:"nextCursor"`
	Error  struct {
		Code string `json:"code"`
	} `json:"error"`
	keys []string
}

func (r *listRun) get(c listCaller, path string) listPage {
	r.t.Helper()
	rec := httptest.NewRecorder()
	r.mux(c).ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
	page := listPage{status: rec.Code}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		r.t.Fatalf("%s %s: %v: %s", c.name, path, err, rec.Body.String())
	}
	var raw map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &raw)
	for k := range raw {
		page.keys = append(page.keys, k)
	}
	sort.Strings(page.keys)
	return page
}

// walk follows nextCursor, checks each cursor against the cursor format of the endpoint and returns the visible
// fixture rows in order with the JSON keys of the envelope and of the items.
func (r *listRun) walk(c listCaller, path string, query url.Values, limit int, cursorOf func(map[string]any) string) string {
	r.t.Helper()
	var rows []string
	keys := map[string]bool{}
	q := url.Values{}
	for k, v := range query {
		q[k] = v
	}
	q.Set("limit", fmt.Sprint(limit))
	for range 2000 {
		page := r.get(c, path+"?"+q.Encode())
		if page.status != http.StatusOK {
			return fmt.Sprintf("%d %s", page.status, page.Error.Code)
		}
		for _, k := range page.keys {
			if k != "items" && k != "nextCursor" {
				r.t.Errorf("%s %s?%s: unexpected envelope key %q", c.name, path, q.Encode(), k)
			}
		}
		if len(page.Items) > limit {
			r.t.Fatalf("%s %s: %d items exceed the limit %d", c.name, path, len(page.Items), limit)
		}
		for _, it := range page.Items {
			if l := r.label[it["id"].(string)]; l != "" {
				rows = append(rows, l)
				for k := range it {
					keys[k] = true
				}
			}
		}
		if page.Next == "" {
			names := make([]string, 0, len(keys))
			for k := range keys {
				names = append(names, k)
			}
			sort.Strings(names)
			return fmt.Sprintf("%v keys=%s", rows, strings.Join(names, ","))
		}
		if len(page.Items) != limit {
			r.t.Fatalf("%s %s: short page with a next cursor", c.name, path)
		}
		if want := cursorOf(page.Items[len(page.Items)-1]); page.Next != want {
			r.t.Fatalf("%s %s?%s: cursor = %q, want %q", c.name, path, q.Encode(), page.Next, want)
		}
		q.Set("cursor", page.Next)
	}
	r.t.Fatalf("%s %s: paging does not end", c.name, path)
	return ""
}

func (r *listRun) record(endpoint string, callers []listCaller, queries []string, cursorOf func(map[string]any) string) {
	r.t.Helper()
	for _, c := range callers {
		for _, raw := range queries {
			// Labels stand for ids so that the golden file is stable.
			q, err := url.ParseQuery(raw)
			if err != nil {
				r.t.Fatal(err)
			}
			for _, vs := range q {
				for i, v := range vs {
					for id, l := range r.label {
						if v == "$"+l {
							vs[i] = id
						}
					}
				}
			}
			got := r.walk(c, endpoint, q, 200, cursorOf)
			fmt.Fprintf(&r.out, "%s %s [%s] => %s\n", endpoint, c.name, raw, got)
			if c.narrow && !q.Has("cursor") {
				if paged := r.walk(c, endpoint, q, 2, cursorOf); strings.Split(paged, " keys=")[0] != strings.Split(got, " keys=")[0] {
					r.t.Errorf("%s %s [%s]: pages of 2 = %s, one page = %s", endpoint, c.name, raw, paged, got)
				}
			}
		}
	}
}

func ticketCursor(item map[string]any) string { return item["id"].(string) }

// taskCursor rebuilds the cursor after item. The list answers due dates to the second while the cursor keeps the
// stored microseconds, so the fixtures' fraction of a second is added back.
func taskCursor(item map[string]any) string {
	rank := map[string]int{"urgent": 0, "high": 1, "normal": 2, "low": 3}[item["priority"].(string)]
	due := "infinity"
	if s, ok := item["dueAt"].(string); ok {
		at, err := time.Parse(time.RFC3339, s)
		if err != nil {
			return "unparsable due date " + s
		}
		due = at.UTC().Add(dueFraction).Format(time.RFC3339Nano)
	}
	raw, _ := json.Marshal(tasksapp.ListCursor{Due: due, Rank: rank, ID: item["id"].(string)})
	return base64.RawURLEncoding.EncodeToString(raw)
}

const dueFraction = 123456 * time.Microsecond

func TestPlainListsStayTheSame(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	org := orgrepository.New(pool)
	pfx := "LST" + hex8()
	loc := &locFixture{pool: pool, org: org, pfx: pfx}
	locations := loc.Locations(t)
	atA, atB := loc.Expand(t, []string{locations.SiteA}), loc.Expand(t, []string{locations.SiteB})

	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	scan := func(sql string, args ...any) string {
		t.Helper()
		var v string
		if err := pool.QueryRow(ctx, sql, args...).Scan(&v); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return v
	}
	var users []string
	user := func(name string) string {
		id := scan(`INSERT INTO organization.users(display_name, primary_email) VALUES ($1, $2) RETURNING id::text`,
			pfx+" "+name, pfx+name+"@example.test")
		users = append(users, id)
		return id
	}
	alice, bob, desk, qviewer, gview, gmanage := user("alice"), user("bob"), user("desk"), user("qviewer"), user("gview"), user("gmanage")
	viewA, manageB, mixed, nobody, bulk := user("viewa"), user("manageb"), user("mixed"), user("nobody"), user("bulk")
	team := scan(`INSERT INTO organization.teams(name) VALUES ($1) RETURNING id::text`, pfx+" team")
	exec(`INSERT INTO organization.team_memberships(team_id, user_id) VALUES ($1::uuid, $2::uuid), ($1::uuid, $3::uuid)`, team, desk, viewA)

	principal := func(id string, global []string, scopes map[string][]string) authorization.Principal {
		p := authorization.Principal{UserID: id, Permissions: map[string]struct{}{}}
		for _, g := range global {
			p.Permissions[g] = struct{}{}
		}
		s := map[string]authorization.LocationScope{}
		for perm, ids := range scopes {
			ids = slices.Clone(ids)
			sort.Strings(ids)
			s[perm] = authorization.LocationScope{Locations: ids}
		}
		return p.WithScopes(s)
	}

	// With SLA on, the query engine loads an SLA summary; the plain list must not start to answer it.
	exec(`INSERT INTO platform.module_switches(module_key, enabled, reason_code) VALUES ('sla', true, 'evaluation')
		ON CONFLICT (module_key) DO UPDATE SET enabled = true`)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM platform.module_switches WHERE module_key = 'sla'`)
	})
	desks := wiring.ServiceDesk(pool)
	tasks := tasksapp.NewService(tasksrepository.New(pool), orgpublic.NewWorkDirectory(org), nil).WithQueryEngine(wiring.QueryEngine(pool))
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	run := &listRun{t: t, label: map[string]string{desk: "desk", alice: "alice", team: "team"}, muxes: map[string]*http.ServeMux{},
		build: func(p authorization.Principal) *http.ServeMux {
			mux := http.NewServeMux()
			servicedesktransport.Register(mux, desks, listAuth{p}, logger)
			taskstransport.Register(mux, tasks, listAuth{p}, logger)
			return mux
		}}

	// ---- tickets ----
	staff := servicedeskapp.Principal{UserID: desk, View: true, Manage: true, QueuesManage: true}
	sdCaller := func(id string) servicedeskapp.Caller {
		return servicedeskapp.Caller{Actor: audit.UserActor(id), CorrelationID: "corr-" + pfx}
	}
	letters := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return 'G' + r - '0'
		}
		return r - 'a' + 'A'
	}, pfx[3:])
	q, err := desks.CreateQueue(ctx, sdCaller(desk), staff, servicedeskapp.QueueInput{Key: "q" + strings.ToLower(letters[:8]),
		Prefix: letters[:8], Name: pfx + " desk", Visibility: "internal", RoutingMode: servicedeskapp.RoutingBoth, NumberPadding: 4})
	if err != nil {
		t.Fatalf("create queue: %v", err)
	}
	if _, err := desks.ReplaceGrants(ctx, sdCaller(desk), staff, q.ID, &q.Version,
		[]servicedeskapp.GrantInput{{SubjectType: "user", SubjectID: qviewer, Level: "view"}}); err != nil {
		t.Fatalf("grant: %v", err)
	}
	ticket := func(label, reporter string, affected, queue *string, location string) string {
		t.Helper()
		p := servicedeskapp.Principal{UserID: reporter}
		if affected != nil || queue != nil {
			p = staff
			p.UserID = reporter
		}
		tk, err := desks.Create(ctx, sdCaller(reporter), p, servicedeskapp.CreateInput{Title: pfx + " " + label, AffectedUserID: affected, QueueID: queue})
		if err != nil {
			t.Fatalf("create ticket %s: %v", label, err)
		}
		if location != "" {
			exec(`UPDATE servicedesk.tickets SET affected_location_id = $2::uuid WHERE id = $1::uuid`, tk.ID, location)
		} else {
			exec(`UPDATE servicedesk.tickets SET affected_location_id = NULL WHERE id = $1::uuid`, tk.ID)
		}
		run.label[tk.ID] = label
		return tk.ID
	}
	ticket("T1", desk, &alice, nil, locations.SiteA)
	ticket("T2", bob, nil, nil, locations.SiteB)
	ticket("T3", desk, &alice, &q.ID, locations.AreaA1)
	ticket("T4", bob, nil, &q.ID, "")
	t5 := ticket("T5", desk, &bob, &q.ID, locations.AreaB1)
	t6 := ticket("T6", desk, &alice, nil, locations.AreaA2Inactive)
	exec(`UPDATE servicedesk.tickets SET status = 'closed', closed_at = now(), resolved_at = now(), resolution = 'done',
		assignee_user_id = $2::uuid, queue_team_id = $3::uuid WHERE id = $1::uuid`, t5, desk, team)
	exec(`UPDATE servicedesk.tickets SET status = 'open', assignee_user_id = $2::uuid, queue_team_id = $3::uuid WHERE id = $1::uuid`, t6, desk, team)

	// ---- tasks ----
	past := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC).Add(dueFraction)
	future := time.Date(2090, 1, 1, 0, 0, 0, 0, time.UTC).Add(dueFraction)
	admin := tasksapp.Principal{UserID: desk, ViewAll: true, Manage: true, Work: true}
	task := func(label, priority string, due *time.Time, assignee, assignedTeam *string, location string) string {
		t.Helper()
		in := tasksapp.CreateInput{Title: pfx + " " + label, Priority: priority, DueAt: due, AssignedUserID: assignee, AssignedTeamID: assignedTeam}
		if location != "" {
			in.LocationID = &location
		}
		v, err := tasks.Create(ctx, tasksapp.Caller{Actor: audit.UserActor(desk), CorrelationID: "corr-" + pfx}, admin, in)
		if err != nil {
			t.Fatalf("create task %s: %v", label, err)
		}
		run.label[v.ID] = label
		return v.ID
	}
	task("K1", "high", &past, &alice, nil, locations.SiteA)
	task("K2", "normal", &future, nil, &team, locations.SiteB)
	task("K3", "urgent", nil, &bob, nil, locations.AreaA1)
	task("K4", "urgent", &future, nil, nil, "")
	k5 := task("K5", "low", &past, &alice, nil, "")
	task("K6", "normal", nil, &alice, nil, locations.AreaB1)
	task("K7", "normal", &past, &viewA, nil, locations.SiteB)
	exec(`UPDATE platform.tasks SET status = 'completed', completed_at = now(), completed_by_user_id = $2::uuid WHERE id = $1::uuid`, k5, alice)

	// One caller with more rows than the engine's own page maximum: the plain lists allow pages of up to 200.
	for i := range 105 {
		ticket(fmt.Sprintf("B%03d", i), bulk, nil, nil, "")
		task(fmt.Sprintf("C%03d", i), "normal", nil, &bulk, nil, "")
	}

	t.Cleanup(func() {
		c := context.Background()
		for _, sql := range []string{
			`DELETE FROM platform.audit_events WHERE correlation_id = 'corr-' || $1`,
			`DELETE FROM platform.outbox_events WHERE correlation_id = 'corr-' || $1`,
			`DELETE FROM platform.tasks WHERE title LIKE $1 || '%'`,
			`DELETE FROM servicedesk.reference_registry WHERE ticket_id IN (SELECT id FROM servicedesk.tickets WHERE title LIKE $1 || '%')`,
			`DELETE FROM servicedesk.tickets WHERE title LIKE $1 || '%'`,
			`DELETE FROM organization.team_memberships WHERE team_id IN (SELECT id FROM organization.teams WHERE name LIKE $1 || '%')`,
			`DELETE FROM organization.teams WHERE name LIKE $1 || '%'`,
			`DELETE FROM organization.users WHERE display_name LIKE $1 || '%'`,
		} {
			if _, err := pool.Exec(c, sql, pfx); err != nil {
				t.Logf("cleanup %s: %v", sql, err)
			}
		}
		for range 5 {
			_, _ = pool.Exec(c, `DELETE FROM organization.locations WHERE name LIKE $1 || '%' AND id NOT IN (SELECT parent_location_id FROM organization.locations WHERE parent_location_id IS NOT NULL)`, pfx)
		}
	})

	ticketCallers := []listCaller{
		{"employee-alice", principal(alice, nil, nil), true},
		{"employee-bob", principal(bob, nil, nil), true},
		{"requester-without-tickets", principal(nobody, nil, nil), true},
		{"queue-viewer", principal(qviewer, nil, nil), true},
		{"global-view", principal(gview, []string{"tickets.view"}, nil), false},
		{"global-manage", principal(gmanage, []string{"tickets.manage"}, nil), false},
		{"view-at-A", principal(viewA, nil, map[string][]string{"tickets.view": atA}), true},
		{"manage-at-B", principal(manageB, nil, map[string][]string{"tickets.manage": atB}), true},
		{"view-at-A-manage-at-B", principal(mixed, nil, map[string][]string{"tickets.view": atA, "tickets.manage": atB}), true},
	}
	run.record("/api/v1/tickets", ticketCallers, []string{
		"", "scope=all", "scope=all&status=new", "scope=all&status=closed", "status=open", "scope=all&open=true",
		"scope=all&assigneeId=$desk", "assigneeId=$desk", "scope=all&queueId=$team", "scope=all&queueId=$team&open=true",
		"scope=all&assigneeId=nonsense", "scope=all&queueId=nonsense", "scope=all&status=bogus", "scope=all&cursor=nonsense",
		"scope=all&cursor=$T4",
	}, ticketCursor)

	taskCallers := []listCaller{
		{"no-task-permission", principal(nobody, nil, nil), true},
		{"worker", principal(alice, []string{"tasks.work"}, nil), true},
		{"team-worker", principal(desk, []string{"tasks.work"}, nil), true},
		{"global-view", principal(gview, []string{"tasks.view"}, nil), false},
		{"global-manage", principal(gmanage, []string{"tasks.manage"}, nil), false},
		{"worker-with-global-view", principal(alice, []string{"tasks.view", "tasks.work"}, nil), false},
		{"view-at-A-without-work", principal(viewA, nil, map[string][]string{"tasks.view": atA}), true},
		{"view-at-A-with-work", principal(viewA, []string{"tasks.work"}, map[string][]string{"tasks.view": atA}), true},
		{"manage-at-B", principal(manageB, nil, map[string][]string{"tasks.manage": atB}), true},
	}
	run.record("/api/v1/tasks", taskCallers, []string{
		"", "mine=true", "status=open", "status=open,completed&status=open", "priority=urgent", "assignedUserId=$alice",
		"assignedTeamId=$team", "assignedUserId=nonsense", "assignedTeamId=nonsense", "overdue=true", "mine=true&overdue=true",
		"q=" + strings.ToLower(pfx) + "+k", "q=" + pfx + "%25", "status=bogus", "priority=bogus", "cursor=nonsense",
	}, taskCursor)
	run.record("/api/v1/my-work", taskCallers, []string{"", "cursor=nonsense"}, taskCursor)

	// Pages above the engine's 100 rows, and many requests in a row: the plain lists have no rate limit.
	more := []listCaller{{"bulk-requester", principal(bulk, []string{"tasks.work"}, nil), true}}
	for _, path := range []string{"/api/v1/tickets", "/api/v1/tasks", "/api/v1/my-work"} {
		page := run.get(more[0], path+"?limit=150")
		fmt.Fprintf(&run.out, "%s bulk limit=150 => %d items=%d next=%t\n", path, page.status, len(page.Items), page.Next != "")
		for range 40 {
			if p := run.get(more[0], path+"?limit=1"); p.status != http.StatusOK {
				t.Fatalf("%s: repeated request = %d %s", path, p.status, p.Error.Code)
			}
		}
	}
	// Staff read the plain ticket list through the same path as requesters, so it is not throttled for them either.
	readers := []listCaller{
		{"bulk-view", principal(bulk, []string{"tickets.view"}, nil), false},
		{"bulk-view-at-A", principal(bulk, nil, map[string][]string{"tickets.view": atA}), false},
		{"bulk-manage", principal(bulk, []string{"tickets.manage"}, nil), false},
	}
	for _, c := range readers {
		for _, path := range []string{"/api/v1/tickets?limit=1", "/api/v1/tickets?scope=all&limit=1"} {
			for i := range 40 {
				if p := run.get(c, path); p.status != http.StatusOK {
					t.Fatalf("%s %s: repeated request %d = %d %s", c.name, path, i+1, p.status, p.Error.Code)
				}
			}
		}
	}

	got := strings.ReplaceAll(strings.ReplaceAll(run.out.String(), strings.ToLower(pfx), "pfx"), pfx, "PFX")
	if *updateListGolden {
		if err := os.WriteFile(listGolden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(listGolden)
	if err != nil {
		t.Fatal(err)
	}
	wantLines, gotLines := strings.Split(string(want), "\n"), strings.Split(got, "\n")
	for i := range max(len(wantLines), len(gotLines)) {
		var w, g string
		if i < len(wantLines) {
			w = wantLines[i]
		}
		if i < len(gotLines) {
			g = gotLines[i]
		}
		if w != g {
			t.Errorf("line %d\n  old: %s\n  new: %s", i+1, w, g)
		}
	}
}
