package repository_test

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/MagicalWig34653/turaco/backend/internal/modules/servicedesk/application"
	"github.com/MagicalWig34653/turaco/backend/internal/modules/servicedesk/repository"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/authorization"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/events"
)

// Every public reply reaches the assignee once and never its own author.
func TestPublicRepliesNotifyTheAssigneeExactlyOnce(t *testing.T) {
	p := newParticipantEnv(t)
	ctx := context.Background()
	var colleague string
	if err := p.pool.QueryRow(ctx, `SELECT uuidv7()::text`).Scan(&colleague); err != nil {
		t.Fatal(err)
	}
	tk := p.raise()
	if _, err := p.svc.AddParticipant(ctx, p.c(p.agent), p.staff(), tk.ID, p.vendor, application.LevelComment, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := p.pool.Exec(ctx, `UPDATE servicedesk.tickets SET assignee_user_id=$2 WHERE id=$1`, tk.ID, p.agent); err != nil {
		t.Fatal(err)
	}
	active := map[string]bool{p.alice: true, p.agent: true, p.vendor: true, colleague: true}
	for _, tc := range []struct {
		name, author string
		want         []string
	}{
		{"external participant", p.vendor, []string{p.agent, p.alice}},
		{"colleague", colleague, []string{p.agent, p.alice}},
		{"reporter", p.alice, []string{p.agent}},
		{"assignee", p.agent, []string{p.alice}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := &capture{}
			payload, err := json.Marshal(map[string]any{"ticketId": tk.ID, "authorId": tc.author, "internal": false})
			if err != nil {
				t.Fatal(err)
			}
			tx, err := p.pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(ctx) }()
			ev := events.OutboxEvent{ID: p.corr + tc.name, EventType: "TicketCommentAdded", Payload: payload, ActorID: &tc.author}
			if err := application.NewConsumers(repository.New(p.pool), dir{active: active}, n).OnCommentAdded(ctx, tx, ev); err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, in := range n.intents {
				got = append(got, in.RecipientUserID)
			}
			slices.Sort(got)
			slices.Sort(tc.want)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("recipients = %v, want %v", got, tc.want)
			}
		})
	}
}

type serviceRecipients struct{ svc *application.Service }

func (serviceRecipients) TeamMemberIDs(context.Context, string) ([]string, error) { return nil, nil }
func (r serviceRecipients) MaySeeQueue(ctx context.Context, tx pgx.Tx, userID, queueID string) (bool, error) {
	return r.svc.MaySeeQueue(ctx, tx, userID, queueID)
}

// An assignee who sees Tickets only through a Location gets the deadline warning of their Ticket, once.
func TestSLAWarningReachesAnAssigneeWhoSeesTheTicketThroughItsLocation(t *testing.T) {
	ctx := context.Background()
	f := newSweepFixture(t, false, nil)
	var site, assignee, elsewhere string
	for _, dst := range []*string{&site, &assignee, &elsewhere} {
		if err := f.pool.QueryRow(ctx, `SELECT uuidv7()::text`).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC()
	id := f.ticket(now.Add(-90 * time.Minute))
	if _, err := f.pool.Exec(ctx, `UPDATE servicedesk.tickets SET assignee_user_id=$2, affected_location_id=$3 WHERE id=$1`, id, assignee, site); err != nil {
		t.Fatal(err)
	}
	mem := &fakeMem{scopes: map[string][2]authorization.LocationScope{assignee: {{Locations: []string{site}}, {}}}}
	svc := application.NewService(f.repo, slaDir{}, device{}).WithMemberships(mem)
	run := func() []string {
		t.Helper()
		notes := &slaNotes{}
		c := application.NewConsumers(f.repo, slaDir{}, notes).WithSLA(serviceRecipients{svc}, func() time.Time { return now })
		tx, err := f.pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if err := c.OnTicketSLAWarning(ctx, tx, slaEvent(t, id, now)); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, in := range notes.intents {
			got = append(got, in.RecipientUserID)
		}
		return got
	}
	if got := run(); !slices.Equal(got, []string{assignee}) {
		t.Fatalf("recipients = %v, want the assignee once", got)
	}
	// A Location scope elsewhere does not open the Ticket: nobody is told.
	mem.scopes[assignee] = [2]authorization.LocationScope{{Locations: []string{elsewhere}}, {}}
	if got := run(); len(got) != 0 {
		t.Fatalf("recipients without access to the Ticket = %v", got)
	}
}
