package repository

import (
	"context"
	"errors"
	"testing"

	"github.com/MagicalWig34653/turaco/backend/internal/modules/organization/application"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/ai"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/audit"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/authentication"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/database/dbtest"
)

// linkEntra links a tenant identity the way the administrator operation does and removes it after the test.
func linkEntra(t *testing.T, r *Repository, userID string) (provider, object string) {
	t.Helper()
	provider, object = "entra:"+testEntraTenant, userID
	if err := r.LinkExternalIdentity(context.Background(), audit.SystemActor("test"), "entra-link", userID, provider, object, "cli"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = r.pool.Exec(context.Background(), `DELETE FROM organization.external_identities WHERE provider_key = $1 AND external_subject = $2`, provider, object)
	})
	return provider, object
}

// insertMCPGrant stores an MCP consent of the User.
func insertMCPGrant(t *testing.T, r *Repository, userID string) string {
	t.Helper()
	ctx := context.Background()
	var client, grant string
	if err := r.pool.QueryRow(ctx, `INSERT INTO ai.mcp_clients (client_id, display_name, redirect_uris)
		VALUES ('tmcp_' || translate(substr(md5(random()::text), 1, 26), '0189', 'ghij'), 'Entra sync test', ARRAY['http://127.0.0.1/cb'])
		RETURNING id::text`).Scan(&client); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = r.pool.Exec(context.Background(), `DELETE FROM ai.mcp_grants WHERE client_ref = $1`, client)
		_, _ = r.pool.Exec(context.Background(), `DELETE FROM ai.mcp_clients WHERE id = $1`, client)
	})
	if err := r.pool.QueryRow(ctx, `INSERT INTO ai.mcp_grants (client_ref, tenant_id, user_id, resource, expires_at)
		VALUES ($1, 'default', $2, 'http://127.0.0.1/mcp', now() + interval '1 hour') RETURNING id::text`, client, userID).Scan(&grant); err != nil {
		t.Fatal(err)
	}
	return grant
}

func TestSyncDeactivatesUserWithEntraLink(t *testing.T) {
	for _, tc := range []struct {
		name string
		// lose changes what the directory reports about alice.
		lose func(f *syncFixture)
	}{
		{"disabled", func(f *syncFixture) {
			alice := f.user("alice")
			alice.Enabled = false
			f.setUsers(alice, f.user("bob"))
		}},
		{"missing", func(f *syncFixture) { f.setUsers(f.user("bob")) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dbtest.Pool(t)
			t.Cleanup(authentication.RegisterSessionRevocationHook(ai.RevokeMCPGrantsForSessionChange))
			f := newSyncFixture(t, 100)
			f.setUsers(f.user("alice"), f.user("bob"))
			f.mustRun()
			alice := f.userRow("alice").id
			provider, object := linkEntra(t, f.repo, alice)
			session := f.insertSession(alice)
			grant := insertMCPGrant(t, f.repo, alice)

			tc.lose(f)
			res := f.mustRun()

			f.expectCounts(res, map[string]int{"usersDeactivated": 1, "sessionsRevoked": 1})
			eq(t, "status", f.userRow("alice").status, "inactive")
			eq(t, "status source", f.userRow("alice").source, "directory")
			eq(t, "session revoked", f.sessionRevoked(session), true)
			eq(t, "mcp grant revoked", f.count(`SELECT count(*) FROM ai.mcp_grants WHERE id = $1 AND revoked_reason = 'user_deactivated'`, grant), 1)
			// The link stays, but it no longer leads to a sign-in.
			if _, _, found, err := f.repo.EntraIdentityOf(context.Background(), alice); err != nil || found {
				t.Errorf("entra identity of the deactivated user: found=%v err=%v", found, err)
			}
			if _, found, err := f.repo.FindUserByExternalIdentity(context.Background(), provider, object); err != nil || !found {
				t.Errorf("entra link removed: found=%v err=%v", found, err)
			}

			// Enabled again in the directory: active again, the old session and grant stay revoked.
			f.setUsers(f.user("alice"), f.user("bob"))
			f.expectCounts(f.mustRun(), map[string]int{"usersActivated": 1})
			eq(t, "status", f.userRow("alice").status, "active")
			eq(t, "session revoked", f.sessionRevoked(session), true)
		})
	}
}

// The status rule also holds for Users whose directory entry did not change since the last run.
func TestSyncAppliesStatusRuleToUnchangedUsers(t *testing.T) {
	for _, tc := range []string{"disabled", "missing"} {
		t.Run(tc, func(t *testing.T) {
			f := newSyncFixture(t, 100)
			alice := f.user("alice")
			f.setUsers(alice, f.user("bob"))
			f.mustRun()
			id := f.userRow("alice").id
			linkEntra(t, f.repo, id)
			if tc == "disabled" {
				alice.Enabled = false
				f.setUsers(alice, f.user("bob"))
			} else {
				f.setUsers(f.user("bob"))
			}
			f.mustRun()
			if _, err := f.pool.Exec(context.Background(), `UPDATE organization.users SET status = 'active' WHERE id = $1`, id); err != nil {
				t.Fatal(err)
			}
			session := f.insertSession(id)

			res := f.mustRun() // same snapshot as before

			f.expectCounts(res, map[string]int{"usersDeactivated": 1, "usersUpdated": 0, "sessionsRevoked": 1})
			eq(t, "status", f.userRow("alice").status, "inactive")
			eq(t, "session revoked", f.sessionRevoked(session), true)
			if ev := f.events(res.RunID)[id]; !ev.StatusChanged {
				t.Errorf("event = %+v", ev)
			}
			f.expectCounts(f.mustRun(), map[string]int{"usersDeactivated": 0})
		})
	}
}

func TestReactivateDirectoryUserIgnoresEntraLink(t *testing.T) {
	f := newPeopleFix(t)
	ctx := context.Background()
	reactivate := func(id string) error {
		off, err := f.repo.ChangeStatus(ctx, f.caller(""), id, f.reload(id).Version, application.OpDeactivate, "no_longer_needed")
		if err != nil {
			t.Fatal(err)
		}
		_, err = f.repo.ChangeStatus(ctx, f.caller(""), id, off.Version, application.OpReactivate, "returned")
		return err
	}
	identity := func(id, provider string, enabled bool) {
		if _, err := f.pool.Exec(ctx, `INSERT INTO organization.external_identities(user_id, provider_key, external_subject, enabled) VALUES ($1::uuid, $2, $3, $4)`,
			id, provider, id, enabled); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = f.pool.Exec(ctx, `DELETE FROM organization.external_identities WHERE user_id = $1::uuid`, id)
		})
	}

	// Disabled in the directory: the Entra link must not allow a reactivation.
	linked := f.user(f.pfx+"-linked", "active")
	f.cleanupUser(linked)
	identity(linked, "test", false)
	identity(linked, "entra:"+testEntraTenant, true)
	if err := reactivate(linked); !errors.Is(err, application.ErrDirectoryIdentityDisabled) {
		t.Errorf("directory identity disabled, entra linked: %v", err)
	}

	// A User whose only identity is Entra (provisioned at sign-in) stays reactivatable.
	entraOnly := f.user(f.pfx+"-entraonly", "active")
	f.cleanupUser(entraOnly)
	identity(entraOnly, "entra:"+testEntraTenant, true)
	if err := reactivate(entraOnly); err != nil {
		t.Errorf("entra-only user: %v", err)
	}
}
