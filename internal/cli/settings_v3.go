package cli

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/settings"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

func printSettingsUsage(w io.Writer) {
	write(w,
		"Usage: diffotter settings <subcommand> [options]",
		"",
		"Subcommands:",
		"  schema                 Print the canonical typed settings schema",
		"  list [--group <g>]     Show effective settings, sources, and ENV sync status",
		"  get <key>              Show one setting's effective value and source",
		"  set <key> [<value>]    Persist a runtime override (secrets via --value-stdin)",
		"  unset <key>            Clear a runtime override so ENV/default applies",
		"  sync                   Reconcile DIFFOTTER_ENV_FILE from persisted overrides",
		"  diff                   Show drift between persisted overrides and ENV file",
		"  studio <...>           Manage Review Settings Studio overrides",
		"",
		"Remote mode: pass --api-url or --profile. Local mode: pass --dsn or use --config/DIFFOTTER_ENV_FILE.",
		"Secrets are never accepted as positional CLI arguments; use --value-stdin.",
	)
}

func runSettingsV3(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		printSettingsUsage(stdout)
		return 0
	}
	verb := args[0]
	if verb == "studio" {
		return runSettingsStudio(args[1:], stdout, stderr)
	}
	fs := flag.NewFlagSet("settings "+verb, flag.ContinueOnError)
	fs.SetOutput(stderr)
	c := addRemoteFlags(fs)
	var dsn, configPath, group string
	var valueStdin bool
	fs.StringVar(&dsn, "dsn", "", "")
	fs.StringVar(&configPath, "config", "", "")
	fs.StringVar(&group, "group", "", "")
	fs.BoolVar(&valueStdin, "value-stdin", false, "")
	if err := fs.Parse(reorderFS(args[1:], fs)); err != nil {
		if err == flag.ErrHelp {
			printSettingsUsage(stdout)
			return 0
		}
		return 2
	}
	if configPath == "" {
		configPath = configstore.DefaultPath()
	}
	envPath := settings.DefaultEnvFilePath(configPath)
	pos := fs.Args()

	if verb == "schema" {
		fields := settings.Registry()
		lines := make([]string, 0, len(fields))
		for _, f := range fields {
			if group != "" && f.Group != group {
				continue
			}
			tag := ""
			if f.BootstrapOnly {
				tag = " [bootstrap]"
			} else if !f.HotReload {
				tag = " [restart]"
			}
			if f.Secret {
				tag += " [secret]"
			}
			lines = append(lines, fmt.Sprintf("%-26s %-14s %-34s %s%s", f.Key, f.Group, f.EnvVar, f.Label, tag))
		}
		return emitRemote(stdout, c.jsonOut, map[string]any{"fields": fields, "count": len(fields)}, lines)
	}

	useRemote := c.apiURL != "" || c.server != "" || (dsn == "" && os.Getenv("DIFFOTTER_DSN") == "" && os.Getenv("DIFFOTTER_API_URL") != "")
	if useRemote {
		return runSettingsRemote(verb, pos, group, valueStdin, c, stdout, stderr)
	}

	effectiveDSN := dsn
	if effectiveDSN == "" {
		effectiveDSN = os.Getenv("DIFFOTTER_DSN")
	}
	overrides := map[string]string{}
	var pg *postgres.Store
	if effectiveDSN != "" {
		var err error
		pg, err = postgres.Open(effectiveDSN)
		if err != nil {
			printf(stderr, "diffotter: open postgres: %s\n", redactedDSNError(err, effectiveDSN))
			return 1
		}
		defer func() { _ = pg.Close() }()
		if rows, err := pg.ListRuntimeSettings(context.Background()); err == nil {
			for _, r := range rows {
				overrides[r.Key] = r.Value
			}
		}
	}

	switch verb {
	case "list":
		managed, _ := settings.ReadEnvFile(envPath)
		_, syncStatus := settings.DiffManagedEnv(envPath, overrides)
		fields := settings.Resolve(overrides, os.LookupEnv, managed)
		filtered := make([]settings.EffectiveField, 0, len(fields))
		lines := make([]string, 0, len(fields)+1)
		for _, f := range fields {
			if group != "" && f.Group != group {
				continue
			}
			filtered = append(filtered, f)
			val := f.Value
			if f.Secret {
				if f.KeySet {
					val = "set"
				} else {
					val = "(not set)"
				}
			} else if val == "" {
				val = "-"
			}
			lines = append(lines, fmt.Sprintf("%-26s %-14s %s", f.Key, f.Source, val))
		}
		lines = append(lines, "env_sync: "+syncStatus.State)
		return emitRemote(stdout, c.jsonOut, map[string]any{"fields": filtered, "envSync": syncStatus, "envFile": envPath}, lines)

	case "get":
		if len(pos) != 1 {
			write(stderr, "Usage: diffotter settings get <key> [--json]")
			return 2
		}
		managed, _ := settings.ReadEnvFile(envPath)
		for _, f := range settings.Resolve(overrides, os.LookupEnv, managed) {
			if f.Key == pos[0] {
				val := f.Value
				if f.Secret {
					if f.KeySet {
						val = "set"
					} else {
						val = "(not set)"
					}
				}
				return emitRemote(stdout, c.jsonOut, f, []string{
					fmt.Sprintf("%s = %s (source=%s env=%s restart=%t)", f.Key, val, f.Source, f.EnvVar, f.Restarted),
				})
			}
		}
		printf(stderr, "diffotter: unknown setting %q\n", pos[0])
		return 2

	case "set":
		if len(pos) < 1 {
			write(stderr, "Usage: diffotter settings set <key> [<value>] [--value-stdin] [--dry-run] [--yes]")
			return 2
		}
		key := pos[0]
		schema, ok := settings.Lookup(key)
		if !ok {
			printf(stderr, "diffotter: unknown setting %q\n", key)
			return 2
		}
		if schema.BootstrapOnly {
			printf(stderr, "diffotter: setting %q is bootstrap-only (ENV %s)\n", key, schema.EnvVar)
			return 2
		}
		if schema.Secret && len(pos) >= 2 && !valueStdin {
			printf(stderr, "diffotter: secret setting %q cannot be passed as a positional argument; use --value-stdin\n", key)
			return 2
		}
		var val string
		if valueStdin {
			raw, err := io.ReadAll(io.LimitReader(bufio.NewReader(os.Stdin), 16*1024))
			if err != nil {
				printf(stderr, "diffotter: read stdin: %v\n", err)
				return 1
			}
			val = strings.TrimRight(string(raw), "\r\n")
		} else if len(pos) >= 2 {
			val = pos[1]
		} else {
			write(stderr, "diffotter: value required (positional for non-secrets, or --value-stdin)")
			return 2
		}
		if err := settings.ValidateValue(schema, val); err != nil {
			printf(stderr, "diffotter: %v\n", err)
			return 2
		}
		if c.dryRun {
			return emitRemote(stdout, c.jsonOut, map[string]any{"dryRun": true, "key": key, "valid": true, "restartRequired": !schema.HotReload}, nil)
		}
		if pg == nil {
			write(stderr, "diffotter: settings set requires --dsn or --api-url")
			return 2
		}
		if err := pg.UpsertRuntimeSetting(context.Background(), &store.RuntimeSetting{
			Key: key, Value: val, Secret: schema.Secret, UpdatedBy: "cli",
		}); err != nil {
			printf(stderr, "diffotter: save setting: %v\n", err)
			return 1
		}
		overrides[key] = val
		syncStatus := settings.SyncManagedEnv(envPath, overrides)
		return emitRemote(stdout, c.jsonOut, map[string]any{
			"key": key, "source": settings.SourceOverride, "restartRequired": !schema.HotReload, "envSync": syncStatus,
		}, []string{fmt.Sprintf("Saved %s (source=override restart=%t env_sync=%s)", key, !schema.HotReload, syncStatus.State)})

	case "unset":
		if len(pos) != 1 || !c.yes {
			write(stderr, "Usage: diffotter settings unset <key> --yes")
			return 2
		}
		if pg == nil {
			write(stderr, "diffotter: settings unset requires --dsn or --api-url")
			return 2
		}
		key := pos[0]
		if err := pg.DeleteRuntimeSetting(context.Background(), key); err != nil {
			printf(stderr, "diffotter: unset %s: %v\n", key, err)
			return 1
		}
		delete(overrides, key)
		syncStatus := settings.SyncManagedEnv(envPath, overrides)
		return emitRemote(stdout, c.jsonOut, map[string]any{"unset": key, "envSync": syncStatus}, nil)

	case "sync":
		syncStatus := settings.SyncManagedEnv(envPath, overrides)
		return emitRemote(stdout, c.jsonOut, map[string]any{"envSync": syncStatus, "envFile": envPath}, []string{
			fmt.Sprintf("env_sync: %s (%s)", syncStatus.State, syncStatus.Path),
		})

	case "diff":
		drift, syncStatus := settings.DiffManagedEnv(envPath, overrides)
		if drift == nil {
			drift = []settings.DriftEntry{}
		}
		lines := []string{fmt.Sprintf("No drift (%s)", syncStatus.State)}
		if len(drift) > 0 {
			lines = make([]string, 0, len(drift))
			for _, d := range drift {
				lines = append(lines, fmt.Sprintf("%-18s %-26s %s", d.Kind, d.Key, d.EnvVar))
			}
		}
		return emitRemote(stdout, c.jsonOut, map[string]any{"drift": drift, "envSync": syncStatus, "count": len(drift)}, lines)

	default:
		printf(stderr, "diffotter: unknown settings subcommand %q\n", verb)
		printSettingsUsage(stderr)
		return 2
	}
}

func runSettingsRemote(verb string, pos []string, group string, valueStdin bool, c *remoteCommon, stdout, stderr io.Writer) int {
	api, err := c.connect()
	if err != nil {
		return remoteError(stderr, "settings "+verb, err)
	}
	switch verb {
	case "list":
		var out map[string]any
		if err := api.getJSON("/v1/settings/runtime", nil, &out); err != nil {
			return remoteError(stderr, "settings list", err)
		}
		if group != "" {
			if raw, ok := out["fields"].([]any); ok {
				filtered := []any{}
				for _, item := range raw {
					if m, ok := item.(map[string]any); ok && m["group"] == group {
						filtered = append(filtered, m)
					}
				}
				out["fields"] = filtered
			}
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "get":
		if len(pos) != 1 {
			write(stderr, "Usage: diffotter settings get <key> --api-url <url>")
			return 2
		}
		var out struct {
			Fields []settings.EffectiveField `json:"fields"`
		}
		if err := api.getJSON("/v1/settings/runtime", nil, &out); err != nil {
			return remoteError(stderr, "settings get", err)
		}
		for _, f := range out.Fields {
			if f.Key == pos[0] {
				return emitRemote(stdout, c.jsonOut, f, nil)
			}
		}
		printf(stderr, "diffotter: unknown setting %q\n", pos[0])
		return 2
	case "set":
		if len(pos) < 1 {
			write(stderr, "Usage: diffotter settings set <key> [<value>] [--value-stdin] [--dry-run] [--yes]")
			return 2
		}
		key := pos[0]
		schema, ok := settings.Lookup(key)
		if !ok {
			printf(stderr, "diffotter: unknown setting %q\n", key)
			return 2
		}
		if schema.BootstrapOnly {
			printf(stderr, "diffotter: setting %q is bootstrap-only\n", key)
			return 2
		}
		if schema.Secret && len(pos) >= 2 && !valueStdin {
			printf(stderr, "diffotter: secret setting %q cannot be passed as a positional argument; use --value-stdin\n", key)
			return 2
		}
		val := ""
		if valueStdin {
			raw, err := io.ReadAll(io.LimitReader(os.Stdin, 16*1024))
			if err != nil {
				return remoteError(stderr, "settings set", err)
			}
			val = strings.TrimRight(string(raw), "\r\n")
		} else if len(pos) >= 2 {
			val = pos[1]
		} else {
			write(stderr, "diffotter: value required (or --value-stdin)")
			return 2
		}
		body := map[string]any{"values": map[string]string{key: val}, "dryRun": c.dryRun}
		var out any
		if err := api.doJSON(http.MethodPatch, "/v1/settings/runtime", nil, body, &out); err != nil {
			return remoteError(stderr, "settings set", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "unset":
		if len(pos) != 1 || !c.yes {
			write(stderr, "Usage: diffotter settings unset <key> --yes --api-url <url>")
			return 2
		}
		var out any
		if err := api.doJSON(http.MethodDelete, "/v1/settings/runtime/"+url.PathEscape(pos[0]), nil, nil, &out); err != nil {
			return remoteError(stderr, "settings unset", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "sync":
		var out any
		if err := api.doJSON(http.MethodPost, "/v1/settings/runtime/sync", nil, nil, &out); err != nil {
			return remoteError(stderr, "settings sync", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "diff":
		var out any
		if err := api.getJSON("/v1/settings/runtime/diff", nil, &out); err != nil {
			return remoteError(stderr, "settings diff", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	default:
		printf(stderr, "diffotter: unknown settings subcommand %q\n", verb)
		return 2
	}
}
