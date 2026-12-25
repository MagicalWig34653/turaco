package wiring

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/MagicalWig34653/turaco/backend/internal/integrations/intune"
	"github.com/MagicalWig34653/turaco/backend/internal/integrations/softwaremgmt"
	endpointspublic "github.com/MagicalWig34653/turaco/backend/internal/modules/endpoints/public"
	knowledgepublic "github.com/MagicalWig34653/turaco/backend/internal/modules/knowledge/public"
	servicedeskpublic "github.com/MagicalWig34653/turaco/backend/internal/modules/servicedesk/public"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/ai"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/ai/providers/fake"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/ai/providers/openaicompat"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/authentication"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/config"
	"github.com/MagicalWig34653/turaco/backend/internal/platform/modules"
)

// AIConfig is the installation configuration of Turaco AI.
type AIConfig struct {
	Enabled   bool
	TenantID  string
	SecretDir string
	// Permissions reloads effective permissions before each tool call (the API passes the role evaluator).
	Permissions func(ctx context.Context, userID string) (map[string]struct{}, error)
	Logger      *slog.Logger
	// Modules, when set, makes the tools of a switched-off module answer "not found" at call time (ADR-0032).
	Modules *modules.Service
	// MCPEnabled is AI_MCP_ENABLED; BaseURL (EMAIL_BASE_URL) is the OAuth issuer of the MCP server (F12 A-D).
	MCPEnabled bool
	BaseURL    string
	// Accounts is the session authenticator's account gate (active, external); the MCP server checks it per call.
	Accounts authentication.AccountGate
}

// AIProviderFactory builds provider adapters. Credentials are read from the deployment secret file the provider's
// secretRef names; they never touch the database, logs or prompts.
func AIProviderFactory(secretDir string) ai.ProviderFactory {
	return func(rec ai.ProviderRecord) (ai.Provider, error) {
		switch rec.Kind {
		case "fake":
			return fake.Deterministic(), nil
		case "openai_compatible":
			key := ""
			if rec.SecretRef != nil {
				if secretDir == "" {
					return nil, errors.New("AI_SECRET_DIR is not set")
				}
				var err error
				if key, err = config.ReadSecretFile(filepath.Join(secretDir, filepath.Base(*rec.SecretRef))); err != nil {
					return nil, fmt.Errorf("provider secret: %w", err)
				}
			}
			return openaicompat.New(openaicompat.Config{Endpoint: rec.EndpointURL, Model: rec.Model, APIKey: key, Local: rec.Local})
		}
		return nil, fmt.Errorf("unknown provider kind %q", rec.Kind)
	}
}

// gateTools wraps a tool's read handler, or a write tool's Prepare and Execute, so a call into a switched-off module is
// "not found", exactly as for a record the caller cannot see; nothing of the module is read. A registry read error fails
// the call. Replay stays open: it only reports an effect that was already committed.
func gateTools(mods *modules.Service, key string, tools []ai.Tool) []ai.Tool {
	if mods == nil {
		return tools
	}
	require := func(ctx context.Context) error {
		err := mods.Require(ctx, key)
		if errors.Is(err, modules.ErrModuleDisabled) {
			return ai.ErrToolNotFound
		}
		return err
	}
	out := make([]ai.Tool, len(tools))
	for i, t := range tools {
		if inner := t.Handler; inner != nil {
			t.Handler = func(ctx context.Context, c ai.Caller, in json.RawMessage) (any, error) {
				if err := require(ctx); err != nil {
					return nil, err
				}
				return inner(ctx, c, in)
			}
		}
		if t.Write != nil {
			w := *t.Write
			if prepare := w.Prepare; prepare != nil {
				w.Prepare = func(ctx context.Context, c ai.Caller, in json.RawMessage) (ai.Preparation, error) {
					if err := require(ctx); err != nil {
						return ai.Preparation{}, err
					}
					return prepare(ctx, c, in)
				}
			}
			if execute := w.Execute; execute != nil {
				w.Execute = func(ctx context.Context, c ai.Caller, in json.RawMessage, x ai.Execution) (ai.ExecutionResult, error) {
					if err := require(ctx); err != nil {
						return ai.ExecutionResult{}, err
					}
					return execute(ctx, c, in, x)
				}
			}
			t.Write = &w
		}
		out[i] = t
	}
	return out
}

// AI builds the AI service with the tools that modules contribute through their public contracts. A tool that
// fails the registry self-check stops startup.
func AI(pool *pgxpool.Pool, cfg AIConfig) (*ai.Service, error) {
	reg := ai.NewRegistry()
	if cfg.Enabled {
		endpoints := Endpoints(pool, intune.NotConfigured{}, false, softwaremgmt.NotConfigured{}, false)
		var tools []ai.Tool
		tools = append(tools, gateTools(cfg.Modules, "servicedesk", servicedeskpublic.AITools(ServiceDesk(pool)))...)
		tools = append(tools, gateTools(cfg.Modules, "knowledge", knowledgepublic.AITools(Knowledge(pool)))...)
		tools = append(tools, gateTools(cfg.Modules, "endpoints", endpointspublic.AITools(endpoints))...)
		if err := reg.RegisterAll(tools...); err != nil {
			return nil, err
		}
	}
	var account func(ctx context.Context, userID string) (bool, bool, error)
	if cfg.Accounts != nil {
		account = func(ctx context.Context, userID string) (bool, bool, error) {
			st, err := cfg.Accounts.Account(ctx, userID)
			return st.Active, st.External, err
		}
	}
	return ai.NewService(ai.NewStore(pool), reg, ai.Config{Enabled: cfg.Enabled, TenantID: cfg.TenantID,
		Factory: AIProviderFactory(cfg.SecretDir), Permissions: cfg.Permissions, Logger: cfg.Logger,
		MCPEnabled: cfg.MCPEnabled, BaseURL: cfg.BaseURL, Account: account}), nil
}
