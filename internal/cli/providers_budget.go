package cli

import (
	"flag"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
)

func printProvidersUsage(w io.Writer) {
	write(w,
		"Usage: diffotter providers <list|presets|add|test|order|remove|models> [options]",
		"",
		"Manage AI review providers, fallback ordering, connection tests, and model prices.",
		"API keys are read only via --api-key-stdin (never as positional args).",
	)
}

func runProviders(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		printProvidersUsage(stdout)
		return 0
	}
	verb := args[0]
	fs := flag.NewFlagSet("providers "+verb, flag.ContinueOnError)
	fs.SetOutput(stderr)
	c := addRemoteFlags(fs)
	var name, protocol, baseURL, model string
	var apiKeyStdin, freeOnly, allowPrivate bool
	fs.StringVar(&name, "name", "", "")
	fs.StringVar(&protocol, "protocol", "openai_chat", "")
	fs.StringVar(&baseURL, "url", "", "")
	fs.StringVar(&model, "model", "", "")
	fs.BoolVar(&apiKeyStdin, "api-key-stdin", false, "")
	fs.BoolVar(&freeOnly, "free-only", false, "")
	fs.BoolVar(&allowPrivate, "allow-private-http", false, "")
	api, code := connectFromFlags(fs, c, args[1:], stderr, printProvidersUsage)
	if api == nil {
		return code
	}
	pos := fs.Args()

	readKey := func() string {
		if !apiKeyStdin {
			return ""
		}
		raw, _ := io.ReadAll(io.LimitReader(os.Stdin, 4096))
		return strings.TrimSpace(string(raw))
	}

	switch verb {
	case "list":
		var out any
		if err := api.getJSON("/v1/providers", nil, &out); err != nil {
			return remoteError(stderr, "providers list", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "presets":
		var out any
		if err := api.getJSON("/v1/providers/presets", nil, &out); err != nil {
			return remoteError(stderr, "providers presets", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "add":
		if strings.TrimSpace(name) == "" {
			write(stderr, "diffotter: providers add requires --name")
			return 2
		}
		body := map[string]any{
			"name":             name,
			"protocol":         protocol,
			"baseUrl":          baseURL,
			"apiKey":           readKey(),
			"freeOnly":         freeOnly,
			"allowPrivateHttp": allowPrivate,
			"enabled":          true,
		}
		var out any
		if err := api.doJSON(http.MethodPost, "/v1/providers", nil, body, &out); err != nil {
			return remoteError(stderr, "providers add", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "test":
		body := map[string]any{
			"protocol":         protocol,
			"baseUrl":          baseURL,
			"apiKey":           readKey(),
			"model":            model,
			"allowPrivateHttp": allowPrivate,
		}
		var out any
		if err := api.doJSON(http.MethodPost, "/v1/providers/test", nil, body, &out); err != nil {
			return remoteError(stderr, "providers test", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "order":
		if len(pos) == 0 {
			write(stderr, "Usage: diffotter providers order <id1> <id2> ...")
			return 2
		}
		var out any
		if err := api.doJSON(http.MethodPut, "/v1/providers/order", nil, map[string]any{"orderedIds": pos}, &out); err != nil {
			return remoteError(stderr, "providers order", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "remove":
		if len(pos) != 1 || !c.yes {
			write(stderr, "Usage: diffotter providers remove <providerId> --yes")
			return 2
		}
		if err := api.doJSON(http.MethodDelete, "/v1/providers/"+url.PathEscape(pos[0]), nil, nil, nil); err != nil {
			return remoteError(stderr, "providers remove", err)
		}
		return emitRemote(stdout, c.jsonOut, map[string]any{"removed": pos[0]}, nil)
	case "models":
		if len(pos) != 1 {
			write(stderr, "Usage: diffotter providers models <providerId>")
			return 2
		}
		var out any
		if err := api.getJSON("/v1/providers/"+url.PathEscape(pos[0])+"/models", nil, &out); err != nil {
			return remoteError(stderr, "providers models", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	default:
		printProvidersUsage(stderr)
		return 2
	}
}

func printBudgetUsage(w io.Writer) {
	write(w,
		"Usage: diffotter budget <show|set> [options]",
		"",
		"Subcommands:",
		"  show                  Show workspace and per-repository spend budgets",
		"  set [options]         Set --monthly, --per-pr, --warn-percent, --action, --project",
	)
}

func runBudget(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		printBudgetUsage(stdout)
		return 0
	}
	verb := args[0]
	fs := flag.NewFlagSet("budget "+verb, flag.ContinueOnError)
	fs.SetOutput(stderr)
	c := addRemoteFlags(fs)
	var monthly, perPR float64
	var warnPct int
	var action, project string
	fs.Float64Var(&monthly, "monthly", 0, "")
	fs.Float64Var(&perPR, "per-pr", 0, "")
	fs.IntVar(&warnPct, "warn-percent", 80, "")
	fs.StringVar(&action, "action", "free_or_local", "")
	fs.StringVar(&project, "project", "", "")
	api, code := connectFromFlags(fs, c, args[1:], stderr, printBudgetUsage)
	if api == nil {
		return code
	}
	switch verb {
	case "show":
		var out any
		if err := api.getJSON("/v1/budgets", nil, &out); err != nil {
			return remoteError(stderr, "budget show", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "set":
		body := map[string]any{
			"repositoryId":   project,
			"warnPercent":    warnPct,
			"exceededAction": action,
			"enabled":        true,
		}
		if monthly > 0 {
			body["monthlyLimitUsd"] = monthly
		}
		if perPR > 0 {
			body["perPrLimitUsd"] = perPR
		}
		var out any
		if err := api.doJSON(http.MethodPut, "/v1/budgets", nil, body, &out); err != nil {
			return remoteError(stderr, "budget set", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	default:
		printBudgetUsage(stderr)
		return 2
	}
}
