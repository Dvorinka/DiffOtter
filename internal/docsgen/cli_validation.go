package docsgen

import (
	"fmt"
	"strings"
)

// cliKnownPaths are the real CLI command paths (words after `diffotter`)
// exposed by the command handlers. Keeping this explicit means a coverage
// entry cannot cite an invented subcommand.
var cliKnownPaths = map[string]bool{
	"audit list": true, "audit export": true,
	"budget set": true, "budget show": true,
	"connect list": true, "connect create": true, "connect revoke": true,
	"deliveries list": true,
	"events watch":    true,
	"findings audits": true, "findings show": true, "findings triage": true,
	"installations list": true, "installations repositories": true, "installations show": true,
	"local refresh":        true,
	"notes update":         true,
	"pilot server-compare": true,
	"policy analyzers":     true, "policy apply-suggestions": true, "policy explain": true,
	"policy learnings create": true, "policy learnings list": true, "policy learnings update": true,
	"policy suggestions": true, "policy validate": true,
	"providers add": true, "providers list": true, "providers models": true,
	"providers order": true, "providers presets": true, "providers remove": true, "providers test": true,
	"rules learn": true, "rules list": true,
	"repos delete-data": true, "repos export": true, "repos list": true, "repos posture": true,
	"repos pull": true, "repos pulls": true, "repos set": true, "repos show": true,
	"retention prune": true,
	"review server":   true, "review store": true,
	"runs ask": true, "runs export": true, "runs findings": true, "runs ignore-check": true,
	"runs list": true, "runs publish-intents": true, "runs publish-preview": true, "runs publish": true,
	"runs recreate": true, "runs rerun-checks": true, "runs show": true,
	"server health": true, "server meta": true, "server metrics": true, "server readyz": true, "server sovereignty": true,
	"settings diff": true, "settings get": true, "settings list": true, "settings schema": true,
	"settings set": true, "settings sync": true, "settings unset": true,
	"settings studio delete": true, "settings studio preview": true, "settings studio set": true, "settings studio show": true,
	"setup remote get": true, "setup remote set": true, "setup remote verify": true,
	"snapshots diff": true, "snapshots file-reviews": true, "snapshots mark": true, "snapshots note": true,
	"snapshots notes": true, "snapshots show": true, "snapshots since": true, "snapshots summary": true,
	"stack": true, "stats": true,
	"whoami":            true,
	"workspace cockpit": true, "workspace digest": true, "workspace posture": true, "workspace queue": true,
	"workspace queue-views create": true, "workspace queue-views delete": true, "workspace queue-views list": true,
	"workspace retention set": true, "workspace retention show": true, "workspace retention prune": true,
	"workspace usage": true,
}

// cliYesPaths are commands that actually expose the destructive `--yes` flag.
var cliYesPaths = map[string]bool{
	"connect revoke": true, "policy apply-suggestions": true, "policy learnings update": true,
	"providers remove": true, "repos delete-data": true, "repos set": true, "runs publish": true,
	"settings studio delete": true, "settings studio set": true, "settings unset": true, "setup remote set": true,
	"workspace queue-views delete": true, "workspace retention set": true, "workspace retention prune": true,
}

var cliValueFlags = map[string]bool{
	"--confirm": true, "--older-than": true, "--server": true, "--api-url": true,
	"--profile": true, "--workspace": true, "--dsn": true, "--config": true, "--format": true, "--days": true,
}

// ValidateCLICommand checks that a coverage CLI string names a real command
// path and only uses flags that command accepts.
func ValidateCLICommand(command string) error {
	fields := strings.Fields(strings.TrimSpace(command))
	if len(fields) < 2 || fields[0] != "diffotter" {
		return fmt.Errorf("CLI command %q must start with `diffotter `", command)
	}
	var pathParts []string
	flags := map[string]bool{}
	for i := 1; i < len(fields); i++ {
		tok := fields[i]
		if !strings.HasPrefix(tok, "--") {
			if len(flags) > 0 {
				return fmt.Errorf("CLI command %q has a positional token after flags", command)
			}
			pathParts = append(pathParts, tok)
			continue
		}
		name, _, hasInline := strings.Cut(tok, "=")
		if !strings.HasPrefix(name, "--") || len(name) < 3 {
			return fmt.Errorf("CLI command %q has an invalid flag %q", command, tok)
		}
		flags[name] = true
		if !hasInline && cliValueFlags[name] {
			if i+1 >= len(fields) || strings.HasPrefix(fields[i+1], "--") {
				return fmt.Errorf("CLI command %q flag %s is missing its value", command, name)
			}
			i++
		}
	}
	pathKey := strings.Join(pathParts, " ")
	if len(pathParts) == 0 || !cliKnownPaths[pathKey] {
		return fmt.Errorf("CLI command %q is not a real command path", command)
	}
	for flag := range flags {
		if flag == "--yes" {
			if !cliYesPaths[pathKey] {
				return fmt.Errorf("CLI command %q uses unsupported flag --yes for %s", command, pathKey)
			}
			continue
		}
		if flag == "--confirm" {
			if pathKey != "repos delete-data" {
				return fmt.Errorf("CLI command %q uses unsupported flag --confirm for %s", command, pathKey)
			}
			continue
		}
		if pathKey == "retention prune" {
			switch flag {
			case "--dsn", "--config", "--older-than", "--apply", "--format":
				continue
			}
			return fmt.Errorf("CLI command %q uses unsupported flag %s for %s", command, flag, pathKey)
		}
		switch flag {
		case "--dry-run", "--json", "--profile", "--server", "--api-url", "--workspace", "--older-than":
			continue
		default:
			return fmt.Errorf("CLI command %q uses unsupported flag %s for %s", command, flag, pathKey)
		}
	}
	return nil
}
