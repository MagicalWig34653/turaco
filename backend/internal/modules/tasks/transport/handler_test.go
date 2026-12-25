package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MagicalWig34653/turaco/backend/internal/modules/tasks/application"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/authorization"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/httpx"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/query"
)

type fakeAuth struct {
	perms map[string]struct{}
	user  string
	ok    bool
}

func (f fakeAuth) Authenticate(*http.Request) (authorization.Principal, bool, error) {
	return authorization.Principal{UserID: f.user, Permissions: f.perms}, f.ok, nil
}

func with(perms ...string) fakeAuth {
	m := map[string]struct{}{}
	for _, p := range perms {
		m[p] = struct{}{}
	}
	return fakeAuth{perms: m, user: "00000000-0000-7000-8000-0000000000a1", ok: true}
}

// stubStore records what the service asks and returns one fixed task.
type stubStore struct {
	application.Store // the transactional methods are not used by these tests
	task              application.Task
	calls             int
	statement         string // the last list or query statement: visibility, then filter
	args              []any
}

func (s *stubStore) Insert(_ context.Context, _ application.Caller, n application.NewTask) (application.Task, error) {
	s.calls++
	t := s.task
	t.Title = n.Title
	return t, nil
}
func (s *stubStore) Get(context.Context, string) (application.Task, error) { return s.task, nil }
func (s *stubStore) Change(_ context.Context, _ application.Caller, _ string, decide func(application.Task) (application.Change, error)) (application.Task, error) {
	s.calls++
	ch, err := decide(s.task)
	if err != nil {
		return application.Task{}, err
	}
	if ch.NoChange {
		return s.task, nil
	}
	return ch.Next, nil
}
func (s *stubStore) QueryTasks(_ context.Context, plan *query.Plan, visibility query.Fragment) (query.Page[application.Task], error) {
	s.statement, s.args = plan.Statement(query.Select{Columns: "t.id", Visibility: visibility})
	return query.Page[application.Task]{Items: []application.Task{s.task}}, nil
}

type stubDir struct{}

func (stubDir) ActiveUsers(_ context.Context, ids []string) (map[string]bool, error) {
	m := map[string]bool{}
	for _, i := range ids {
		m[i] = true
	}
	return m, nil
}
func (stubDir) ActiveTeams(ctx context.Context, ids []string) (map[string]bool, error) {
	return stubDir{}.ActiveUsers(ctx, ids)
}
func (stubDir) UserNames(context.Context, []string) (map[string]string, error) {
	return map[string]string{}, nil
}
func (stubDir) TeamNames(context.Context, []string) (map[string]string, error) {
	return map[string]string{}, nil
}
func (stubDir) CurrentTeamIDs(context.Context, string) ([]string, error) { return nil, nil }
func (stubDir) CurrentMemberIDs(context.Context, string) ([]string, error) {
	return nil, nil
}

func serve(t *testing.T, store *stubStore, a authorization.Authenticator, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	Register(mux, application.NewService(store, stubDir{}, nil), a, slog.New(slog.NewTextHandler(io.Discard, nil)))
	rec := httptest.NewRecorder()
	rec.Header().Set("X-Request-ID", "req-1")
	var rd io.Reader
	if body != "" {
		rd = bytes.NewBufferString(body)
	}
	mux.ServeHTTP(rec, httptest.NewRequest(method, target, rd))
	return rec
}

func newStore() *stubStore {
	return &stubStore{task: application.Task{ID: "00000000-0000-7000-8000-000000000001", Title: "t", Status: "open", Priority: "normal", Version: 1}}
}

const taskPath = "/api/v1/tasks/00000000-0000-7000-8000-000000000001"

func TestRoutePermissions(t *testing.T) {
	routes := []struct {
		method, path, body string
		managerOnly        bool
	}{
		{"GET", "/api/v1/tasks", "", false},
		{"GET", "/api/v1/my-work", "", false},
		{"GET", taskPath, "", false},
		{"POST", "/api/v1/tasks", `{"title":"x"}`, true},
		{"PATCH", taskPath, `{"expectedVersion":1,"title":"x"}`, true},
		{"POST", taskPath + "/assign", `{"userId":"00000000-0000-7000-8000-0000000000b1"}`, true},
		{"POST", taskPath + "/unassign", `{}`, true},
		{"POST", taskPath + "/cancel", `{"reason":"r"}`, true},
		{"POST", taskPath + "/reopen", `{"reason":"r"}`, true},
		{"POST", taskPath + "/start", `{}`, false},
		{"POST", taskPath + "/block", `{"reason":"r"}`, false},
		{"POST", taskPath + "/unblock", `{}`, false},
		{"POST", taskPath + "/complete", `{}`, false},
	}
	for _, r := range routes {
		t.Run(r.method+" "+r.path, func(t *testing.T) {
			if rec := serve(t, newStore(), authorization.DenyAll{}, r.method, r.path, r.body); rec.Code != 401 {
				t.Errorf("unauthenticated = %d, want 401", rec.Code)
			}
			if rec := serve(t, newStore(), with("organization.view", "tickets.view"), r.method, r.path, r.body); rec.Code != 403 {
				t.Errorf("unrelated permissions = %d, want 403", rec.Code)
			}
			if r.managerOnly {
				store := newStore()
				for _, p := range []string{"tasks.view", "tasks.work"} {
					if rec := serve(t, store, with(p), r.method, r.path, r.body); rec.Code != 403 {
						t.Errorf("%s on a manager-only route = %d, want 403", p, rec.Code)
					}
				}
				if store.calls != 0 {
					t.Errorf("store called %d times without tasks.manage", store.calls)
				}
			}
			// The fixed task is open, so some transitions are rejected with 409;
			// what matters here is that tasks.manage passes the permission gate.
			if rec := serve(t, newStore(), with("tasks.manage"), r.method, r.path, r.body); rec.Code == 401 || rec.Code == 403 || rec.Code >= 500 {
				t.Errorf("tasks.manage = %d: %s", rec.Code, rec.Body)
			}
		})
	}
}

func TestWorkerSeesNothingElsesTask(t *testing.T) {
	// The task is assigned to somebody else: a worker gets 404, a viewer gets it.
	store := newStore()
	other := "00000000-0000-7000-8000-0000000000c1"
	store.task.AssignedUserID = &other
	if rec := serve(t, store, with("tasks.work"), "GET", taskPath, ""); rec.Code != 404 {
		t.Errorf("worker = %d, want 404", rec.Code)
	}
	if rec := serve(t, store, with("tasks.work"), "POST", taskPath+"/start", `{}`); rec.Code != 404 {
		t.Errorf("worker start = %d, want 404", rec.Code)
	}
	if rec := serve(t, store, with("tasks.view"), "GET", taskPath, ""); rec.Code != 200 {
		t.Errorf("viewer = %d, want 200", rec.Code)
	}
	if rec := serve(t, store, with("tasks.view"), "POST", taskPath+"/start", `{}`); rec.Code != 403 {
		t.Errorf("viewer start = %d, want 403", rec.Code)
	}
}

func TestWorkerCanStartOwnTask(t *testing.T) {
	store := newStore()
	me := "00000000-0000-7000-8000-0000000000a1"
	store.task.AssignedUserID = &me
	rec := serve(t, store, with("tasks.work"), "POST", taskPath+"/start", `{"expectedVersion":1}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"status":"in_progress"`) {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body)
	}
}

func TestErrorMapping(t *testing.T) {
	cases := []struct {
		name, method, path, body string
		mutate                   func(*stubStore)
		status                   int
		code                     string
	}{
		{"invalid transition", "POST", taskPath + "/complete", `{}`, func(s *stubStore) { s.task.Status = "cancelled" }, 409, "tasks.invalid_transition"},
		{"version conflict", "POST", taskPath + "/start", `{"expectedVersion":7}`, nil, 409, "tasks.version_conflict"},
		{"missing reason", "POST", taskPath + "/cancel", `{"reason":""}`, nil, 400, "tasks.invalid_request"},
		{"unknown field", "POST", taskPath + "/start", `{"status":"completed"}`, nil, 400, "tasks.invalid_request"},
		{"bad priority", "POST", "/api/v1/tasks", `{"title":"x","priority":"asap"}`, nil, 400, "tasks.invalid_request"},
		{"bad cursor", "GET", "/api/v1/tasks?cursor=%25%25", "", nil, 400, "tasks.invalid_cursor"},
		{"bad limit", "GET", "/api/v1/tasks?limit=0", "", nil, 400, "tasks.invalid_limit"},
		{"bad status filter", "GET", "/api/v1/tasks?status=done", "", nil, 400, "tasks.invalid_request"},
		{"bad overdue", "GET", "/api/v1/tasks?overdue=maybe", "", nil, 400, "tasks.invalid_request"},
		{"empty update", "PATCH", taskPath, `{}`, nil, 400, "tasks.invalid_request"},
		{"assign nobody", "POST", taskPath + "/assign", `{}`, nil, 400, "tasks.invalid_request"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			store := newStore()
			if c.mutate != nil {
				c.mutate(store)
			}
			rec := serve(t, store, with("tasks.manage"), c.method, c.path, c.body)
			if rec.Code != c.status || (c.code != "" && !strings.Contains(rec.Body.String(), c.code)) {
				t.Errorf("status=%d body=%s, want %d %s", rec.Code, rec.Body, c.status, c.code)
			}
		})
	}
}

func TestListPassesFiltersAndRestrictsWorkers(t *testing.T) {
	store := newStore()
	rec := serve(t, store, with("tasks.view"), "GET", "/api/v1/tasks?status=open,blocked&status=in_progress&status=open&priority=high&overdue=true&q=ab", "")
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	_, where, _ := strings.Cut(store.statement, " WHERE ")
	for _, column := range []string{"t.status", "t.priority", "t.due_at", "t.title ILIKE"} {
		if !strings.Contains(where, column) {
			t.Errorf("filter on %s missing: %s", column, where)
		}
	}
	args := fmt.Sprint(store.args)
	for _, value := range []string{"[blocked in_progress open]", "high", "ab%"} {
		if !strings.Contains(args, value) {
			t.Errorf("value %s missing: %s", value, args)
		}
	}
	if strings.Contains(where, "assigned_user_id") {
		t.Error("a viewer must not be restricted to its own tasks")
	}
	serve(t, store, with("tasks.work"), "GET", "/api/v1/tasks", "")
	if !strings.Contains(store.statement, "t.assigned_user_id = $1") {
		t.Errorf("a worker must always be restricted to its own tasks: %s", store.statement)
	}
	serve(t, store, with("tasks.view", "tasks.work"), "GET", "/api/v1/tasks?mine=true", "")
	if !strings.Contains(store.statement, "t.assigned_user_id = $1") {
		t.Errorf("mine=true must restrict a viewer to its own tasks: %s", store.statement)
	}
}

func TestResponsesAreNotCached(t *testing.T) {
	rec := serve(t, newStore(), with("tasks.view"), "GET", "/api/v1/tasks", "")
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
}

func TestDueAtNullClearsAndAbsentKeeps(t *testing.T) {
	var b updateBody
	if err := decodeBodyForTest(`{"title":"x"}`, &b); err != nil || b.DueAt.Set {
		t.Errorf("absent dueAt: %+v %v", b.DueAt, err)
	}
	b = updateBody{}
	if err := decodeBodyForTest(`{"dueAt":null}`, &b); err != nil || !b.DueAt.Set || b.DueAt.Value != nil {
		t.Errorf("null dueAt: %+v %v", b.DueAt, err)
	}
	b = updateBody{}
	if err := decodeBodyForTest(`{"dueAt":"2026-11-01T09:00:00+01:00"}`, &b); err != nil || b.DueAt.Value == nil {
		t.Errorf("dueAt: %+v %v", b.DueAt, err)
	}
	if err := decodeBodyForTest(`{"dueAt":"tomorrow"}`, &updateBody{}); err == nil {
		t.Error("invalid dueAt must be rejected")
	}
}

func decodeBodyForTest(body string, dst any) error {
	req := httptest.NewRequest("POST", "/", strings.NewReader(body))
	return httpx.DecodeJSON(httptest.NewRecorder(), req, dst, maxBody)
}

func TestPatchRequiresTheExpectedVersion(t *testing.T) {
	store := newStore()
	rec := serve(t, store, with("tasks.manage"), "PATCH", taskPath, `{"title":"x"}`)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "expectedVersion") || store.calls != 0 {
		t.Errorf("status=%d calls=%d body=%s, want 400 without touching the store", rec.Code, store.calls, rec.Body)
	}
	if rec := serve(t, store, with("tasks.manage"), "PATCH", taskPath, `{"expectedVersion":1,"title":"x"}`); rec.Code != 200 {
		t.Errorf("with the version = %d: %s", rec.Code, rec.Body)
	}
}

const (
	vendorUser = "00000000-0000-7000-8000-0000000000a1"
	ctxID      = "00000000-0000-7000-8000-0000000000c9"
)

func contextTask() *stubStore {
	st := newStore()
	user, creator, ctxType := vendorUser, "00000000-0000-7000-8000-0000000000d1", "problem"
	rec := "00000000-0000-7000-8000-0000000000e1"
	st.task.AssignedUserID, st.task.CreatedByUserID, st.task.ContextType, st.task.ContextID = &user, &creator, &ctxType, ptrStr(ctxID)
	st.task.RecurrenceDefinitionID = &rec
	return st
}

func ptrStr(s string) *string { return &s }

func decodeMap(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	return m
}

// A caller whose only permission is tasks.work (the external vendor ceiling) gets no reference to the record the
// task belongs to, to its creator or to its recurrence; staff keep them.
func TestRestrictedViewerGetsNoInternalReferences(t *testing.T) {
	for _, tc := range []struct {
		name       string
		auth       fakeAuth
		wantHidden bool
	}{
		{"vendor", with("tasks.work"), true},
		{"first level", with("tasks.work", "tickets.manage"), false},
		{"manager", with("tasks.manage"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, path := range []string{taskPath, "/api/v1/tasks", "/api/v1/my-work"} {
				rec := serve(t, contextTask(), tc.auth, "GET", path, "")
				if rec.Code != 200 {
					t.Fatalf("GET %s = %d %s", path, rec.Code, rec.Body.String())
				}
				body := rec.Body.String()
				for _, secret := range []string{ctxID, "d1", "problem"} {
					if strings.Contains(body, secret) == tc.wantHidden {
						t.Errorf("GET %s: %q present=%v, want hidden=%v", path, secret, strings.Contains(body, secret), tc.wantHidden)
					}
				}
			}
		})
	}
	// Starting the task answers with the same shaped DTO.
	rec := serve(t, contextTask(), with("tasks.work"), "POST", taskPath+"/start", `{}`)
	if rec.Code != 200 || strings.Contains(rec.Body.String(), ctxID) {
		t.Errorf("start by vendor = %d %s", rec.Code, rec.Body.String())
	}
}

func TestResultNoteCanBeMarkedForTheRequester(t *testing.T) {
	rec := serve(t, contextTask(), with("tasks.work"), "POST", taskPath+"/complete", `{"resultNote":"DECT 4711","resultNoteForRequester":true}`)
	if rec.Code != 200 {
		t.Fatalf("complete = %d %s", rec.Code, rec.Body.String())
	}
	if m := decodeMap(t, rec); m["resultNoteForRequester"] != true {
		t.Errorf("response = %v", m)
	}
	if rec := serve(t, contextTask(), with("tasks.work"), "POST", taskPath+"/complete", `{}`); decodeMap(t, rec)["resultNoteForRequester"] != false {
		t.Errorf("the default keeps the note internal: %s", rec.Body.String())
	}
	if rec := serve(t, contextTask(), with("tasks.work"), "POST", taskPath+"/complete", `{"resultNoteForRequester":true}`); rec.Code != 400 {
		t.Errorf("a requester flag without a note = %d, want 400", rec.Code)
	}
	if rec := serve(t, contextTask(), with("tasks.work"), "POST", taskPath+"/start", `{"resultNoteForRequester":true}`); rec.Code != 400 {
		t.Errorf("the flag on start = %d, want 400", rec.Code)
	}
}

func TestCompleteTakesABoundedResultNote(t *testing.T) {
	store := contextTask()
	rec := serve(t, store, with("tasks.work"), "POST", taskPath+"/complete", `{"resultNote":"  Hotfix eingespielt.\nAlles geprüft.  "}`)
	if rec.Code != 200 {
		t.Fatalf("complete = %d %s", rec.Code, rec.Body.String())
	}
	m := decodeMap(t, rec)
	if m["status"] != "completed" || m["resultNote"] != "Hotfix eingespielt.\nAlles geprüft." {
		t.Errorf("response = %v", m)
	}
	// The note is optional.
	if rec := serve(t, contextTask(), with("tasks.work"), "POST", taskPath+"/complete", `{}`); rec.Code != 200 || decodeMap(t, rec)["resultNote"] != nil {
		t.Errorf("complete without note = %d %s", rec.Code, rec.Body.String())
	}
	for name, body := range map[string]string{
		"too long":          `{"resultNote":"` + strings.Repeat("x", 1001) + `"}`,
		"control character": `{"resultNote":"a\u0007b"}`,
		"bidi override":     `{"resultNote":"a‮b"}`,
		"only blanks":       `{"resultNote":"   "}`,
	} {
		if name == "only blanks" { // blank means no note
			if rec := serve(t, contextTask(), with("tasks.work"), "POST", taskPath+"/complete", body); rec.Code != 200 || decodeMap(t, rec)["resultNote"] != nil {
				t.Errorf("blank note = %d %s", rec.Code, rec.Body.String())
			}
			continue
		}
		if rec := serve(t, contextTask(), with("tasks.work"), "POST", taskPath+"/complete", body); rec.Code != 400 {
			t.Errorf("%s = %d, want 400", name, rec.Code)
		}
	}
	// Only complete takes a note.
	for _, op := range []string{"start", "block", "unblock"} {
		if rec := serve(t, contextTask(), with("tasks.work"), "POST", taskPath+"/"+op, `{"reason":"r","resultNote":"x"}`); rec.Code != 400 {
			t.Errorf("%s with a note = %d, want 400", op, rec.Code)
		}
	}
}
