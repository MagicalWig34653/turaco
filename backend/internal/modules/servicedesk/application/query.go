package application

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/MagicalWig34653/turaco/backend/internal/platform/query"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/uuidcheck"
)

// Ticket list query (ADR-0033). The catalog below is the only place that
// decides which Ticket properties a caller may filter, sort or search.

const (
	permTicketsView   = "tickets.view"
	permTicketsManage = "tickets.manage"
	// permQueueScope is a synthetic subject permission: the caller views Tickets of at least one Queue through a grant.
	permQueueScope = "servicedesk.queue_scope"
	// permSLA is a synthetic subject permission: the SLA switch is on. The SLA fields are visible only with it.
	permSLA = "servicedesk.sla"
)

// isStaff is the row-disclosure gate: employees see only their own tickets and
// routing (queue, assignee) is not visible to them, so those fields are not
// filterable, sortable or searchable for them either.
func isStaff(s query.Subject) bool {
	return s.Has(permTicketsView) || s.Has(permTicketsManage) || s.Has(permQueueScope)
}

func enumValues(values ...string) []query.EnumValue {
	out := make([]query.EnumValue, len(values))
	for i, v := range values {
		out[i] = query.EnumValue{Value: v}
	}
	return out
}

var textOps = []query.Op{query.OpEquals, query.OpNotEquals, query.OpContains, query.OpNotContains, query.OpStartsWith, query.OpIn, query.OpNotIn}
var nullableTextOps = append(append([]query.Op{}, textOps...), query.OpIsEmpty, query.OpIsNotEmpty)
var enumOps = []query.Op{query.OpEquals, query.OpNotEquals, query.OpIn, query.OpNotIn}
var timeOps = query.OperatorsOf(query.TypeDateTime)

// slaVisible gates the SLA fields (ADR-0041): staff only, and only while the SLA switch is on. While it is off the
// fields are absent from /tickets/fields and a Saved View that uses them degrades like one with an unreadable field.
func slaVisible(s query.Subject) bool { return isStaff(s) && s.Has(permSLA) }

var slaOutcomeValues = enumValues("met", "breached", "not_measured")

var slaBreachedPred = query.AnyOf(query.ColNotNull(query.Col("t", "sla_breached_at")),
	query.ColNotAfterNow(query.Col("t", "sla_response_due_at")), query.ColNotAfterNow(query.Col("t", "sla_resolution_due_at")))

// slaStateExpr derives the SLA state of a Ticket from the clock projection (migrations 000099 and 000100):
// breached when a clock recorded its breach or a running clock is past due (the sweep records the fact within a
// minute), at_risk when a running clock reached its warning, on_track while a clock runs, paused, met when a clock was
// completed in time, none otherwise (no policy, or every clock cancelled).
var slaStateExpr = query.Case([]query.When{
	{If: slaBreachedPred, Then: "breached"},
	{If: query.ColNotAfterNow(query.Col("t", "sla_warn_at")), Then: "at_risk"},
	{If: query.AnyOf(query.ColNotNull(query.Col("t", "sla_response_due_at")), query.ColNotNull(query.Col("t", "sla_resolution_due_at"))), Then: "on_track"},
	{If: query.ColTrue(query.Col("t", "sla_paused")), Then: "paused"},
	{If: query.AnyOf(query.ColEquals(query.Col("t", "sla_response_outcome"), "met"), query.ColEquals(query.Col("t", "sla_resolution_outcome"), "met")), Then: "met"},
}, "none")

// SLAStateSQL is the SQL of the derived slaState over the Ticket alias t (list and overview reads share it).
func SLAStateSQL() string { return slaStateExpr.SQL() }

// SLA states of the sla_state field.
var SLAStates = []string{"none", "on_track", "at_risk", "breached", "paused", "met"}

var ticketCatalog = query.MustCatalog(query.Resource{
	Key: "tickets", Module: "servicedesk", Schema: "servicedesk", Table: "tickets", Alias: "t", IDColumn: "id",
	DefaultSort: []query.SortSpec{{Field: "created_at", Dir: "desc"}},
	Fields: []query.Field{
		// Substring matches (contains, search) are served by trigram indexes (migration 000060) on reference and
		// title. The description has no trigram index (multi-kilobyte text): only emptiness can be filtered, so a
		// request can never ask for an unindexed scan of it, and search does not cover it.
		{Key: "reference", Type: query.TypeText, Column: query.Col("t", "reference"), Operators: textOps,
			Filterable: true, Sortable: true, Searchable: true, SortIndexed: true, Index: query.IndexTrigram},
		{Key: "title", Type: query.TypeText, Column: query.Col("t", "title"), Operators: textOps, Filterable: true, Searchable: true,
			Index: query.IndexTrigram},
		{Key: "description", Type: query.TypeText, Column: query.Col("t", "description"),
			Operators: []query.Op{query.OpIsEmpty, query.OpIsNotEmpty}, Filterable: true, Nullable: true},
		{Key: "status", Type: query.TypeEnum, Column: query.Col("t", "status"), Operators: enumOps, Filterable: true,
			EnumValues: enumValues(Statuses...)},
		{Key: "waiting_reason", Type: query.TypeEnum, Column: query.Col("t", "waiting_reason"), Filterable: true, Nullable: true,
			Operators: append(append([]query.Op{}, enumOps...), query.OpIsEmpty, query.OpIsNotEmpty), EnumValues: enumValues(WaitingReasons...)},
		{Key: "priority", Type: query.TypeEnum, Column: query.Col("t", "priority"), Operators: enumOps, Filterable: true,
			Sortable: true, SortIndexed: true, SortByEnumOrder: true, EnumValues: enumValues("urgent", "high", "normal", "low")},
		{Key: "reporter", Type: query.TypeReference, Reference: "users", Column: query.Col("t", "reporter_user_id"),
			Operators: []query.Op{query.OpEquals, query.OpNotEquals, query.OpIn, query.OpNotIn, query.OpIsMe}, Filterable: true, Index: query.IndexBtree},
		{Key: "affected_user", Type: query.TypeReference, Reference: "users", Column: query.Col("t", "affected_user_id"),
			Operators: []query.Op{query.OpEquals, query.OpNotEquals, query.OpIn, query.OpNotIn, query.OpIsMe}, Filterable: true, Index: query.IndexBtree},
		// queue is the desk (Ticket Queue). It is never empty. It is row-specific for callers who see only some
		// Queues (their own Tickets in other Queues stay undisclosed), so the engine narrows such callers to the
		// Queues they view as soon as a request addresses it (see Query).
		{Key: "queue", Type: query.TypeReference, Reference: "queues", Column: query.Col("t", "queue_id"),
			Operators:  []query.Op{query.OpEquals, query.OpNotEquals, query.OpIn, query.OpNotIn},
			Filterable: true, Index: query.IndexBtree, Gate: isStaff, Redaction: query.RedactHidden},
		// routing_team is the Team a Ticket is routed to inside its desk (a hint, not access).
		{Key: "routing_team", Type: query.TypeReference, Reference: "teams", Column: query.Col("t", "queue_team_id"), Nullable: true,
			Operators:  []query.Op{query.OpEquals, query.OpNotEquals, query.OpIn, query.OpNotIn, query.OpIsEmpty, query.OpIsNotEmpty},
			Filterable: true, Index: query.IndexBtree, Gate: isStaff, Redaction: query.RedactHidden},
		{Key: "assignee", Type: query.TypeReference, Reference: "users", Column: query.Col("t", "assignee_user_id"), Nullable: true,
			Operators:  []query.Op{query.OpEquals, query.OpNotEquals, query.OpIn, query.OpNotIn, query.OpIsEmpty, query.OpIsNotEmpty, query.OpIsMe},
			Filterable: true, Index: query.IndexBtree, Gate: isStaff, Redaction: query.RedactHidden},
		{Key: "asset", Type: query.TypeReference, Reference: "assets", Column: query.Col("t", "asset_id"), Nullable: true,
			Operators:  []query.Op{query.OpEquals, query.OpNotEquals, query.OpIn, query.OpNotIn, query.OpIsEmpty, query.OpIsNotEmpty},
			Filterable: true, Index: query.IndexBtree},
		// location is the affected person's primary Location when the ticket was raised (snapshot).
		{Key: "location", Type: query.TypeReference, Reference: "locations", Column: query.Col("t", "affected_location_id"), Nullable: true,
			Operators:  []query.Op{query.OpEquals, query.OpNotEquals, query.OpIn, query.OpNotIn, query.OpIsEmpty, query.OpIsNotEmpty},
			Filterable: true, Index: query.IndexBtree, Gate: isStaff, Redaction: query.RedactHidden},
		{Key: "patient_impact", Type: query.TypeBoolean, Column: query.Col("t", "patient_impact"),
			Operators: []query.Op{query.OpIsTrue, query.OpIsFalse}, Filterable: true, Gate: isStaff, Redaction: query.RedactHidden},
		// device is the device the ticket names (snapshot of reference, product, serial number and asset tag), lowercase
		// text served by a trigram index (migration 000068); it is part of the search.
		{Key: "device", Type: query.TypeText, Column: query.Col("t", "device_search"),
			Operators: []query.Op{query.OpContains, query.OpNotContains}, Filterable: true, Searchable: true,
			Index: query.IndexTrigram},
		{Key: "created_at", Type: query.TypeDateTime, Column: query.Col("t", "created_at"), Operators: timeOps,
			Filterable: true, Sortable: true, SortIndexed: true, Index: query.IndexBtree},
		{Key: "updated_at", Type: query.TypeDateTime, Column: query.Col("t", "updated_at"), Operators: timeOps,
			Filterable: true, Sortable: true, SortIndexed: true, Index: query.IndexBtree},
		{Key: "resolved_at", Type: query.TypeDateTime, Column: query.Col("t", "resolved_at"), Operators: timeOps,
			Filterable: true, Nullable: true},
		{Key: "closed_at", Type: query.TypeDateTime, Column: query.Col("t", "closed_at"), Operators: timeOps,
			Filterable: true, Nullable: true},
		// SLA fields (ADR-0041). The due times are those of running clocks; sla_state is derived from the projection and
		// replaces hour-based filters ("due within N hours" is expressed with the due time fields).
		{Key: "sla_response_due_at", Type: query.TypeDateTime, Column: query.Col("t", "sla_response_due_at"), Operators: timeOps,
			Filterable: true, Sortable: true, SortIndexed: true, Nullable: true, Index: query.IndexBtree, Gate: slaVisible, Redaction: query.RedactHidden},
		{Key: "sla_resolution_due_at", Type: query.TypeDateTime, Column: query.Col("t", "sla_resolution_due_at"), Operators: timeOps,
			Filterable: true, Sortable: true, SortIndexed: true, Nullable: true, Index: query.IndexBtree, Gate: slaVisible, Redaction: query.RedactHidden},
		{Key: "sla_state", Type: query.TypeEnum, Column: slaStateExpr, Operators: enumOps, Filterable: true,
			EnumValues: enumValues(SLAStates...), Gate: slaVisible, Redaction: query.RedactHidden},
		{Key: "sla_breached", Type: query.TypeBoolean, Column: query.Flag(slaBreachedPred),
			Operators: []query.Op{query.OpIsTrue, query.OpIsFalse}, Filterable: true, Gate: slaVisible, Redaction: query.RedactHidden},
		{Key: "sla_response_outcome", Type: query.TypeEnum, Column: query.Col("t", "sla_response_outcome"), Operators: enumOps,
			Filterable: true, Nullable: true, EnumValues: slaOutcomeValues, Gate: slaVisible, Redaction: query.RedactHidden},
		{Key: "sla_resolution_outcome", Type: query.TypeEnum, Column: query.Col("t", "sla_resolution_outcome"), Operators: enumOps,
			Filterable: true, Nullable: true, EnumValues: slaOutcomeValues, Gate: slaVisible, Redaction: query.RedactHidden},
	},
})

// TicketCatalog is the ticket Field Catalog (catalog tests and documentation).
func TicketCatalog() *query.Catalog { return ticketCatalog }

// QueryStore is the persistence port of the query engine; the repository
// implements it. It is separate from Store so existing fakes stay valid.
type QueryStore interface {
	QueryTickets(ctx context.Context, plan *query.Plan, visibility query.Fragment) (query.Page[Ticket], error)
}

var errNoQueryStore = errors.New("servicedesk: store does not support queries")

// WithQueryEngine sets the shared query engine (cursor key, rate limit).
func (s *Service) WithQueryEngine(e *query.Engine) *Service {
	s.engine = e
	return s
}

func (a access) subject(p Principal, sla bool) query.Subject {
	return query.Subject{UserID: p.UserID, Permissions: map[string]bool{permTicketsView: p.View, permTicketsManage: p.Manage, permQueueScope: a.anyViewT(), permSLA: sla && !p.External}}
}

// QueryFields returns the ticket catalog as the caller may use it.
func (s *Service) QueryFields(ctx context.Context, p Principal) (query.Info, error) {
	if p.UserID == "" {
		return query.Info{}, ErrForbidden
	}
	a, err := s.resolve(ctx, p)
	if err != nil {
		return query.Info{}, err
	}
	sla, err := s.slaOn(ctx)
	if err != nil {
		return query.Info{}, err
	}
	return ticketCatalog.Describe(a.subject(p, sla)), nil
}

// CompatNodes maps the plain list parameters onto Filter conditions, so
// they combine with filter/sort/search. Routing filters are ignored for
// employees exactly as the plain list does. queueId and assigneeId keep their
// meaning: the routing Team and the assignee.
func (s *Service) CompatNodes(ctx context.Context, p Principal, f Filter) ([]query.Node, error) {
	a, err := s.resolve(ctx, p)
	if err != nil {
		return nil, err
	}
	return compatNodes(a, f), nil
}

func compatNodes(a access, f Filter) []query.Node {
	var out []query.Node
	if f.Status != "" {
		out = append(out, query.Cond("status", query.OpEquals, f.Status))
	}
	if a.anyViewT() {
		if f.AssigneeID != "" {
			out = append(out, query.Cond("assignee", query.OpEquals, f.AssigneeID))
		}
		if f.QueueID != "" {
			out = append(out, query.Cond("routing_team", query.OpEquals, f.QueueID))
		}
	}
	if f.OpenOnly {
		out = append(out, query.Cond("status", query.OpIn, []string{StatusNew, StatusOpen, StatusInProgress, StatusWaiting}))
	}
	return out
}

// QueryScope selects which Tickets a query may cover.
type QueryScope int

const (
	// ScopeMine: the Tickets the caller reported or is affected by.
	ScopeMine QueryScope = iota
	// ScopeAll: everything the caller may see; ErrForbidden for callers who see only their own.
	ScopeAll
	// ScopeAuto: ScopeAll when the caller may, otherwise ScopeMine.
	ScopeAuto
)

// routingFields are the fields whose value differs per row for a caller who sees only some Queues. The SLA fields
// belong to them: the state of an own Ticket in a Queue the caller does not view stays undisclosed.
var routingFields = []string{"queue", "routing_team", "assignee", "sla_response_due_at", "sla_resolution_due_at", "sla_state",
	"sla_breached", "sla_response_outcome", "sla_resolution_outcome"}

// QueryScoped is Query with a scope selector and an optional Queue restriction. The visibility predicate is built
// here and ANDed outside the user's filter:
//
//   - tickets.view or tickets.manage: every Ticket (ScopeAll);
//   - view grants: the caller's own Tickets plus the Tickets of the Queues they view;
//   - everybody else: their own Tickets.
//
// Fields that differ per row for a caller who sees only some Queues (queue, routing Team, assignee) narrow such a
// caller to the Tickets of the Queues they view as soon as a request uses them, so a filter cannot reveal the
// routing of a Ticket in a Queue the caller does not know. inQueue narrows further to one Queue the caller views;
// a Queue they do not view yields an empty page, the same as an empty Queue.
func (s *Service) QueryScoped(ctx context.Context, p Principal, req query.Request, scope QueryScope, compat []query.Node, inQueue string) (query.Page[Ticket], error) {
	return s.queryScoped(ctx, p, req, scope, compat, inQueue, nil)
}

// queryScoped is QueryScoped; a keyset selects the order and cursor of the plain list (see List).
func (s *Service) queryScoped(ctx context.Context, p Principal, req query.Request, scope QueryScope, compat []query.Node, inQueue string, keyset *query.Keyset) (query.Page[Ticket], error) {
	if p.UserID == "" {
		return query.Page[Ticket]{}, ErrForbidden
	}
	if inQueue != "" && !uuidcheck.Valid(inQueue) {
		return query.Page[Ticket]{}, invalid("queue must be a Queue id")
	}
	qs, ok := s.store.(QueryStore)
	if !ok {
		return query.Page[Ticket]{}, errNoQueryStore
	}
	a, err := s.resolve(ctx, p)
	if err != nil {
		return query.Page[Ticket]{}, err
	}
	sla, err := s.slaOn(ctx)
	if err != nil {
		return query.Page[Ticket]{}, err
	}
	subj := a.subject(p, sla)
	if scope == ScopeAuto {
		scope = ScopeMine
		if a.anyViewT() {
			scope = ScopeAll
		}
	}
	if scope == ScopeAll && !a.anyViewT() {
		return query.Page[Ticket]{}, ErrForbidden
	}
	name := "mine"
	if scope == ScopeAll {
		name = "queues"
		if a.global() {
			name = "all"
		}
	}
	if inQueue != "" {
		name += ":" + strings.ToLower(inQueue)
	}
	req.Filter = query.And(req.Filter, compat...)
	// The plain list has no rate limit; only requests with engine parameters take a token.
	opts := query.Options{Keyset: keyset, RateLimited: keyset != nil}
	if !a.anyViewT() {
		// A pure requester reads only their own Tickets. The stored number of a Ticket in a Queue they may not know
		// must neither match their search text nor narrow it away (the Ticket is theirs and listed under an older
		// number); an exact number they know is found by FindByReference.
		opts.SearchSkip = []string{"reference"}
	}
	// The plain list has no search text, and the lookup's answer would switch its rate limit back on.
	if a.anyViewT() && keyset == nil {
		opts.SearchExtra, opts.RateLimited, err = s.personSearch(ctx, subj, req)
		if err != nil {
			return query.Page[Ticket]{}, err
		}
	}
	plan, err := s.engine.Prepare(ticketCatalog, subj, req, name, opts)
	if err != nil {
		return query.Page[Ticket]{}, err
	}
	viewable := a.viewIDs()
	locs := a.scopedLocations()
	own := query.Fragment{SQL: "t.reporter_user_id = ?::uuid OR t.affected_user_id = ?::uuid", Args: []any{p.UserID, p.UserID}}
	var vis query.Fragment
	switch {
	case scope == ScopeAll && a.global():
	case scope == ScopeAll:
		vis = query.Fragment{SQL: "(" + own.SQL + ") OR t.queue_id = ANY(?::text[]::uuid[])", Args: append(append([]any{}, own.Args...), viewable)}
		if len(locs) > 0 {
			// Scoped tickets.view and tickets.manage: Tickets at the caller's Locations in every Queue (ADR-0040).
			vis = query.Fragment{SQL: "(" + vis.SQL + ") OR t.affected_location_id = ANY(?::text[]::uuid[])", Args: append(append([]any{}, vis.Args...), locs)}
		}
	default:
		vis = own
	}
	narrow := inQueue != ""
	for _, f := range routingFields {
		narrow = narrow || (!a.global() && plan.Uses(f))
	}
	// The reference of a Ticket whose Queue the caller may not know is shown as an older, known number (see shape).
	// A filter, sort or search on reference matches the stored current number, so for such a caller it covers only
	// the Tickets of Queues they may know; otherwise it would confirm or order numbers they must not see.
	narrowRef := !a.global() && plan.Uses("reference")
	if narrow || narrowRef {
		ids := a.disclosedIDs()
		if narrow {
			ids = viewable
		}
		if inQueue != "" {
			ids = nil
			if a.canView(strings.ToLower(inQueue)) {
				ids = []string{strings.ToLower(inQueue)}
			}
		}
		n := query.Fragment{SQL: "t.queue_id = ANY(?::text[]::uuid[])", Args: []any{nonNil(ids)}}
		if inQueue == "" && len(locs) > 0 {
			// Tickets the caller views through a scoped permission are viewed in their own right.
			n = query.Fragment{SQL: "(" + n.SQL + " OR t.affected_location_id = ANY(?::text[]::uuid[]))", Args: append(append([]any{}, n.Args...), locs)}
		}
		if vis.SQL == "" {
			vis = n
		} else {
			vis = query.Fragment{SQL: "(" + vis.SQL + ") AND " + n.SQL, Args: append(append([]any{}, vis.Args...), n.Args...)}
		}
	}
	page, err := qs.QueryTickets(ctx, plan, vis)
	if err != nil {
		return query.Page[Ticket]{}, fmt.Errorf("query tickets: %w", err)
	}
	s.withSLAVisibility(a, p, sla, ptrs(page.Items)...)
	if err := s.shape(ctx, a, ptrs(page.Items)...); err != nil {
		return query.Page[Ticket]{}, err
	}
	return page, nil
}

// maxSearchPeople bounds the people a search text may expand to; a broader text still finds the Tickets whose title,
// number or device matches, and the people listed first by name.
const maxSearchPeople = 100

// personSearchTimeout bounds the person lookup.
const personSearchTimeout = 3 * time.Second

// personSearch lets the ticket search also match the reporter and the affected person by name or e-mail, for callers
// who see Tickets of Queues (staff). The text is resolved through the Organization public contract (no join into
// its tables): at most maxSearchPeople matching Users, then an indexed lookup of the Tickets they reported or are
// affected by (btree on both columns). The visibility predicate still applies to the result, so a name never
// reveals a Ticket of a Queue the caller may not view.
//
// The lookup runs before Prepare, so it is guarded first: an over-long text never reaches it (Prepare rejects the
// request), the per-user rate-limit token is taken before it (rateLimited tells Prepare not to take a second one) and
// it runs under personSearchTimeout.
func (s *Service) personSearch(ctx context.Context, subj query.Subject, req query.Request) (extra *query.SearchExtra, rateLimited bool, err error) {
	ps, ok := s.dir.(interface {
		SearchUserIDs(ctx context.Context, text string, limit int) ([]string, error)
	})
	text := strings.TrimSpace(req.Search)
	if text == "" && req.Filter != nil {
		text = strings.TrimSpace(req.Filter.Search)
	}
	if !ok || text == "" || utf8.RuneCountInString(text) > query.MaxSearchLength {
		return nil, false, nil
	}
	if err := s.engine.Take(subj); err != nil {
		return nil, false, err
	}
	ctx, cancel := context.WithTimeout(ctx, personSearchTimeout)
	defer cancel()
	ids, err := ps.SearchUserIDs(ctx, text, maxSearchPeople)
	if err != nil {
		return nil, true, fmt.Errorf("search people: %w", err)
	}
	if len(ids) == 0 {
		return nil, true, nil
	}
	return &query.SearchExtra{
		SQL:  "t.reporter_user_id = ANY(?::text[]::uuid[]) OR t.affected_user_id = ANY(?::text[]::uuid[])",
		Args: []any{ids, ids}, Cost: 2, Uses: []string{"reporter", "affected_user"},
	}, true, nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
