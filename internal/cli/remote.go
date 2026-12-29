package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// --- remote HTTP client ---

type remoteCommon struct {
	jsonOut   bool
	dryRun    bool
	yes       bool
	profile   string
	server    string
	apiURL    string
	workspace string
}

func addRemoteFlags(fs *flag.FlagSet) *remoteCommon {
	c := &remoteCommon{}
	fs.BoolVar(&c.jsonOut, "json", false, "Machine-readable JSON output with stable field names.")
	fs.BoolVar(&c.dryRun, "dry-run", false, "Preview the change without applying it where meaningful.")
	fs.BoolVar(&c.yes, "yes", false, "Confirm a destructive or risky action.")
	fs.StringVar(&c.profile, "profile", "", "Server profile name (default: current profile).")
	fs.StringVar(&c.server, "server", "", "Server base URL override (default: profile or DIFFOTTER_API_URL).")
	fs.StringVar(&c.apiURL, "api-url", "", "Alias for --server.")
	fs.StringVar(&c.workspace, "workspace", "", "Workspace ID or name override.")
	return c
}

func reorderFS(args []string, fs *flag.FlagSet) []string {
	valueFlags := map[string]bool{}
	fs.VisitAll(func(f *flag.Flag) {
		if _, ok := f.Value.(interface{ IsBoolFlag() bool }); !ok {
			valueFlags[f.Name] = true
		}
	})
	return reorderFlagArgs(args, valueFlags)
}

func (c *remoteCommon) connect() (*apiRemote, error) {
	srv := strings.TrimSpace(c.server)
	if srv == "" {
		srv = strings.TrimSpace(c.apiURL)
	}
	conn, err := resolveRemoteConnection(srv, c.workspace, c.profile)
	if err != nil {
		return nil, err
	}
	return &apiRemote{base: conn.Server, token: conn.Token, workspace: conn.Workspace, client: remoteHTTPClient()}, nil
}

type apiRemote struct {
	base      string
	token     string
	workspace string
	client    *http.Client
}

type apiResult struct {
	status int
	body   []byte
	header http.Header
}

func (a *apiRemote) request(method, path string, query url.Values, body any) (*apiResult, error) {
	if query == nil {
		query = url.Values{}
	}
	if a.workspace != "" && query.Get("workspace") == "" && !strings.HasPrefix(path, "/v1/health") && path != "/v1/readyz" && path != "/v1/meta" {
		query.Set("workspace", a.workspace)
	}
	u := strings.TrimRight(a.base, "/") + path
	if enc := query.Encode(); enc != "" {
		u += "?" + enc
	}
	var reader io.Reader
	if body != nil {
		switch v := body.(type) {
		case []byte:
			reader = bytes.NewReader(v)
		case string:
			reader = strings.NewReader(v)
		default:
			raw, err := json.Marshal(v)
			if err != nil {
				return nil, fmt.Errorf("encode request body: %w", err)
			}
			reader = bytes.NewReader(raw)
		}
	}
	req, err := http.NewRequest(method, u, reader)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	if a.token != "" {
		req.Header.Set("Authorization", "Bearer "+a.token)
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cannot reach %s: %w", a.base, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	res := &apiResult{status: resp.StatusCode, body: raw, header: resp.Header}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return res, apiStatusError(resp.StatusCode, raw, a.token)
	}
	return res, nil
}

func apiStatusError(status int, body []byte, token string) error {
	detail := ""
	var prob struct {
		Detail string   `json:"detail"`
		Title  string   `json:"title"`
		Errors []string `json:"errors"`
	}
	if json.Unmarshal(body, &prob) == nil {
		if prob.Detail != "" {
			detail = prob.Detail
		} else if len(prob.Errors) > 0 {
			detail = strings.Join(prob.Errors, "; ")
		}
	}
	detail = strings.TrimSpace(detail)
	if detail == "" {
		detail = http.StatusText(status)
	}
	if token != "" && strings.Contains(detail, token) {
		detail = strings.ReplaceAll(detail, token, "[redacted]")
	}
	switch status {
	case http.StatusUnauthorized:
		return fmt.Errorf("HTTP 401: %s (run `diffotter login --server <url>` or set DIFFOTTER_API_TOKEN)", detail)
	case http.StatusForbidden:
		return fmt.Errorf("HTTP 403: %s (token lacks capability or workspace scope; create a token with the needed capability on the Connect page)", detail)
	case http.StatusNotFound:
		return fmt.Errorf("HTTP 404: %s (check the ID/path and workspace scope; run `diffotter doctor --format json` for connection diagnostics)", detail)
	case http.StatusConflict:
		return fmt.Errorf("HTTP 409: %s", detail)
	case http.StatusBadRequest:
		return fmt.Errorf("HTTP 400: %s", detail)
	default:
		return fmt.Errorf("HTTP %d: %s", status, detail)
	}
}

func (a *apiRemote) getJSON(path string, query url.Values, out any) error {
	res, err := a.request(http.MethodGet, path, query, nil)
	if err != nil {
		return err
	}
	return decodeRemoteJSON(res.body, out)
}

func (a *apiRemote) doJSON(method, path string, query url.Values, body any, out any) error {
	res, err := a.request(method, path, query, body)
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	if len(bytes.TrimSpace(res.body)) == 0 {
		return nil
	}
	return decodeRemoteJSON(res.body, out)
}

func decodeRemoteJSON(body []byte, out any) error {
	if out == nil {
		return nil
	}
	if ptr, ok := out.(*[]byte); ok {
		*ptr = body
		return nil
	}
	return json.Unmarshal(body, out)
}

func readJSONFile(path string, max int64) (string, error) {
	var raw []byte
	var err error
	if path == "-" {
		raw, err = io.ReadAll(io.LimitReader(os.Stdin, max+1))
	} else {
		raw, err = os.ReadFile(path)
	}
	if err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	if int64(len(raw)) > max {
		return "", fmt.Errorf("%s exceeds %d bytes", path, max)
	}
	return string(raw), nil
}

func emitRemote(stdout io.Writer, jsonOut bool, data any, textLines []string) int {
	if jsonOut || len(textLines) == 0 {
		return printJSONOut(stdout, data)
	}
	for _, line := range textLines {
		write(stdout, line)
	}
	return 0
}

func remoteError(stderr io.Writer, cmd string, err error) int {
	printf(stderr, "diffotter: %s: %v\n", cmd, err)
	return 1
}

func repoPath(full string) (owner, repo string, err error) {
	full = strings.TrimSpace(full)
	parts := strings.SplitN(full, "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", errors.New("repository must be owner/name")
	}
	return url.PathEscape(parts[0]), url.PathEscape(parts[1]), nil
}

func connectFromFlags(fs *flag.FlagSet, c *remoteCommon, args []string, stderr io.Writer, usage func(io.Writer)) (*apiRemote, int) {
	fs.Usage = func() { usage(stderr) }
	if err := fs.Parse(reorderFS(args, fs)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil, 0
		}
		return nil, 2
	}
	api, err := c.connect()
	if err != nil {
		printf(stderr, "diffotter: %v\n", err)
		return nil, 2
	}
	return api, -1
}

// --- dispatch ---

func runServer(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		write(stderr, "Usage: diffotter server <health|readyz|meta|sovereignty|metrics> [--json] [--profile <name>]")
		return 2
	}
	verb := args[0]
	switch verb {
	case "help", "-h", "--help":
		write(stdout, "Usage: diffotter server <health|readyz|meta|sovereignty|metrics> [--json] [--profile <name>]")
		return 0
	}
	fs := flag.NewFlagSet("server "+verb, flag.ContinueOnError)
	fs.SetOutput(stderr)
	c := addRemoteFlags(fs)
	api, code := connectFromFlags(fs, c, args[1:], stderr, func(w io.Writer) {
		write(w, "Usage: diffotter server <health|readyz|meta|sovereignty|metrics> [--json] [--workspace <w>]")
	})
	if api == nil {
		return code
	}
	paths := map[string]string{"health": "/v1/health", "readyz": "/v1/readyz", "meta": "/v1/meta", "sovereignty": "/v1/system/sovereignty", "metrics": "/v1/metrics"}
	path, ok := paths[verb]
	if !ok {
		printf(stderr, "diffotter: unknown server subcommand %q\n", verb)
		return 2
	}
	res, err := api.request(http.MethodGet, path, nil, nil)
	if err != nil {
		return remoteError(stderr, "server "+verb, err)
	}
	if verb == "metrics" && !c.jsonOut {
		_, _ = stdout.Write(res.body)
		return 0
	}
	var out any
	if json.Unmarshal(res.body, &out) != nil {
		out = map[string]any{"status": res.status, "content": string(res.body)}
	}
	return emitRemote(stdout, c.jsonOut, out, nil)
}

func runEvents(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "watch" {
		write(stderr, "Usage: diffotter events watch [--interval 2s] [--json] [--profile <name>]")
		return 2
	}
	fs := flag.NewFlagSet("events watch", flag.ContinueOnError)
	fs.SetOutput(stderr)
	c := addRemoteFlags(fs)
	interval := fs.Duration("interval", 2*time.Second, "")
	maxEvents := fs.Int("max", 0, "")
	timeout := fs.Duration("timeout", 0, "")
	api, code := connectFromFlags(fs, c, args[1:], stderr, func(w io.Writer) {
		write(w, "Usage: diffotter events watch [--interval <duration>] [--max <n>] [--timeout <duration>] [--json]")
		write(w, "Stream workspace invalidation events from GET /v1/events/stream until --max or --timeout. Exit 0 on stop/timeout.")
	})
	if api == nil {
		return code
	}
	return streamEvents(api, *interval, *maxEvents, *timeout, c.jsonOut, stdout, stderr)
}

func runLocal(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		write(stderr, "Usage: diffotter local <refresh|review> [options]")
		return 2
	}
	switch args[0] {
	case "refresh":
		fs := flag.NewFlagSet("local refresh", flag.ContinueOnError)
		fs.SetOutput(stderr)
		c := addRemoteFlags(fs)
		mode := fs.String("mode", "", "")
		baseRef := fs.String("base", "", "")
		api, code := connectFromFlags(fs, c, args[1:], stderr, func(w io.Writer) {
			write(w, "Usage: diffotter local refresh [--mode working_tree|staged|base] [--base <ref>] [--json]")
			write(w, "Re-capture the local checkout on a --local DiffOtter server (POST /v1/local/refresh).")
		})
		if api == nil {
			return code
		}
		body := map[string]any{}
		if strings.TrimSpace(*mode) != "" {
			body["mode"] = strings.TrimSpace(*mode)
		}
		if strings.TrimSpace(*baseRef) != "" {
			body["baseRef"] = strings.TrimSpace(*baseRef)
		}
		var out map[string]any
		if err := api.doJSON(http.MethodPost, "/v1/local/refresh", nil, body, &out); err != nil {
			return remoteError(stderr, "local refresh", err)
		}
		return emitRemote(stdout, c.jsonOut, out, []string{fmt.Sprintf("snapshot=%v run=%v mode=%v", out["snapshotId"], out["runId"], out["mode"])})
	case "review":
		return runLocalReview(args[1:], stdout, stderr)
	case "help", "-h", "--help":
		write(stdout, "Usage: diffotter local <refresh|review> [options]")
		return 0
	default:
		printf(stderr, "diffotter: unknown local subcommand %q\n", args[0])
		return 2
	}
}

func runRepos(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		write(stderr, "Usage: diffotter repos <list|show|posture|pulls|pull|set|export|delete-data> [options]")
		return 2
	}
	verb := args[0]
	rest := args[1:]
	usage := func(w io.Writer) {
		write(w, "Usage: diffotter repos <list|show|posture|pulls|pull|set|export|delete-data> [options]")
		write(w, "  list [--limit n] [--after cursor] [--before cursor] [--json]")
		write(w, "  show <owner/repo> | posture <owner/repo> | pulls <owner/repo> | pull <owner/repo> <number>")
		write(w, "  set <owner/repo> --publish-enabled true|false (--yes required, --dry-run previews)")
		write(w, "  export <owner/repo> | delete-data <owner/repo> --confirm <owner/repo> --yes")
	}
	fs := flag.NewFlagSet("repos "+verb, flag.ContinueOnError)
	fs.SetOutput(stderr)
	c := addRemoteFlags(fs)
	var limit int
	var after, before, publishEnabled, confirm string
	switch verb {
	case "list":
		fs.IntVar(&limit, "limit", 0, "")
		fs.StringVar(&after, "after", "", "")
		fs.StringVar(&before, "before", "", "")
	case "set":
		fs.StringVar(&publishEnabled, "publish-enabled", "", "")
	case "delete-data":
		fs.StringVar(&confirm, "confirm", "", "")
	}
	if verb == "help" || verb == "-h" || verb == "--help" {
		usage(stdout)
		return 0
	}
	api, code := connectFromFlags(fs, c, rest, stderr, usage)
	if api == nil {
		return code
	}
	nargs := fs.Args()
	switch verb {
	case "list":
		q := url.Values{}
		if limit > 0 {
			q.Set("limit", strconv.Itoa(limit))
		}
		if after != "" {
			q.Set("after", after)
		}
		if before != "" {
			q.Set("before", before)
		}
		var out map[string]any
		if err := api.getJSON("/v1/repos", q, &out); err != nil {
			return remoteError(stderr, "repos list", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "show", "posture", "pulls", "pull", "export":
		if len(nargs) < 1 {
			usage(stderr)
			return 2
		}
		owner, repo, err := repoPath(nargs[0])
		if err != nil {
			printf(stderr, "diffotter: %v\n", err)
			return 2
		}
		path := "/v1/repos/" + owner + "/" + repo
		q := url.Values{}
		switch verb {
		case "posture":
			path += "/security-posture"
		case "pulls":
			path += "/pulls"
		case "pull":
			if len(nargs) < 2 {
				write(stderr, "diffotter: repos pull requires <owner/repo> <pullNumber>")
				return 2
			}
			path += "/pulls/" + url.PathEscape(nargs[1])
		case "export":
			path += "/export"
		}
		var out any
		if err := api.getJSON(path, q, &out); err != nil {
			return remoteError(stderr, "repos "+verb, err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "set":
		if len(nargs) != 1 {
			usage(stderr)
			return 2
		}
		owner, repo, err := repoPath(nargs[0])
		if err != nil {
			printf(stderr, "diffotter: %v\n", err)
			return 2
		}
		if publishEnabled != "true" && publishEnabled != "false" {
			write(stderr, "diffotter: --publish-enabled must be true or false")
			return 2
		}
		body := map[string]any{"publishEnabled": publishEnabled == "true"}
		if !c.yes {
			if c.dryRun {
				return emitRemote(stdout, c.jsonOut, map[string]any{"dryRun": true, "action": "repos.set", "repository": nargs[0], "body": body}, nil)
			}
			write(stderr, "diffotter: repos set changes publishing settings: add --yes to apply or --dry-run to preview")
			return 2
		}
		var out any
		if err := api.doJSON(http.MethodPatch, "/v1/repos/"+owner+"/"+repo, nil, body, &out); err != nil {
			return remoteError(stderr, "repos set", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "delete-data":
		if len(nargs) != 1 {
			usage(stderr)
			return 2
		}
		if strings.TrimSpace(confirm) != strings.TrimSpace(nargs[0]) {
			write(stderr, "diffotter: repos delete-data requires --confirm <owner/repo> matching the repository")
			return 2
		}
		if !c.yes {
			if c.dryRun {
				return emitRemote(stdout, c.jsonOut, map[string]any{"dryRun": true, "action": "repos.delete-data", "repository": nargs[0]}, nil)
			}
			write(stderr, "diffotter: repos delete-data is destructive: add --yes to confirm or --dry-run to preview")
			return 2
		}
		owner, repo, err := repoPath(nargs[0])
		if err != nil {
			printf(stderr, "diffotter: %v\n", err)
			return 2
		}
		var out any
		if err := api.doJSON(http.MethodDelete, "/v1/repos/"+owner+"/"+repo+"/data", nil, map[string]any{"confirmRepo": nargs[0]}, &out); err != nil {
			return remoteError(stderr, "repos delete-data", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	default:
		printf(stderr, "diffotter: unknown repos subcommand %q\n", verb)
		usage(stderr)
		return 2
	}
}

func runSnapshotsRemote(args []string, stdout, stderr io.Writer) int {
	verb := args[0]
	fs := flag.NewFlagSet("snapshots "+verb, flag.ContinueOnError)
	fs.SetOutput(stderr)
	c := addRemoteFlags(fs)
	path := ""
	var reviewed bool
	var side, body, digest string
	var start, end int
	switch verb {
	case "mark":
		fs.StringVar(&path, "path", "", "")
		fs.BoolVar(&reviewed, "reviewed", true, "")
		fs.StringVar(&digest, "content-digest", "", "")
	case "note":
		fs.StringVar(&path, "path", "", "")
		fs.StringVar(&side, "side", "new", "")
		fs.IntVar(&start, "start", 1, "")
		fs.IntVar(&end, "end", 0, "")
		fs.StringVar(&body, "body", "", "")
	}
	usage := func(w io.Writer) {
		write(w, "Usage: diffotter snapshots <show|diff|summary|since|file-reviews|notes|mark|note> <snapshotId> [options]")
		write(w, "  show|diff|summary|since|file-reviews|notes <snapshotId> [--json]")
		write(w, "  mark <snapshotId> --path <p> [--reviewed=true|false] [--content-digest <d>]")
		write(w, "  note <snapshotId> --path <p> --side old|new --start <n> [--end <n>] --body <text>")
	}
	api, code := connectFromFlags(fs, c, args[1:], stderr, usage)
	if api == nil {
		return code
	}
	nargs := fs.Args()
	if len(nargs) != 1 {
		usage(stderr)
		return 2
	}
	snapID := url.PathEscape(nargs[0])
	base := "/v1/snapshots/" + snapID
	switch verb {
	case "show", "diff", "summary", "since", "file-reviews", "notes":
		suffix := map[string]string{"show": "", "diff": "/diff", "summary": "/summary", "since": "/since-last-look", "file-reviews": "/file-reviews", "notes": "/notes"}[verb]
		var out any
		if err := api.getJSON(base+suffix, nil, &out); err != nil {
			return remoteError(stderr, "snapshots "+verb, err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "mark":
		if strings.TrimSpace(path) == "" {
			write(stderr, "diffotter: snapshots mark requires --path")
			return 2
		}
		body := map[string]any{"path": path, "reviewed": reviewed, "contentDigest": digest}
		var out any
		if err := api.doJSON(http.MethodPut, base+"/file-reviews", nil, body, &out); err != nil {
			return remoteError(stderr, "snapshots mark", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "note":
		if strings.TrimSpace(path) == "" || strings.TrimSpace(body) == "" {
			write(stderr, "diffotter: snapshots note requires --path and --body")
			return 2
		}
		if end < start {
			end = start
		}
		reqBody := map[string]any{"path": path, "side": side, "startLine": start, "endLine": end, "body": body}
		var out any
		if err := api.doJSON(http.MethodPost, base+"/notes", nil, reqBody, &out); err != nil {
			return remoteError(stderr, "snapshots note", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	default:
		printf(stderr, "diffotter: unknown snapshots subcommand %q\n", verb)
		return 2
	}
}

func runNotes(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "update" {
		write(stderr, "Usage: diffotter notes update <noteId> [--body <text>] [--resolved true|false] [--json]")
		return 2
	}
	fs := flag.NewFlagSet("notes update", flag.ContinueOnError)
	fs.SetOutput(stderr)
	c := addRemoteFlags(fs)
	body := fs.String("body", "", "")
	resolved := fs.String("resolved", "", "")
	api, code := connectFromFlags(fs, c, args[1:], stderr, func(w io.Writer) {
		write(w, "Usage: diffotter notes update <noteId> [--body <text>] [--resolved true|false] [--json]")
	})
	if api == nil {
		return code
	}
	if fs.NArg() != 1 {
		write(stderr, "diffotter: notes update requires <noteId>")
		return 2
	}
	reqBody := map[string]any{}
	if strings.TrimSpace(*body) != "" {
		reqBody["body"] = *body
	}
	if *resolved != "" {
		if *resolved != "true" && *resolved != "false" {
			write(stderr, "diffotter: --resolved must be true or false")
			return 2
		}
		reqBody["resolved"] = *resolved == "true"
	}
	var out any
	if err := api.doJSON(http.MethodPatch, "/v1/notes/"+url.PathEscape(fs.Arg(0)), nil, reqBody, &out); err != nil {
		return remoteError(stderr, "notes update", err)
	}
	return emitRemote(stdout, c.jsonOut, out, nil)
}

func runRuns(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		write(stderr, "Usage: diffotter runs <list|show|findings|export|ask|publish-intents|publish-preview|publish|recreate|rerun-checks|ignore-check|watch> [options]")
		return 2
	}
	verb := args[0]
	rest := args[1:]
	usage := func(w io.Writer) {
		write(w, "Usage: diffotter runs <list|show|findings|export|ask|publish-intents|publish-preview|publish|recreate|rerun-checks|ignore-check|watch> [options]")
		write(w, "  list --snapshot <id> | show <runId> | findings <runId> | publish-intents <runId>")
		write(w, "  export <runId> [--format sarif|markdown|json|prompt|handoff] [--output <path>] [--json]")
		write(w, "  ask <runId> --question <text> | recreate <snapshotId>")
		write(w, "  publish-preview <runId> [--policy-file <path>] | publish <runId> --mode advisory_check|review_comment [--yes]")
		write(w, "  rerun-checks <runId> [--policy-file <path>] | ignore-check <runId> --check <id> --reason <text>")
		write(w, "  watch <runId> [--max n] [--timeout d] [--json]")
	}
	if verb == "help" || verb == "-h" || verb == "--help" {
		usage(stdout)
		return 0
	}
	fs := flag.NewFlagSet("runs "+verb, flag.ContinueOnError)
	fs.SetOutput(stderr)
	c := addRemoteFlags(fs)
	var snapshot, format, output, question, mode, confirmHead, checkID, reason, policyFile string
	var maxEvents int
	var timeout time.Duration
	switch verb {
	case "list":
		fs.StringVar(&snapshot, "snapshot", "", "")
	case "export":
		fs.StringVar(&format, "format", "sarif", "")
		fs.StringVar(&output, "output", "", "")
	case "ask":
		fs.StringVar(&question, "question", "", "")
	case "publish-preview":
		fs.StringVar(&policyFile, "policy-file", "", "")
	case "publish":
		fs.StringVar(&mode, "mode", "advisory_check", "")
		fs.StringVar(&confirmHead, "confirm-head", "", "")
	case "rerun-checks":
		fs.StringVar(&policyFile, "policy-file", "", "")
	case "ignore-check":
		fs.StringVar(&checkID, "check", "", "")
		fs.StringVar(&reason, "reason", "", "")
	case "watch":
		fs.IntVar(&maxEvents, "max", 0, "")
		fs.DurationVar(&timeout, "timeout", 0, "")
	}
	api, code := connectFromFlags(fs, c, rest, stderr, usage)
	if api == nil {
		return code
	}
	nargs := fs.Args()
	switch verb {
	case "list":
		if strings.TrimSpace(snapshot) == "" {
			write(stderr, "diffotter: runs list requires --snapshot <snapshotId>")
			return 2
		}
		var out any
		if err := api.getJSON("/v1/snapshots/"+url.PathEscape(snapshot)+"/runs", nil, &out); err != nil {
			return remoteError(stderr, "runs list", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "show", "findings", "publish-intents":
		if len(nargs) != 1 {
			usage(stderr)
			return 2
		}
		suffix := map[string]string{"show": "", "findings": "/findings", "publish-intents": "/publish-intents"}[verb]
		var out any
		if err := api.getJSON("/v1/runs/"+url.PathEscape(nargs[0])+suffix, nil, &out); err != nil {
			return remoteError(stderr, "runs "+verb, err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "export":
		if len(nargs) != 1 {
			usage(stderr)
			return 2
		}
		q := url.Values{}
		q.Set("format", strings.ToLower(strings.TrimSpace(format)))
		res, err := api.request(http.MethodGet, "/v1/runs/"+url.PathEscape(nargs[0])+"/export", q, nil)
		if err != nil {
			return remoteError(stderr, "runs export", err)
		}
		if strings.TrimSpace(output) != "" {
			if err := os.WriteFile(output, res.body, 0o600); err != nil {
				return remoteError(stderr, "runs export", err)
			}
			return emitRemote(stdout, c.jsonOut, map[string]any{"runId": nargs[0], "format": strings.ToLower(format), "output": output, "bytes": len(res.body)}, []string{fmt.Sprintf("wrote %d bytes to %s", len(res.body), output)})
		}
		if c.jsonOut {
			return emitRemote(stdout, true, map[string]any{"runId": nargs[0], "format": strings.ToLower(format), "content": string(res.body), "bytes": len(res.body)}, nil)
		}
		_, _ = stdout.Write(res.body)
		if len(res.body) > 0 && res.body[len(res.body)-1] != '\n' {
			_, _ = fmt.Fprintln(stdout)
		}
		return 0
	case "ask":
		if len(nargs) != 1 || strings.TrimSpace(question) == "" {
			write(stderr, "diffotter: runs ask requires <runId> --question <text>")
			return 2
		}
		var out any
		if err := api.doJSON(http.MethodPost, "/v1/runs/"+url.PathEscape(nargs[0])+"/ask", nil, map[string]any{"question": question}, &out); err != nil {
			return remoteError(stderr, "runs ask", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "recreate":
		if len(nargs) != 1 {
			usage(stderr)
			return 2
		}
		var out any
		if err := api.doJSON(http.MethodPost, "/v1/snapshots/"+url.PathEscape(nargs[0])+"/runs", nil, nil, &out); err != nil {
			return remoteError(stderr, "runs recreate", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "publish-preview":
		if len(nargs) != 1 {
			usage(stderr)
			return 2
		}
		body := map[string]any{}
		if strings.TrimSpace(policyFile) != "" {
			raw, err := readJSONFile(policyFile, 256*1024)
			if err != nil {
				return remoteError(stderr, "runs publish-preview", err)
			}
			body["policyJson"] = raw
		}
		var out any
		if err := api.doJSON(http.MethodPost, "/v1/runs/"+url.PathEscape(nargs[0])+"/publish-preview", nil, body, &out); err != nil {
			return remoteError(stderr, "runs publish-preview", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "publish":
		if len(nargs) != 1 {
			usage(stderr)
			return 2
		}
		runID := nargs[0]
		if mode != "advisory_check" && mode != "review_comment" {
			write(stderr, "diffotter: --mode must be advisory_check or review_comment")
			return 2
		}
		body := map[string]any{"mode": mode}
		if !c.yes || c.dryRun {
			// Preview through the API's deterministic preview endpoint; never publish without --yes.
			var preview map[string]any
			if err := api.doJSON(http.MethodPost, "/v1/runs/"+url.PathEscape(runID)+"/publish-preview", nil, map[string]any{}, &preview); err != nil {
				return remoteError(stderr, "runs publish preview", err)
			}
			return emitRemote(stdout, c.jsonOut, map[string]any{"confirmationRequired": true, "published": false, "mode": mode, "preview": preview, "notice": "Preview only. Re-run with --yes to publish; publishing never merges or approves."}, []string{"publish preview created (no external write); re-run with --yes to confirm"})
		}
		var run map[string]any
		if err := api.getJSON("/v1/runs/"+url.PathEscape(runID), nil, &run); err != nil {
			return remoteError(stderr, "runs publish", err)
		}
		head := strings.TrimSpace(confirmHead)
		if head == "" {
			if snapID, ok := run["snapshotId"].(string); ok && snapID != "" {
				var snap map[string]any
				if err := api.getJSON("/v1/snapshots/"+url.PathEscape(snapID), nil, &snap); err == nil {
					if h, ok := snap["head"].(string); ok {
						head = h
					}
				}
			}
		}
		body["confirmHeadSha"] = head
		var out any
		if err := api.doJSON(http.MethodPost, "/v1/runs/"+url.PathEscape(runID)+"/publish", nil, body, &out); err != nil {
			return remoteError(stderr, "runs publish", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "rerun-checks":
		if len(nargs) != 1 {
			usage(stderr)
			return 2
		}
		body := map[string]any{}
		if strings.TrimSpace(policyFile) != "" {
			raw, err := readJSONFile(policyFile, 256*1024)
			if err != nil {
				return remoteError(stderr, "runs rerun-checks", err)
			}
			body["policyJson"] = raw
		}
		var out any
		if err := api.doJSON(http.MethodPost, "/v1/runs/"+url.PathEscape(nargs[0])+"/checks/rerun", nil, body, &out); err != nil {
			return remoteError(stderr, "runs rerun-checks", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "ignore-check":
		if len(nargs) != 1 || strings.TrimSpace(checkID) == "" || strings.TrimSpace(reason) == "" {
			write(stderr, "diffotter: runs ignore-check requires <runId> --check <checkId> --reason <text>")
			return 2
		}
		var out any
		if err := api.doJSON(http.MethodPost, "/v1/runs/"+url.PathEscape(nargs[0])+"/checks/"+url.PathEscape(checkID)+"/ignore", nil, map[string]any{"reason": reason}, &out); err != nil {
			return remoteError(stderr, "runs ignore-check", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "watch":
		if len(nargs) != 1 {
			usage(stderr)
			return 2
		}
		return watchRun(api, nargs[0], maxEvents, timeout, c.jsonOut, stdout, stderr)
	default:
		printf(stderr, "diffotter: unknown runs subcommand %q\n", verb)
		usage(stderr)
		return 2
	}
}

func runFindings(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		write(stderr, "Usage: diffotter findings <show|audits|triage> [options]")
		return 2
	}
	verb := args[0]
	usage := func(w io.Writer) {
		write(w, "Usage: diffotter findings show <findingId> | audits <findingId> | triage <findingId> --disposition open|accepted|dismissed|resolved [--note <text>]")
	}
	if verb == "help" || verb == "-h" || verb == "--help" {
		usage(stdout)
		return 0
	}
	fs := flag.NewFlagSet("findings "+verb, flag.ContinueOnError)
	fs.SetOutput(stderr)
	c := addRemoteFlags(fs)
	disposition := fs.String("disposition", "", "")
	note := fs.String("note", "", "")
	expectedVersion := fs.Int("expected-version", 0, "")
	api, code := connectFromFlags(fs, c, args[1:], stderr, usage)
	if api == nil {
		return code
	}
	if fs.NArg() != 1 {
		usage(stderr)
		return 2
	}
	id := url.PathEscape(fs.Arg(0))
	switch verb {
	case "show":
		var out any
		if err := api.getJSON("/v1/findings/"+id, nil, &out); err != nil {
			return remoteError(stderr, "findings show", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "audits":
		var out any
		if err := api.getJSON("/v1/findings/"+id+"/audits", nil, &out); err != nil {
			return remoteError(stderr, "findings audits", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "triage":
		if strings.TrimSpace(*disposition) == "" {
			write(stderr, "diffotter: findings triage requires --disposition open|accepted|dismissed|resolved")
			return 2
		}
		body := map[string]any{"disposition": *disposition, "note": *note}
		if *expectedVersion > 0 {
			body["expectedVersion"] = *expectedVersion
		}
		var out any
		if err := api.doJSON(http.MethodPatch, "/v1/findings/"+id, nil, body, &out); err != nil {
			return remoteError(stderr, "findings triage", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	default:
		printf(stderr, "diffotter: unknown findings subcommand %q\n", verb)
		return 2
	}
}

func runPolicy(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		write(stderr, "Usage: diffotter policy <analyzers|validate|explain|suggestions|apply-suggestions|learnings> [options]")
		return 2
	}
	verb := args[0]
	if verb == "learnings" {
		return runPolicyLearnings(args[1:], stdout, stderr)
	}
	fs := flag.NewFlagSet("policy "+verb, flag.ContinueOnError)
	fs.SetOutput(stderr)
	c := addRemoteFlags(fs)
	file := fs.String("file", "", "")
	policyJSON := fs.String("policy-json", "", "")
	layer := fs.String("layer", "", "")
	usage := func(w io.Writer) {
		write(w, "Usage: diffotter policy <analyzers|validate|explain|suggestions|apply-suggestions> [options]")
		write(w, "  analyzers | validate --file <policy.json> | explain [--repo owner/name] [--layer <path>]")
		write(w, "  suggestions [--repo <path>] | apply-suggestions --yes (preview without --yes)")
	}
	api, code := connectFromFlags(fs, c, args[1:], stderr, usage)
	if api == nil {
		return code
	}
	switch verb {
	case "analyzers":
		var out any
		if err := api.getJSON("/v1/policy/analyzers", nil, &out); err != nil {
			return remoteError(stderr, "policy analyzers", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "validate":
		raw := strings.TrimSpace(*policyJSON)
		if raw == "" {
			if strings.TrimSpace(*file) == "" {
				write(stderr, "diffotter: policy validate requires --file <path> or --policy-json <json>")
				return 2
			}
			var err error
			raw, err = readJSONFile(*file, 128*1024)
			if err != nil {
				return remoteError(stderr, "policy validate", err)
			}
		}
		var out any
		if err := api.doJSON(http.MethodPost, "/v1/policy/validate", nil, map[string]any{"policyJson": raw}, &out); err != nil {
			return remoteError(stderr, "policy validate", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "explain":
		layers := []map[string]any{}
		if strings.TrimSpace(*file) != "" {
			raw, err := readJSONFile(*file, 128*1024)
			if err != nil {
				return remoteError(stderr, "policy explain", err)
			}
			layers = append(layers, map[string]any{"scope": "policy", "source": "file", "policyJson": raw})
		}
		if strings.TrimSpace(*layer) != "" {
			raw, err := readJSONFile(*layer, 128*1024)
			if err != nil {
				return remoteError(stderr, "policy explain", err)
			}
			layers = append(layers, map[string]any{"scope": "repository", "source": "layer", "policyJson": raw})
		}
		var out any
		if err := api.doJSON(http.MethodPost, "/v1/policy/explain", nil, map[string]any{"layers": layers}, &out); err != nil {
			return remoteError(stderr, "policy explain", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "suggestions":
		var out any
		if err := api.getJSON("/v1/policy/suggestions", nil, &out); err != nil {
			return remoteError(stderr, "policy suggestions", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "apply-suggestions":
		if !c.yes || c.dryRun {
			var preview any
			if err := api.getJSON("/v1/policy/suggestions", nil, &preview); err != nil {
				return remoteError(stderr, "policy apply-suggestions preview", err)
			}
			return emitRemote(stdout, c.jsonOut, map[string]any{"confirmationRequired": true, "preview": preview, "notice": "--yes is required to write the merged .diffotter.json policy"}, nil)
		}
		var out any
		if err := api.doJSON(http.MethodPost, "/v1/policy/suggestions/apply", nil, map[string]any{"confirm": true}, &out); err != nil {
			return remoteError(stderr, "policy apply-suggestions", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	default:
		printf(stderr, "diffotter: unknown policy subcommand %q\n", verb)
		return 2
	}
}

func runPolicyLearnings(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		write(stderr, "Usage: diffotter policy learnings <list|create|update> [options]")
		return 2
	}
	verb := args[0]
	fs := flag.NewFlagSet("policy learnings "+verb, flag.ContinueOnError)
	fs.SetOutput(stderr)
	c := addRemoteFlags(fs)
	var category, pathPattern, reason, repoID, ruleStatus string
	switch verb {
	case "create":
		fs.StringVar(&category, "category", "", "")
		fs.StringVar(&pathPattern, "path-pattern", "", "")
		fs.StringVar(&reason, "reason", "", "")
		fs.StringVar(&repoID, "repo-id", "", "")
	case "update":
		fs.StringVar(&ruleStatus, "status", "", "")
	}
	usage := func(w io.Writer) {
		write(w, "Usage: diffotter policy learnings <list|create|update> [options]")
		write(w, "  list | create --category <c> --reason <text> [--path-pattern <p>] [--repo-id <id>]")
		write(w, "  update <ruleId> --status proposed|approved|revoked [--yes]")
	}
	api, code := connectFromFlags(fs, c, args[1:], stderr, usage)
	if api == nil {
		return code
	}
	switch verb {
	case "list":
		var out any
		if err := api.getJSON("/v1/policy/learnings", nil, &out); err != nil {
			return remoteError(stderr, "policy learnings list", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "create":
		if strings.TrimSpace(category) == "" || strings.TrimSpace(reason) == "" {
			write(stderr, "diffotter: policy learnings create requires --category and --reason")
			return 2
		}
		body := map[string]any{"category": category, "reason": reason, "pathPattern": pathPattern, "repositoryId": repoID}
		var out any
		if err := api.doJSON(http.MethodPost, "/v1/policy/learnings", nil, body, &out); err != nil {
			return remoteError(stderr, "policy learnings create", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "update":
		if fs.NArg() != 1 || strings.TrimSpace(ruleStatus) == "" {
			write(stderr, "diffotter: policy learnings update requires <ruleId> --status proposed|approved|revoked")
			return 2
		}
		if !c.yes {
			if c.dryRun {
				return emitRemote(stdout, c.jsonOut, map[string]any{"dryRun": true, "action": "policy.learnings.update", "ruleId": fs.Arg(0), "status": ruleStatus}, nil)
			}
			write(stderr, "diffotter: policy learnings update changes rule approval: add --yes or --dry-run")
			return 2
		}
		var out any
		if err := api.doJSON(http.MethodPatch, "/v1/policy/learnings/"+url.PathEscape(fs.Arg(0)), nil, map[string]any{"status": ruleStatus}, &out); err != nil {
			return remoteError(stderr, "policy learnings update", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	default:
		printf(stderr, "diffotter: unknown policy learnings subcommand %q\n", verb)
		return 2
	}
}

func runWorkspace(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		write(stderr, "Usage: diffotter workspace <cockpit|digest|posture|usage|queue|queue-views|retention> [options]")
		return 2
	}
	verb := args[0]
	usage := func(w io.Writer) {
		write(w, "Usage: diffotter workspace <cockpit|digest|posture|usage|queue> [options]")
		write(w, "  cockpit [--project id] [--days n] | digest [--from date] [--to date] | posture | usage [--from date] [--to date]")
		write(w, "  queue [--repository owner/repo] [--state ready|attention|blocked|unknown] [--min-risk-level 0..5] [--view <id|name>]")
	}
	if verb == "help" || verb == "-h" || verb == "--help" {
		usage(stdout)
		return 0
	}
	switch verb {
	case "queue-views":
		return runWorkspaceQueueViews(args[1:], stdout, stderr)
	case "retention":
		return runWorkspaceRetention(args[1:], stdout, stderr)
	}
	fs := flag.NewFlagSet("workspace "+verb, flag.ContinueOnError)
	fs.SetOutput(stderr)
	c := addRemoteFlags(fs)
	var from, to, repository, state, author, project string
	var mode string
	var riskLevel, days int
	switch verb {
	case "cockpit":
		fs.StringVar(&project, "project", "", "")
		fs.IntVar(&days, "days", 15, "")
	case "digest", "usage":
		fs.StringVar(&from, "from", "", "")
		fs.StringVar(&to, "to", "", "")
	case "posture":
		fs.StringVar(&from, "from", "", "")
		fs.StringVar(&to, "to", "", "")
	case "queue":
		fs.StringVar(&repository, "repository", "", "")
		fs.StringVar(&state, "state", "", "")
		fs.StringVar(&author, "author-association", "", "")
		fs.IntVar(&riskLevel, "min-risk-level", 0, "")
		fs.StringVar(&mode, "view", "", "")
	}
	api, code := connectFromFlags(fs, c, args[1:], stderr, usage)
	if api == nil {
		return code
	}
	q := url.Values{}
	if from != "" {
		q.Set("from", from)
	}
	if to != "" {
		q.Set("to", to)
	}
	switch verb {
	case "cockpit":
		if project != "" {
			q.Set("project", project)
		}
		if days > 0 {
			q.Set("days", strconv.Itoa(days))
		}
		var out any
		if err := api.getJSON("/v1/workspace/cockpit", q, &out); err != nil {
			return remoteError(stderr, "workspace cockpit", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "digest":
		var out any
		if err := api.getJSON("/v1/workspace/digest", q, &out); err != nil {
			return remoteError(stderr, "workspace digest", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "posture":
		var out any
		if err := api.getJSON("/v1/workspace/security-posture", q, &out); err != nil {
			return remoteError(stderr, "workspace posture", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "usage":
		var out any
		if err := api.getJSON("/v1/workspace/usage", q, &out); err != nil {
			return remoteError(stderr, "workspace usage", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "queue":
		if repository != "" {
			q.Set("repository", repository)
		}
		if state != "" {
			q.Set("state", state)
		}
		if author != "" {
			q.Set("authorAssociation", author)
		}
		if riskLevel > 0 {
			q.Set("minRiskLevel", strconv.Itoa(riskLevel))
		}
		if mode != "" {
			q.Set("view", mode)
		}
		var out any
		if err := api.getJSON("/v1/workspace/queue", q, &out); err != nil {
			return remoteError(stderr, "workspace queue", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	default:
		printf(stderr, "diffotter: unknown workspace subcommand %q\n", verb)
		return 2
	}
}

func runWorkspaceQueueViews(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		write(stderr, "Usage: diffotter workspace queue-views <list|create|delete> [options]")
		return 2
	}
	verb := args[0]
	fs := flag.NewFlagSet("workspace queue-views "+verb, flag.ContinueOnError)
	fs.SetOutput(stderr)
	c := addRemoteFlags(fs)
	var name, repo, state, author string
	var riskLevel int
	switch verb {
	case "create":
		fs.StringVar(&name, "name", "", "")
		fs.StringVar(&repo, "repository", "", "")
		fs.StringVar(&state, "state", "", "")
		fs.StringVar(&author, "author-association", "", "")
		fs.IntVar(&riskLevel, "min-risk-level", 0, "")
	}
	usage := func(w io.Writer) {
		write(w, "Usage: diffotter workspace queue-views <list|create|delete> [options]")
		write(w, "  list | create --name <n> [--repository owner/repo] [--state s] | delete <viewId> --yes")
	}
	api, code := connectFromFlags(fs, c, args[1:], stderr, usage)
	if api == nil {
		return code
	}
	switch verb {
	case "list":
		var out any
		if err := api.getJSON("/v1/workspace/queue/views", nil, &out); err != nil {
			return remoteError(stderr, "queue-views list", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "create":
		if strings.TrimSpace(name) == "" {
			write(stderr, "diffotter: queue-views create requires --name")
			return 2
		}
		filters := map[string]any{}
		if repo != "" {
			filters["repository"] = repo
		}
		if state != "" {
			filters["state"] = state
		}
		if author != "" {
			filters["authorAssociation"] = author
		}
		if riskLevel > 0 {
			filters["minRiskLevel"] = riskLevel
		}
		var out any
		if err := api.doJSON(http.MethodPost, "/v1/workspace/queue/views", nil, map[string]any{"name": name, "filters": filters}, &out); err != nil {
			return remoteError(stderr, "queue-views create", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "delete":
		if fs.NArg() != 1 {
			write(stderr, "diffotter: queue-views delete requires <viewId>")
			return 2
		}
		if !c.yes || c.dryRun {
			if c.dryRun {
				return emitRemote(stdout, c.jsonOut, map[string]any{"dryRun": true, "action": "queue-views.delete", "viewId": fs.Arg(0)}, nil)
			}
			write(stderr, "diffotter: queue-views delete is destructive: add --yes or --dry-run")
			return 2
		}
		var out any
		if err := api.doJSON(http.MethodDelete, "/v1/workspace/queue/views/"+url.PathEscape(fs.Arg(0)), nil, nil, &out); err != nil {
			return remoteError(stderr, "queue-views delete", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	default:
		printf(stderr, "diffotter: unknown queue-views subcommand %q\n", verb)
		return 2
	}
}

func runWorkspaceRetention(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		write(stderr, "Usage: diffotter workspace retention <show|set|prune> [options]")
		return 2
	}
	verb := args[0]
	fs := flag.NewFlagSet("workspace retention "+verb, flag.ContinueOnError)
	fs.SetOutput(stderr)
	c := addRemoteFlags(fs)
	days := fs.String("days", "", "")
	olderThan := fs.String("older-than", "", "")
	usage := func(w io.Writer) {
		write(w, "Usage: diffotter workspace retention <show|set|prune> [options]")
		write(w, "  show [--workspace <id|name>] | set --days <n|off> [--workspace <id|name>] --yes")
		write(w, "  prune [--older-than <duration>] --dry-run|--yes      # instance-wide operate route; --dry-run previews, --yes applies")
	}
	api, code := connectFromFlags(fs, c, args[1:], stderr, usage)
	if api == nil {
		return code
	}
	switch verb {
	case "show":
		var out any
		if err := api.getJSON("/v1/workspace/retention", nil, &out); err != nil {
			return remoteError(stderr, "workspace retention show", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "set":
		if strings.TrimSpace(*days) == "" {
			write(stderr, "diffotter: workspace retention set requires --days <n|off>")
			return 2
		}
		var body map[string]any
		if strings.EqualFold(strings.TrimSpace(*days), "off") {
			body = map[string]any{"retentionDays": nil}
		} else {
			n, err := strconv.Atoi(strings.TrimSpace(*days))
			if err != nil || n < 1 || n > 3650 {
				write(stderr, "diffotter: --days must be 1..3650 or off")
				return 2
			}
			body = map[string]any{"retentionDays": n}
		}
		if !c.yes {
			if c.dryRun {
				return emitRemote(stdout, c.jsonOut, map[string]any{"dryRun": true, "action": "workspace.retention.set", "body": body}, nil)
			}
			write(stderr, "diffotter: workspace retention set changes retention policy: add --yes or --dry-run")
			return 2
		}
		var out any
		if err := api.doJSON(http.MethodPut, "/v1/workspace/retention", nil, body, &out); err != nil {
			return remoteError(stderr, "workspace retention set", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "prune":
		if c.yes && c.dryRun {
			write(stderr, "diffotter: workspace retention prune accepts --dry-run or --yes, not both")
			return 2
		}
		if !c.yes && !c.dryRun {
			write(stderr, "diffotter: workspace retention prune is destructive: add --yes to apply or --dry-run to preview")
			return 2
		}
		body := map[string]any{"apply": c.yes}
		if v := strings.TrimSpace(*olderThan); v != "" {
			if _, err := parseRetentionDuration(v); err != nil {
				printf(stderr, "diffotter: --older-than: %v\n", err)
				return 2
			}
			body["olderThan"] = v
		}
		var out map[string]any
		if err := api.doJSON(http.MethodPost, "/v1/admin/retention/prune", nil, body, &out); err != nil {
			return remoteError(stderr, "workspace retention prune", err)
		}
		mode := "preview"
		if c.yes {
			mode = "applied"
		}
		return emitRemote(stdout, c.jsonOut, out, []string{
			fmt.Sprintf("workspace retention prune (%s): deliveries=%v patchesCleared=%v cutoff=%v", mode, out["deliveriesCount"], out["patchesCleared"], out["cutoff"]),
		})
	default:
		printf(stderr, "diffotter: unknown workspace retention subcommand %q\n", verb)
		return 2
	}
}

func runSettingsStudio(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		write(stderr, "Usage: diffotter settings studio <show|set|delete|preview> [options]")
		return 2
	}
	verb := args[0]
	fs := flag.NewFlagSet("settings studio "+verb, flag.ContinueOnError)
	fs.SetOutput(stderr)
	c := addRemoteFlags(fs)
	var repo, policyFile, runID string
	fs.StringVar(&repo, "repo", "", "")
	fs.StringVar(&policyFile, "policy-file", "", "")
	fs.StringVar(&runID, "run", "", "")
	usage := func(w io.Writer) {
		write(w, "Usage: diffotter settings studio <show|set|delete|preview> [options]")
		write(w, "  show | set --policy-file <path> --yes | delete --yes | preview --policy-file <path> [--run <runId>]")
	}
	api, code := connectFromFlags(fs, c, args[1:], stderr, usage)
	if api == nil {
		return code
	}
	q := url.Values{}
	if repo != "" {
		q.Set("repository", repo)
	}
	switch verb {
	case "show":
		var out any
		if err := api.getJSON("/v1/settings/studio", q, &out); err != nil {
			return remoteError(stderr, "settings studio show", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "set":
		if strings.TrimSpace(policyFile) == "" {
			write(stderr, "diffotter: settings studio set requires --policy-file <path>")
			return 2
		}
		raw, err := readJSONFile(policyFile, 256*1024)
		if err != nil {
			return remoteError(stderr, "settings studio set", err)
		}
		body := map[string]any{"workspace": c.workspace, "repository": repo, "policyJson": raw}
		if !c.yes {
			if c.dryRun {
				var preview any
				if err := api.doJSON(http.MethodPost, "/v1/settings/studio/preview", q, body, &preview); err != nil {
					return remoteError(stderr, "settings studio set preview", err)
				}
				return emitRemote(stdout, c.jsonOut, map[string]any{"dryRun": true, "action": "settings.studio.set", "preview": preview}, nil)
			}
			write(stderr, "diffotter: settings studio set writes a scoped policy override: add --yes or --dry-run")
			return 2
		}
		var out any
		if err := api.doJSON(http.MethodPut, "/v1/settings/studio", q, body, &out); err != nil {
			return remoteError(stderr, "settings studio set", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "delete":
		if !c.yes {
			if c.dryRun {
				return emitRemote(stdout, c.jsonOut, map[string]any{"dryRun": true, "action": "settings.studio.delete", "workspace": c.workspace, "repository": repo}, nil)
			}
			write(stderr, "diffotter: settings studio delete removes a policy override: add --yes or --dry-run")
			return 2
		}
		var out any
		if err := api.doJSON(http.MethodDelete, "/v1/settings/studio", q, nil, &out); err != nil {
			return remoteError(stderr, "settings studio delete", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "preview":
		raw := ""
		if strings.TrimSpace(policyFile) != "" {
			var err error
			raw, err = readJSONFile(policyFile, 256*1024)
			if err != nil {
				return remoteError(stderr, "settings studio preview", err)
			}
		}
		body := map[string]any{"workspace": c.workspace, "repository": repo, "policyJson": raw, "runId": runID}
		var out any
		if err := api.doJSON(http.MethodPost, "/v1/settings/studio/preview", q, body, &out); err != nil {
			return remoteError(stderr, "settings studio preview", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	default:
		printf(stderr, "diffotter: unknown settings studio subcommand %q\n", verb)
		return 2
	}
}

func runConnect(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		write(stderr, "Usage: diffotter connect <list|create|revoke> [options]")
		return 2
	}
	verb := args[0]
	usage := func(w io.Writer) {
		write(w, "Usage: diffotter connect <list|create|revoke> [options]")
		write(w, "  list | create <name> --workspace <id|name> [--capability read|review|operate] [--description <text>]")
		write(w, "  revoke <agentId> [--yes] (without --yes returns a preview; --yes sends confirm=true)")
		write(w, "Tokens default to read-only; review/operate opt into writes. The token is printed once and never stored by the CLI.")
	}
	if verb == "help" || verb == "-h" || verb == "--help" {
		usage(stdout)
		return 0
	}
	fs := flag.NewFlagSet("connect "+verb, flag.ContinueOnError)
	fs.SetOutput(stderr)
	c := addRemoteFlags(fs)
	var name, description, capability string
	switch verb {
	case "create":
		fs.StringVar(&name, "name", "", "")
		fs.StringVar(&description, "description", "", "")
		fs.StringVar(&capability, "capability", "read", "")
	}
	api, code := connectFromFlags(fs, c, args[1:], stderr, usage)
	if api == nil {
		return code
	}
	switch verb {
	case "list":
		var out any
		if err := api.getJSON("/v1/connect/agents", nil, &out); err != nil {
			return remoteError(stderr, "connect list", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "create":
		agentName := strings.TrimSpace(name)
		if agentName == "" && fs.NArg() == 1 {
			agentName = strings.TrimSpace(fs.Arg(0))
		}
		if agentName == "" {
			write(stderr, "diffotter: connect create requires a name (positional or --name)")
			return 2
		}
		body := map[string]any{"name": agentName, "description": description, "capability": capability}
		// workspace comes from --workspace flag or profile/global workspace query; body needs explicit workspace
		if strings.TrimSpace(c.workspace) != "" {
			body["workspace"] = strings.TrimSpace(c.workspace)
		}
		if strings.TrimSpace(api.workspace) != "" && body["workspace"] == nil {
			body["workspace"] = api.workspace
		}
		var out map[string]any
		if err := api.doJSON(http.MethodPost, "/v1/connect/agents", nil, body, &out); err != nil {
			return remoteError(stderr, "connect create", err)
		}
		if c.jsonOut {
			return printJSONOut(stdout, out)
		}
		agent, _ := out["agent"].(map[string]any)
		write(stdout, fmt.Sprintf("agent=%v id=%v workspace=%v capability=%v", agent["name"], agent["id"], body["workspace"], capability))
		write(stdout, fmt.Sprintf("token=%v", out["token"]))
		write(stdout, "token shown once; store it securely (never pass tokens as CLI arguments)")
		return 0
	case "revoke":
		if fs.NArg() != 1 {
			write(stderr, "diffotter: connect revoke requires <agentId>")
			return 2
		}
		q := url.Values{}
		if c.yes {
			q.Set("confirm", "true")
		}
		var out any
		if err := api.doJSON(http.MethodDelete, "/v1/connect/agents/"+url.PathEscape(fs.Arg(0)), q, nil, &out); err != nil {
			return remoteError(stderr, "connect revoke", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	default:
		printf(stderr, "diffotter: unknown connect subcommand %q\n", verb)
		return 2
	}
}

// runSetupRemote is called by `diffotter setup remote <get|set|verify>`.
func runSetupRemote(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		write(stderr, "Usage: diffotter setup remote <get|set|verify> [--file <config.json>] [--json]")
		return 2
	}
	verb := args[0]
	fs := flag.NewFlagSet("setup remote "+verb, flag.ContinueOnError)
	fs.SetOutput(stderr)
	c := addRemoteFlags(fs)
	file := fs.String("file", "", "")
	usage := func(w io.Writer) {
		write(w, "Usage: diffotter setup remote <get|set|verify> [--file <config.json>] [--json]")
		write(w, "  get    Read the redacted server setup configuration (GET /v1/setup).")
		write(w, "  set    Merge a JSON setup update from --file into the server config (POST /v1/setup; requires --yes).")
		write(w, "  verify Run server setup checks (POST /v1/setup/verify).")
	}
	api, code := connectFromFlags(fs, c, args[1:], stderr, usage)
	if api == nil {
		return code
	}
	switch verb {
	case "get":
		var out any
		if err := api.getJSON("/v1/setup", nil, &out); err != nil {
			return remoteError(stderr, "setup remote get", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "verify":
		var out any
		if err := api.doJSON(http.MethodPost, "/v1/setup/verify", nil, map[string]any{}, &out); err != nil {
			return remoteError(stderr, "setup remote verify", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	case "set":
		if strings.TrimSpace(*file) == "" {
			write(stderr, "diffotter: setup remote set requires --file <config.json>")
			return 2
		}
		raw, err := readJSONFile(*file, 256*1024)
		if err != nil {
			return remoteError(stderr, "setup remote set", err)
		}
		var body map[string]any
		if err := json.Unmarshal([]byte(raw), &body); err != nil {
			printf(stderr, "diffotter: setup update JSON is invalid: %v\n", err)
			return 2
		}
		if !c.yes {
			if c.dryRun {
				return emitRemote(stdout, c.jsonOut, map[string]any{"dryRun": true, "action": "setup.remote.set", "keys": sortedKeys(body)}, nil)
			}
			write(stderr, "diffotter: setup remote set overwrites server configuration: add --yes or --dry-run")
			return 2
		}
		var out any
		if err := api.doJSON(http.MethodPost, "/v1/setup", nil, body, &out); err != nil {
			return remoteError(stderr, "setup remote set", err)
		}
		return emitRemote(stdout, c.jsonOut, out, nil)
	default:
		printf(stderr, "diffotter: unknown setup remote subcommand %q\n", verb)
		return 2
	}
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	return keys
}

func runPilotServerCompare(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("pilot server-compare", flag.ContinueOnError)
	fs.SetOutput(stderr)
	c := addRemoteFlags(fs)
	name := fs.String("name", "ledger", "")
	usage := func(w io.Writer) {
		write(w, "Usage: diffotter pilot server-compare --file <ledger.jsonl> [--name <name>] [--json]")
		write(w, "Compare one or more JSONL ledgers via POST /v1/pilot/compare.")
	}
	fileFlags := multiString{}
	fs.Var(&fileFlags, "file", "")
	api, code := connectFromFlags(fs, c, args, stderr, usage)
	if api == nil {
		return code
	}
	if len(fileFlags) == 0 && fs.NArg() == 0 {
		write(stderr, "diffotter: pilot server-compare requires --file <path>")
		return 2
	}
	ledgers := make([]map[string]any, 0, len(fileFlags)+fs.NArg())
	for _, path := range fileFlags {
		raw, err := readJSONFile(path, 4*1024*1024)
		if err != nil {
			return remoteError(stderr, "pilot server-compare", err)
		}
		nameVal := *name
		if nameVal == "" {
			nameVal = path
		}
		ledgers = append(ledgers, map[string]any{"name": nameVal, "content": raw})
	}
	for _, path := range fs.Args() {
		raw, err := readJSONFile(path, 4*1024*1024)
		if err != nil {
			return remoteError(stderr, "pilot server-compare", err)
		}
		ledgers = append(ledgers, map[string]any{"name": path, "content": raw})
	}
	var out any
	if err := api.doJSON(http.MethodPost, "/v1/pilot/compare", nil, map[string]any{"ledgers": ledgers}, &out); err != nil {
		return remoteError(stderr, "pilot server-compare", err)
	}
	return emitRemote(stdout, c.jsonOut, out, nil)
}

type multiString []string

func (m *multiString) String() string { return strings.Join(*m, ",") }
func (m *multiString) Set(v string) error {
	*m = append(*m, v)
	return nil
}
