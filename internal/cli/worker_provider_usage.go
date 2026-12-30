package cli

import (
	"context"
	"net/url"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/engine"
	"github.com/Dvorinka/DiffOtter/internal/engine/protocols"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

type providerRunContextKey struct{}

type providerRunMeta struct {
	workspace string
	repo      string
	snapshot  string
	run       string
}

// withProviderRunMeta attaches the current run identifiers so the legacy
// ENV/provider-chain attempt observer can persist provider_calls rows without
// rebuilding the provider chain for every run.
func withProviderRunMeta(ctx context.Context, repo *store.Repository, snap *store.Snapshot, run *store.Run) context.Context {
	if repo == nil || snap == nil || run == nil {
		return ctx
	}
	return context.WithValue(ctx, providerRunContextKey{}, providerRunMeta{
		workspace: string(repo.WorkspaceID),
		repo:      string(repo.ID),
		snapshot:  string(snap.ID),
		run:       string(run.ID),
	})
}

// legacyProviderAttemptObserver records each attempt in the operator
// ENV/config fallback chain into provider_calls so Usage and Spend stats cover
// deployments that have not imported providers into the managed registry.
func legacyProviderAttemptObserver(ps store.ProviderRegistryStore, freeOnly bool) engine.ProviderAttemptObserver {
	if ps == nil {
		return nil
	}
	return func(ctx context.Context, attempt engine.ProviderAttempt) {
		meta, ok := ctx.Value(providerRunContextKey{}).(providerRunMeta)
		if !ok || meta.workspace == "" || meta.run == "" {
			return
		}
		model := strings.TrimSpace(attempt.Model)
		if model == "" {
			model = modelFromProviderID(attempt.ProviderID)
		}
		protocol := strings.TrimSpace(attempt.Protocol)
		if protocol == "" {
			protocol = protocols.OpenAIChat
		}
		outcome := attempt.Outcome
		if outcome == "" {
			outcome = "ok"
		}
		call := &store.ProviderCall{
			WorkspaceID:  meta.workspace,
			RepositoryID: meta.repo,
			SnapshotID:   meta.snapshot,
			RunID:        meta.run,
			Step:         "review",
			Attempt:      attempt.Attempt,
			ProviderID:   attempt.ProviderID,
			ProviderName: providerDisplayNameForEndpoint(attempt.Endpoint),
			Protocol:     protocol,
			Model:        model,
			DurationMs:   attempt.Duration.Milliseconds(),
			Outcome:      outcome,
			ErrorCode:    attempt.ErrorCode,
			CostSource:   "unknown",
			CreatedAt:    time.Now().UTC(),
		}
		if call.Attempt <= 0 {
			call.Attempt = 1
		}
		if attempt.Usage != nil {
			call.InputTokens = attempt.Usage.InputTokens
			call.OutputTokens = attempt.Usage.OutputTokens
			switch {
			case attempt.Usage.CostKnown:
				cost := attempt.Usage.CostUSD
				call.CostUSD = &cost
				call.CostKnown = true
				call.CostSource = "reported"
			case freeOnly || attempt.FreeOnly:
				zero := 0.0
				call.CostUSD = &zero
				call.CostKnown = true
				call.CostSource = "free_only"
			}
		}
		_ = ps.RecordProviderCall(context.WithoutCancel(ctx), call)
	}
}

func modelFromProviderID(id string) string {
	id = strings.TrimPrefix(strings.TrimSpace(id), "openai-compatible:")
	if idx := strings.Index(id, "+fallback("); idx >= 0 {
		id = id[:idx]
	}
	if idx := strings.LastIndex(id, ":"); idx > 0 {
		return id[:idx]
	}
	return id
}

func providerDisplayNameForEndpoint(endpoint string) string {
	lower := strings.ToLower(strings.TrimSpace(endpoint))
	switch {
	case strings.Contains(lower, "openrouter.ai"):
		return "OpenRouter"
	case strings.Contains(lower, "anthropic.com"):
		return "Anthropic"
	case strings.Contains(lower, "generativelanguage.googleapis.com"):
		return "Google Gemini"
	case strings.Contains(lower, "11434") || strings.Contains(lower, "ollama"):
		return "Ollama"
	case strings.Contains(lower, "1234") && (strings.Contains(lower, "localhost") || strings.Contains(lower, "127.0.0.1")):
		return "LM Studio"
	case strings.Contains(lower, "api.openai.com"):
		return "OpenAI"
	case strings.Contains(lower, "groq.com"):
		return "Groq"
	case strings.Contains(lower, "mistral.ai"):
		return "Mistral"
	case strings.Contains(lower, "deepseek.com"):
		return "DeepSeek"
	case strings.Contains(lower, "x.ai"):
		return "xAI"
	case strings.Contains(lower, "azure.com") || strings.Contains(lower, "openai.azure"):
		return "Azure OpenAI"
	case strings.Contains(lower, "amazonaws") || strings.Contains(lower, "bedrock"):
		return "Amazon Bedrock"
	}
	if parsed, err := url.Parse(strings.TrimSpace(endpoint)); err == nil && parsed.Host != "" {
		return parsed.Host
	}
	return "Operator provider"
}
