package mcpcore

import (
	"context"
	"encoding/json"
	"os"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/settings"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

func newSettingsTools() []toolDef {
	return []toolDef{
		{
			name: "diffotter_settings_list", title: "List runtime settings", readOnly: true, destructive: false, idempotent: true,
			description: "List effective runtime settings with source badges (override, environment, default, bootstrap_only), restart state, and managed ENV sync status. Secrets are always redacted. Requires operate capability.",
			inputSchema: schemaObject(map[string]any{
				"group": schemaStringExample("Optional setting group filter.", "review"),
			}, []string{}),
			call: callSettingsList,
		},
		{
			name: "diffotter_settings_get", title: "Get runtime setting", readOnly: true, destructive: false, idempotent: true,
			description: "Get one runtime setting's effective value, source, ENV variable name, and restart requirement. Secrets are redacted. Requires operate capability.",
			inputSchema: schemaObject(map[string]any{
				"key": schemaStringExample("Setting key from the schema registry.", "workMode"),
			}, []string{"key"}),
			call: callSettingsGet,
		},
		{
			name: "diffotter_settings_propose_set", title: "Preview setting change", readOnly: true, destructive: false, idempotent: true,
			description: "Validate and preview a runtime setting change without persisting or syncing ENV. Rejects bootstrap-only keys and invalid values. Requires operate capability.",
			inputSchema: schemaObject(map[string]any{
				"key":   schemaStringExample("Setting key.", "workMode"),
				"value": schemaStringExample("Proposed value.", "triage"),
			}, []string{"key", "value"}),
			call: callSettingsProposeSet,
		},
		{
			name: "diffotter_settings_apply", title: "Apply runtime setting", readOnly: false, destructive: true, idempotent: true,
			description: "Persist one runtime setting override and atomically sync the managed ENV file. Risky write: requires confirm=true and operate capability; rejects bootstrap-only keys and never echoes secret values.",
			inputSchema: schemaObject(map[string]any{
				"key":     schemaStringExample("Setting key.", "workMode"),
				"value":   schemaStringExample("New value (never returned if secret).", "triage"),
				"confirm": map[string]any{"type": "boolean", "description": "Explicit confirmation required to write."},
			}, []string{"key", "value"}),
			call: callSettingsApply,
		},
		{
			name: "diffotter_settings_sync", title: "Sync managed ENV file", readOnly: false, destructive: true, idempotent: true,
			description: "Reconcile the managed ENV file from persisted runtime overrides idempotently. Requires confirm=true and operate capability.",
			inputSchema: schemaObject(map[string]any{
				"confirm": map[string]any{"type": "boolean", "description": "Explicit confirmation required to sync."},
			}, []string{}),
			call: callSettingsSync,
		},
	}
}

func (s *Server) runtimeOverrides(ctx context.Context) map[string]string {
	overrides := map[string]string{}
	if rr, ok := s.cfg.Store.(store.RulesAndRuntimeStore); ok {
		if rows, err := rr.ListRuntimeSettings(ctx); err == nil {
			for _, row := range rows {
				overrides[row.Key] = row.Value
			}
		}
	}
	return overrides
}

func callSettingsList(ctx context.Context, s *Server, raw json.RawMessage) (any, *Error) {
	if rpcErr := s.authorize(ctx, "operate", "", ""); rpcErr != nil {
		return nil, rpcErr
	}
	var args struct {
		Group string `json:"group"`
	}
	if len(raw) > 0 {
		_ = strictDecode(raw, &args)
	}
	overrides := s.runtimeOverrides(ctx)
	envPath := settings.DefaultEnvFilePath(configstore.DefaultPath())
	managed, _ := settings.ReadEnvFile(envPath)
	_, syncStatus := settings.DiffManagedEnv(envPath, overrides)
	fields := settings.Resolve(overrides, os.LookupEnv, managed)
	if args.Group != "" {
		filtered := make([]settings.EffectiveField, 0, len(fields))
		for _, f := range fields {
			if f.Group == args.Group {
				filtered = append(filtered, f)
			}
		}
		fields = filtered
	}
	return map[string]any{"fields": fields, "envSync": syncStatus, "count": len(fields)}, nil
}

func callSettingsGet(ctx context.Context, s *Server, raw json.RawMessage) (any, *Error) {
	if rpcErr := s.authorize(ctx, "operate", "", ""); rpcErr != nil {
		return nil, rpcErr
	}
	var args struct {
		Key string `json:"key"`
	}
	if err := strictDecode(raw, &args); err != nil || strings.TrimSpace(args.Key) == "" {
		return nil, toolError(nil, CodeInvalidParams, "key is required", "invalid_params")
	}
	overrides := s.runtimeOverrides(ctx)
	envPath := settings.DefaultEnvFilePath(configstore.DefaultPath())
	managed, _ := settings.ReadEnvFile(envPath)
	for _, f := range settings.Resolve(overrides, os.LookupEnv, managed) {
		if f.Key == args.Key {
			return f, nil
		}
	}
	return nil, notFound("setting")
}

func callSettingsProposeSet(ctx context.Context, s *Server, raw json.RawMessage) (any, *Error) {
	if rpcErr := s.authorize(ctx, "operate", "", ""); rpcErr != nil {
		return nil, rpcErr
	}
	var args struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	}
	if err := strictDecode(raw, &args); err != nil || strings.TrimSpace(args.Key) == "" {
		return nil, toolError(nil, CodeInvalidParams, "key and value are required", "invalid_params")
	}
	schema, ok := settings.Lookup(args.Key)
	if !ok {
		return nil, notFound("setting")
	}
	if err := settings.ValidateValue(schema, args.Value); err != nil {
		return nil, toolError(nil, CodeInvalidParams, err.Error(), "invalid_value")
	}
	preview := map[string]any{
		"dryRun":          true,
		"key":             args.Key,
		"envVar":          schema.EnvVar,
		"secret":          schema.Secret,
		"restartRequired": !schema.HotReload,
		"valid":           true,
	}
	if !schema.Secret {
		preview["proposedValue"] = args.Value
	}
	return preview, nil
}

func callSettingsApply(ctx context.Context, s *Server, raw json.RawMessage) (any, *Error) {
	if rpcErr := s.authorize(ctx, "operate", "", ""); rpcErr != nil {
		return nil, rpcErr
	}
	if s.cfg.Authorize == nil && !s.cfg.AllowWrites {
		return nil, writeDisabledErr()
	}
	var args struct {
		Key     string `json:"key"`
		Value   string `json:"value"`
		Confirm bool   `json:"confirm"`
	}
	if err := strictDecode(raw, &args); err != nil || strings.TrimSpace(args.Key) == "" {
		return nil, toolError(nil, CodeInvalidParams, "key and value are required", "invalid_params")
	}
	schema, ok := settings.Lookup(args.Key)
	if !ok {
		return nil, notFound("setting")
	}
	if err := settings.ValidateValue(schema, args.Value); err != nil {
		return nil, toolError(nil, CodeInvalidParams, err.Error(), "invalid_value")
	}
	if !args.Confirm {
		return map[string]any{
			"applied":         false,
			"preview":         true,
			"key":             args.Key,
			"envVar":          schema.EnvVar,
			"secret":          schema.Secret,
			"restartRequired": !schema.HotReload,
			"next":            "Re-call with confirm=true to apply.",
		}, nil
	}
	rr, ok := s.cfg.Store.(store.RulesAndRuntimeStore)
	if !ok {
		return nil, toolError(nil, CodeInternalError, "configured store does not support runtime settings", "unsupported_store")
	}
	if err := rr.UpsertRuntimeSetting(ctx, &store.RuntimeSetting{
		Key: args.Key, Value: args.Value, Secret: schema.Secret, UpdatedBy: "mcp",
	}); err != nil {
		return nil, storeErr(err)
	}
	overrides := s.runtimeOverrides(ctx)
	envPath := settings.DefaultEnvFilePath(configstore.DefaultPath())
	syncStatus := settings.SyncManagedEnv(envPath, overrides)
	return map[string]any{
		"applied":         true,
		"key":             args.Key,
		"source":          settings.SourceOverride,
		"secret":          schema.Secret,
		"restartRequired": !schema.HotReload,
		"envSync":         syncStatus,
	}, nil
}

func callSettingsSync(ctx context.Context, s *Server, raw json.RawMessage) (any, *Error) {
	if rpcErr := s.authorize(ctx, "operate", "", ""); rpcErr != nil {
		return nil, rpcErr
	}
	if s.cfg.Authorize == nil && !s.cfg.AllowWrites {
		return nil, writeDisabledErr()
	}
	var args struct {
		Confirm bool `json:"confirm"`
	}
	if len(raw) > 0 {
		_ = strictDecode(raw, &args)
	}
	if !args.Confirm {
		return map[string]any{"synced": false, "preview": true, "next": "Re-call with confirm=true to reconcile DIFFOTTER_ENV_FILE."}, nil
	}
	overrides := s.runtimeOverrides(ctx)
	envPath := settings.DefaultEnvFilePath(configstore.DefaultPath())
	syncStatus := settings.SyncManagedEnv(envPath, overrides)
	return map[string]any{"synced": syncStatus.State == "synced", "envSync": syncStatus}, nil
}
