package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

// streamEvents streams workspace invalidation events from GET /v1/events/stream.
func streamEvents(api *apiRemote, interval time.Duration, maxEvents int, timeout time.Duration, jsonOut bool, stdout, stderr io.Writer) int {
	_ = interval
	ctx := context.Background()
	var cancel context.CancelFunc
	if timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	} else {
		ctx, cancel = context.WithCancel(ctx)
		defer cancel()
	}
	u := strings.TrimRight(api.base, "/") + "/v1/events/stream"
	if api.workspace != "" {
		u += "?workspace=" + url.QueryEscape(api.workspace)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return remoteError(stderr, "events watch", err)
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Cache-Control", "no-cache")
	if api.token != "" {
		req.Header.Set("Authorization", "Bearer "+api.token)
	}
	client := remoteHTTPClient()
	client.Timeout = 0
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return 0
		}
		return remoteError(stderr, "events watch", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 32*1024))
		return remoteError(stderr, "events watch", apiStatusError(resp.StatusCode, raw, api.token))
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 4096), 256*1024)
	count := 0
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") || strings.HasPrefix(line, "event:") || strings.HasPrefix(line, "id:") || strings.HasPrefix(line, "retry:") {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		count++
		if jsonOut {
			if json.Valid([]byte(payload)) {
				write(stdout, payload)
			} else {
				raw, _ := json.Marshal(map[string]any{"event": payload})
				write(stdout, string(raw))
			}
		} else {
			write(stdout, "event: "+payload)
		}
		if maxEvents > 0 && count >= maxEvents {
			return 0
		}
	}
	if err := scanner.Err(); err != nil && !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) {
		return remoteError(stderr, "events watch", err)
	}
	return 0
}

func watchRun(api *apiRemote, runID string, maxEvents int, timeout time.Duration, jsonOut bool, stdout, stderr io.Writer) int {
	deadline := time.Time{}
	if timeout > 0 {
		deadline = time.Now().Add(timeout)
	}
	lastState := ""
	lastVerdict := ""
	count := 0
	for {
		var run map[string]any
		if err := api.getJSON("/v1/runs/"+url.PathEscape(runID), nil, &run); err != nil {
			return remoteError(stderr, "runs watch", err)
		}
		state, _ := run["state"].(string)
		verdict, _ := run["verdict"].(string)
		if lastState == "" || state != lastState || verdict != lastVerdict {
			lastState, lastVerdict = state, verdict
			count++
			if jsonOut {
				// Emit the bounded transition fields with stable names.
				raw, _ := json.Marshal(map[string]any{"runId": runID, "state": state, "verdict": verdict, "at": time.Now().UTC().Format(time.RFC3339)})
				write(stdout, string(raw))
			} else {
				write(stdout, fmt.Sprintf("run=%s state=%s verdict=%s", runID, state, verdict))
			}
			switch state {
			case "completed", "incomplete", "failed", "canceled", "superseded":
				return 0
			}
			if maxEvents > 0 && count >= maxEvents {
				return 0
			}
		}
		if !deadline.IsZero() && time.Now().After(deadline) {
			return 0
		}
		time.Sleep(time.Second)
	}
}

func runLocalReview(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("local review", flag.ContinueOnError)
	fs.SetOutput(stderr)
	c := addRemoteFlags(fs)
	staged := fs.Bool("staged", false, "")
	baseRef := fs.String("base", "", "")
	repo := fs.String("repo", "local/diff", "")
	fs.StringVar(repo, "repository", "local/diff", "")
	head := fs.String("head", "", "")
	patchFile := fs.String("patch-file", "", "")
	policyFile := fs.String("policy-file", "", "")
	usage := func(w io.Writer) {
		write(w, "Usage: diffotter local review [--staged | --base <ref>] [--repo owner/name] [--patch-file <path>] [--policy-file <path>] [--json]")
		write(w, "Capture the local git diff (or read --patch-file), run the offline deterministic review on the server and store snapshot/run/findings via POST /v1/reviews. Requires review write capability.")
	}
	api, code := connectFromFlags(fs, c, args, stderr, usage)
	if api == nil {
		return code
	}
	var patchText string
	if strings.TrimSpace(*patchFile) != "" {
		raw, err := readJSONFile(*patchFile, 1024*1024)
		if err != nil {
			// readJSONFile error message says JSON; use generic read
			data, rerr := readRawFile(*patchFile, 1024*1024)
			if rerr != nil {
				return remoteError(stderr, "local review", rerr)
			}
			raw = string(data)
		}
		patchText = raw
	} else {
		if *staged && strings.TrimSpace(*baseRef) != "" {
			write(stderr, "diffotter: --staged and --base are mutually exclusive")
			return 2
		}
		mode := snapshot.ModeWorkingTree
		if *staged {
			mode = snapshot.ModeStaged
		} else if strings.TrimSpace(*baseRef) != "" {
			mode = snapshot.ModeBase
		}
		snap, err := snapshot.Capture(snapshot.Options{Mode: mode, BaseRef: strings.TrimSpace(*baseRef)})
		if err != nil {
			return remoteError(stderr, "local review capture", err)
		}
		if len(snap.Patch) == 0 {
			write(stderr, "diffotter: no local changes to review")
			return 2
		}
		patchText = string(snap.Patch)
		if strings.TrimSpace(*head) == "" && strings.TrimSpace(snap.Head) != "" {
			*head = snap.Head
		}
	}
	if strings.TrimSpace(patchText) == "" {
		write(stderr, "diffotter: patch is empty")
		return 2
	}
	body := map[string]any{"patch": patchText, "repository": strings.TrimSpace(*repo)}
	if strings.TrimSpace(*head) != "" {
		body["head"] = strings.TrimSpace(*head)
	}
	if strings.TrimSpace(*baseRef) != "" {
		body["base"] = strings.TrimSpace(*baseRef)
	}
	if strings.TrimSpace(*policyFile) != "" {
		raw, err := readJSONFile(*policyFile, 512*1024)
		if err != nil {
			return remoteError(stderr, "local review", err)
		}
		body["policyJson"] = raw
	}
	var out map[string]any
	if err := api.doJSON(http.MethodPost, "/v1/reviews", nil, body, &out); err != nil {
		return remoteError(stderr, "local review", err)
	}
	if c.jsonOut {
		return printJSONOut(stdout, out)
	}
	write(stdout, fmt.Sprintf("run=%v snapshot=%v repository=%v state=%v verdict=%v findings=%v",
		out["runId"], out["snapshotId"], out["repository"], out["state"], out["verdict"], out["findingCount"]))
	if findings, ok := out["findings"].([]any); ok {
		for _, raw := range findings {
			f, _ := raw.(map[string]any)
			write(stdout, fmt.Sprintf("  finding id=%v severity=%v category=%v message=%v", f["id"], f["severity"], f["category"], f["message"]))
		}
	}
	return 0
}

func readRawFile(path string, max int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > max {
		return nil, fmt.Errorf("%s exceeds %d bytes", path, max)
	}
	return raw, nil
}

func runReviewRemote(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		write(stderr, "Usage: diffotter review <server|store> [options]")
		return 2
	}
	verb := args[0]
	fs := flag.NewFlagSet("review "+verb, flag.ContinueOnError)
	fs.SetOutput(stderr)
	c := addRemoteFlags(fs)
	file := fs.String("file", "", "")
	repo := fs.String("repo", "local/diff", "")
	fs.StringVar(repo, "repository", "local/diff", "")
	staged := fs.Bool("staged", false, "")
	baseRef := fs.String("base", "", "")
	policyFile := fs.String("policy-file", "", "")
	usage := func(w io.Writer) {
		write(w, "Usage: diffotter review <server|store> [--file <patch>] [--repo owner/name] [--json]")
		write(w, "  server  Preview a patch via POST /v1/review/patch (stateless deterministic analysis).")
		write(w, "  store   Capture local git diff (or --file) and store a review via POST /v1/reviews; --staged/--base select scope.")
	}
	api, code := connectFromFlags(fs, c, args[1:], stderr, usage)
	if api == nil {
		return code
	}
	var patchText string
	if strings.TrimSpace(*file) != "" {
		data, err := readRawFile(*file, 1024*1024)
		if err != nil {
			return remoteError(stderr, "review "+verb, err)
		}
		patchText = string(data)
	} else if verb == "store" {
		mode := snapshot.ModeWorkingTree
		if *staged {
			mode = snapshot.ModeStaged
		} else if strings.TrimSpace(*baseRef) != "" {
			mode = snapshot.ModeBase
		}
		snap, err := snapshot.Capture(snapshot.Options{Mode: mode, BaseRef: strings.TrimSpace(*baseRef)})
		if err != nil {
			return remoteError(stderr, "review store capture", err)
		}
		patchText = string(snap.Patch)
	} else {
		write(stderr, "diffotter: review server requires --file <patch>")
		return 2
	}
	if strings.TrimSpace(patchText) == "" {
		write(stderr, "diffotter: patch is empty")
		return 2
	}
	var body map[string]any
	if strings.TrimSpace(*policyFile) != "" {
		raw, err := readJSONFile(*policyFile, 512*1024)
		if err != nil {
			return remoteError(stderr, "review "+verb, err)
		}
		body = map[string]any{"patch": patchText, "policyJson": raw}
	} else {
		body = map[string]any{"patch": patchText}
	}
	path := "/v1/review/patch"
	if verb == "store" {
		path = "/v1/reviews"
		body["repository"] = strings.TrimSpace(*repo)
	}
	var out any
	if err := api.doJSON(http.MethodPost, path, nil, body, &out); err != nil {
		return remoteError(stderr, "review "+verb, err)
	}
	return emitRemote(stdout, c.jsonOut, out, nil)
}

func runInstallationsRemote(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		write(stderr, "Usage: diffotter installations <list|show|repositories> [options]")
		return 2
	}
	verb := args[0]
	fs := flag.NewFlagSet("installations "+verb, flag.ContinueOnError)
	fs.SetOutput(stderr)
	c := addRemoteFlags(fs)
	usage := func(w io.Writer) {
		write(w, "Usage: diffotter installations <list|show|repositories> [id] [--json]")
		write(w, "  list         List installations with repository/review health (HTTP API; use `diffotter installations --dsn <dsn>` for DB-only).")
		write(w, "  show <id>    Get one installation.")
		write(w, "  repositories <id>  List one installation's repositories.")
	}
	api, code := connectFromFlags(fs, c, args[1:], stderr, usage)
	if api == nil {
		return code
	}
	switch verb {
	case "list":
		var out any
		if err := api.getJSON("/v1/installations", nil, &out); err != nil {
			return remoteError(stderr, "installations list", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "show", "repositories":
		if fs.NArg() != 1 {
			usage(stderr)
			return 2
		}
		path := "/v1/installations/" + url.PathEscape(fs.Arg(0))
		if verb == "repositories" {
			path += "/repositories"
		}
		var out any
		if err := api.getJSON(path, nil, &out); err != nil {
			return remoteError(stderr, "installations "+verb, err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	default:
		printf(stderr, "diffotter: unknown installations subcommand %q\n", verb)
		return 2
	}
}

func runDeliveriesRemote(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "list" {
		write(stderr, "Usage: diffotter deliveries list [--json]")
		return 2
	}
	fs := flag.NewFlagSet("deliveries list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	c := addRemoteFlags(fs)
	api, code := connectFromFlags(fs, c, args[1:], stderr, func(w io.Writer) {
		write(w, "Usage: diffotter deliveries list [--json] [--profile <name>]")
		write(w, "List stored webhook deliveries (operate capability) via GET /v1/deliveries.")
	})
	if api == nil {
		return code
	}
	var out any
	if err := api.getJSON("/v1/deliveries", nil, &out); err != nil {
		return remoteError(stderr, "deliveries list", err)
	}
	return emitRemote(stdout, c.jsonOut, out, nil)
}
