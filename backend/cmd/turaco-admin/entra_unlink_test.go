package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"net/url"
	"testing"

	"github.com/MagicalWig34653/turaco/backend/internal/modules/organization/application"
	orgpublic "github.com/MagicalWig34653/turaco/backend/internal/modules/organization/public"
	orgrepo "github.com/MagicalWig34653/turaco/backend/internal/modules/organization/repository"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/ai"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/audit"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/authentication"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/authorization/roles"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/database/dbtest"
)

// Removing an Entra identity link goes through the shared session revocation, on the administration API path and on
// the CLI path.
func TestEntraUnlinkRevocation(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	const base, tenant = "https://turaco.example.org", "entra-mcp-test"
	const redirect = "http://127.0.0.1:33418/callback"
	const entraTenant = "11111111-2222-4333-8444-555555555555"
	t.Setenv("DATABASE_URL", pool.Config().ConnString())

	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	scan := func(q string, args ...any) (v string) {
		t.Helper()
		if err := pool.QueryRow(ctx, q, args...).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	cleanMCP := func() {
		for _, q := range []string{`DELETE FROM ai.mcp_tokens`, `DELETE FROM ai.mcp_codes`, `DELETE FROM ai.mcp_grants`, `DELETE FROM ai.mcp_clients`, `UPDATE ai.settings SET mcp_enabled=false, enabled=false`} {
			exec(q)
		}
	}
	cleanMCP()
	t.Cleanup(cleanMCP)
	exec(`UPDATE ai.settings SET mcp_enabled=true, enabled=true`)

	perms := map[string]struct{}{ai.PermUse: {}, ai.PermSettingsManage: {}}
	svc := ai.NewService(ai.NewStore(pool), ai.NewRegistry(), ai.Config{Enabled: true, MCPEnabled: true, TenantID: tenant, BaseURL: base,
		Permissions: func(context.Context, string) (map[string]struct{}, error) { return perms, nil },
		Account:     func(context.Context, string) (bool, bool, error) { return true, false, nil }})

	paths := map[string]func(t *testing.T, userID, object string){
		"administration API": func(t *testing.T, userID, _ string) {
			// The API process registers the hook at start (cmd/turaco-api); the test does the same.
			unregister := authentication.RegisterSessionRevocationHook(ai.RevokeMCPGrantsForSessionChange)
			defer unregister()
			repo := orgrepo.New(pool).WithGuards(roles.NewGuards(pool, orgpublic.NewAuthorizationSubjects(orgrepo.New(pool))), authentication.SessionRevoker{})
			identity := scan(`SELECT id::text FROM organization.external_identities WHERE user_id=$1`, userID)
			caller := application.Caller{Actor: audit.CLIActor("test"), CorrelationID: "entra-mcp-api", PlatformAdmin: true}
			if _, err := repo.UnlinkEntraIdentity(ctx, caller, userID, identity); err != nil {
				t.Fatal(err)
			}
		},
		"CLI": func(t *testing.T, _, object string) {
			var out, errOut bytes.Buffer
			if code := run([]string{"entra", "unlink", "--tenant", entraTenant, "--object", object}, nil, &out, &errOut); code != 0 {
				t.Fatalf("entra unlink: exit %d: %s", code, errOut.String())
			}
		},
	}

	for name, unlink := range paths {
		t.Run(name, func(t *testing.T) {
			userID := scan(`INSERT INTO organization.users (display_name, account_kind, status, origin) VALUES ('Entra MCP test', 'employee', 'active', 'local') RETURNING id::text`)
			object := scan(`SELECT gen_random_uuid()::text`)
			t.Cleanup(func() {
				exec(`DELETE FROM platform.sessions WHERE user_id=$1`, userID)
				exec(`DELETE FROM organization.external_identities WHERE user_id=$1`, userID)
				cleanMCP()
				exec(`DELETE FROM organization.users WHERE id=$1`, userID)
				exec(`UPDATE ai.settings SET mcp_enabled=true, enabled=true`)
			})
			exec(`INSERT INTO organization.external_identities (user_id, provider_key, external_subject, linked_via) VALUES ($1, $2, $3, 'cli')`,
				userID, orgpublic.EntraProviderKey(entraTenant), object)
			session := scan(`INSERT INTO platform.sessions (user_id, token_hash, auth_method, created_at, last_seen_at, idle_expires_at, absolute_expires_at)
				VALUES ($1, sha256(random()::text::bytea), 'entra', now(), now(), now() + interval '1 hour', now() + interval '2 hours') RETURNING id::text`, userID)

			// The person signed in through the linked identity approves an MCP client.
			user := ai.Caller{UserID: userID, TenantID: tenant, SessionID: session, CorrelationID: "entra-mcp", Permissions: perms}
			client, err := svc.CreateMCPClient(ctx, user, ai.MCPClientInput{DisplayName: "Test client " + name, RedirectURIs: []string{redirect},
				AllowedDataClasses: []ai.DataClass{ai.ClassPublicReference}, Enabled: true})
			if err != nil {
				t.Fatal(err)
			}
			raw := make([]byte, 32)
			_, _ = rand.Read(raw)
			verifier := base64.RawURLEncoding.EncodeToString(raw)
			sum := sha256.Sum256([]byte(verifier))
			location, err := svc.Authorize(ctx, user, ai.AuthorizeRequest{ResponseType: "code", ClientID: client.ClientID, RedirectURI: redirect,
				CodeChallenge: base64.RawURLEncoding.EncodeToString(sum[:]), CodeChallengeMethod: "S256", Resource: base + ai.MCPPath, Scope: ai.MCPScope}, true)
			if err != nil {
				t.Fatal(err)
			}
			parsed, err := url.Parse(location)
			if err != nil {
				t.Fatal(err)
			}
			tokens, err := svc.Token(ctx, ai.TokenRequest{GrantType: "authorization_code", Code: parsed.Query().Get("code"), RedirectURI: redirect,
				ClientID: client.ClientID, CodeVerifier: verifier, Resource: base + ai.MCPPath, CorrelationID: "entra-mcp-token"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := svc.AuthenticateMCP(ctx, tokens.AccessToken, "entra-mcp-before"); err != nil {
				t.Fatalf("access token before unlink: %v", err)
			}

			unlink(t, userID, object)

			if _, err := svc.AuthenticateMCP(ctx, tokens.AccessToken, "entra-mcp-after"); err == nil {
				t.Error("access token still accepted after unlink")
			}
			if _, err := svc.Token(ctx, ai.TokenRequest{GrantType: "refresh_token", RefreshToken: tokens.RefreshToken,
				ClientID: client.ClientID, CorrelationID: "entra-mcp-refresh"}); err == nil {
				t.Error("refresh token still accepted after unlink")
			}
		})
	}
}
