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
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/forge"
)

type serverProfile struct {
	Server    string `json:"server"`
	Workspace string `json:"workspace,omitempty"`
	Token     string `json:"token,omitempty"`
}

type profilesFile struct {
	Current  string                   `json:"current,omitempty"`
	Profiles map[string]serverProfile `json:"profiles"`
}

func profilesPath() string {
	if p := strings.TrimSpace(os.Getenv("DIFFOTTER_PROFILES_FILE")); p != "" {
		return p
	}
	base := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME"))
	if base == "" {
		if home, err := os.UserHomeDir(); err == nil {
			base = filepath.Join(home, ".config")
		} else {
			base = "."
		}
	}
	return filepath.Join(base, "diffotter", "profiles.json")
}

func loadProfiles() (profilesFile, error) {
	path := profilesPath()
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return profilesFile{Profiles: map[string]serverProfile{}}, nil
	}
	if err != nil {
		return profilesFile{}, fmt.Errorf("read profiles file: %w", err)
	}
	var pf profilesFile
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&pf); err != nil {
		return profilesFile{}, fmt.Errorf("profiles file is invalid JSON (run `diffotter profile list` or repair it): %w", err)
	}
	if pf.Profiles == nil {
		pf.Profiles = map[string]serverProfile{}
	}
	return pf, nil
}

func saveProfiles(pf profilesFile) error {
	path := profilesPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create profiles directory: %w", err)
	}
	raw, err := json.MarshalIndent(pf, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp, err := os.CreateTemp(filepath.Dir(path), ".profiles-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary profiles file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		cleanup()
		return err
	}
	return os.Chmod(path, 0o600)
}

func selectedProfileName(flagName string, pf profilesFile) string {
	if v := strings.TrimSpace(flagName); v != "" {
		return v
	}
	if v := strings.TrimSpace(os.Getenv("DIFFOTTER_PROFILE")); v != "" {
		return v
	}
	if v := strings.TrimSpace(pf.Current); v != "" {
		return v
	}
	return "default"
}

// remoteConnection resolves the effective server URL, token and workspace for
// HTTP-backed CLI commands. Precedence: explicit flag > environment > selected
// profile token/server > operator config file. Tokens are never printed.
type remoteConnection struct {
	Server    string
	Token     string
	Workspace string
	Profile   string
}

func resolveRemoteConnection(serverFlag, workspaceFlag, profileFlag string) (remoteConnection, error) {
	pf, err := loadProfiles()
	if err != nil {
		return remoteConnection{}, err
	}
	name := selectedProfileName(profileFlag, pf)
	prof, hasProf := pf.Profiles[name]
	conn := remoteConnection{Profile: name}
	if hasProf {
		conn.Server = strings.TrimSpace(prof.Server)
		conn.Token = strings.TrimSpace(prof.Token)
		conn.Workspace = strings.TrimSpace(prof.Workspace)
	}
	if v := strings.TrimSpace(os.Getenv("DIFFOTTER_API_URL")); v != "" {
		conn.Server = v
	}
	if v := strings.TrimSpace(os.Getenv("DIFFOTTER_API_TOKEN")); v != "" {
		conn.Token = v
	}
	if v := strings.TrimSpace(os.Getenv("DIFFOTTER_WORKSPACE")); v != "" {
		conn.Workspace = v
	}
	if v := strings.TrimSpace(serverFlag); v != "" {
		conn.Server = v
	}
	if v := strings.TrimSpace(workspaceFlag); v != "" {
		conn.Workspace = v
	}
	if conn.Server == "" || conn.Token == "" {
		// Fall back to operator config file (redacted effective env merge).
		if opCfg, cfgErr := configstore.LoadEffective(""); cfgErr == nil {
			if conn.Server == "" {
				conn.Server = strings.TrimSpace(opCfg.APIBaseURL)
			}
			if conn.Token == "" {
				conn.Token = strings.TrimSpace(opCfg.APIToken)
			}
		}
	}
	conn.Server = strings.TrimRight(strings.TrimSpace(conn.Server), "/")
	if conn.Server == "" {
		return conn, errors.New("no server configured: run `diffotter login --server <url>` or pass --api-url/--server, or set DIFFOTTER_API_URL")
	}
	if err := validateServerURL(conn.Server); err != nil {
		return conn, err
	}
	return conn, nil
}

func validateServerURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("server URL %q is invalid", raw)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("server URL must start with http:// or https://")
	}
	if u.User != nil {
		return fmt.Errorf("server URL must not contain credentials")
	}
	return nil
}

func readTokenFromEnvOrStdin(stdin io.Reader) (string, error) {
	if v := strings.TrimSpace(os.Getenv("DIFFOTTER_API_TOKEN")); v != "" {
		return v, nil
	}
	data, err := io.ReadAll(io.LimitReader(stdin, 4097))
	if err != nil {
		return "", fmt.Errorf("read token from stdin: %w", err)
	}
	if len(data) > 4096 {
		return "", errors.New("token from stdin exceeds 4096 bytes")
	}
	token := strings.TrimSpace(string(data))
	if token == "" {
		return "", errors.New("no token provided: set DIFFOTTER_API_TOKEN or pipe the token on stdin (tokens are never accepted as a CLI argument)")
	}
	return token, nil
}

func remoteHTTPClient() *http.Client {
	return forge.NoRedirectHTTPClient(nil, 30*time.Second)
}

func httpBearerToken(r *http.Request, token string) {
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
}

func fetchMe(server, token string) (map[string]any, error) {
	req, err := http.NewRequest(http.MethodGet, strings.TrimRight(server, "/")+"/v1/me", nil)
	if err != nil {
		return nil, err
	}
	httpBearerToken(req, token)
	req.Header.Set("Accept", "application/json")
	resp, err := remoteHTTPClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("cannot reach %s: %w", server, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, errors.New("server rejected the token (HTTP 401): check the token or run `diffotter login` again")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET /v1/me returned HTTP %d", resp.StatusCode)
	}
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, errors.New("server returned invalid JSON for /v1/me")
	}
	return out, nil
}

func printJSONOut(w io.Writer, v any) int {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return 1
	}
	_, _ = fmt.Fprintln(w, string(raw))
	return 0
}

func printLoginUsage(w io.Writer) {
	write(w,
		"Usage: diffotter login --server <url> [--profile <name>] [--workspace <name>] [--json] [--no-verify]",
		"",
		"Store a server profile and verify the token with GET /v1/me.",
		"The token is read from DIFFOTTER_API_TOKEN or piped on stdin and is",
		"never accepted as a command-line argument. The profiles file is written",
		"atomically with mode 0600; tokens are never printed.",
		"",
		"Exit codes: 0 stored and verified, 1 server/auth error, 2 invalid input.",
	)
}

func runLogin(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printLoginUsage(stderr) }
	server := fs.String("server", "", "")
	profile := fs.String("profile", "", "")
	workspace := fs.String("workspace", "", "")
	jsonOut := fs.Bool("json", false, "")
	noVerify := fs.Bool("no-verify", false, "")
	for _, arg := range args {
		if arg == "--token" || strings.HasPrefix(arg, "--token=") || arg == "-token" {
			write(stderr, "diffotter: tokens are never accepted as an argument; set DIFFOTTER_API_TOKEN or pipe the token on stdin")
			return 2
		}
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 {
		printf(stderr, "diffotter: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	serverURL := strings.TrimRight(strings.TrimSpace(*server), "/")
	if serverURL == "" {
		serverURL = strings.TrimRight(strings.TrimSpace(os.Getenv("DIFFOTTER_API_URL")), "/")
	}
	if serverURL == "" {
		write(stderr, "diffotter: --server is required (or set DIFFOTTER_API_URL)")
		return 2
	}
	if err := validateServerURL(serverURL); err != nil {
		printf(stderr, "diffotter: %v\n", err)
		return 2
	}
	token, err := readTokenFromEnvOrStdin(os.Stdin)
	if err != nil {
		printf(stderr, "diffotter: %v\n", err)
		return 2
	}
	pf, err := loadProfiles()
	if err != nil {
		printf(stderr, "diffotter: %v\n", err)
		return 2
	}
	name := selectedProfileName(*profile, pf)
	if strings.TrimSpace(*profile) == "" && strings.TrimSpace(os.Getenv("DIFFOTTER_PROFILE")) == "" && pf.Current == "" {
		name = "default"
	}
	if name == "" || strings.ContainsAny(name, " \t\r\n/\\") {
		write(stderr, "diffotter: profile name must be a non-empty single token")
		return 2
	}
	verified := false
	var me map[string]any
	if !*noVerify {
		me, err = fetchMe(serverURL, token)
		if err != nil {
			printf(stderr, "diffotter: login %s: %v\n", serverURL, err)
			return 1
		}
		verified = true
	}
	if pf.Profiles == nil {
		pf.Profiles = map[string]serverProfile{}
	}
	pf.Profiles[name] = serverProfile{Server: serverURL, Workspace: strings.TrimSpace(*workspace), Token: token}
	pf.Current = name
	if err := saveProfiles(pf); err != nil {
		printf(stderr, "diffotter: save profiles: %v\n", err)
		return 1
	}
	if *jsonOut {
		out := map[string]any{
			"profile": name, "server": serverURL, "workspace": strings.TrimSpace(*workspace),
			"verified": verified, "tokenSaved": true, "tokenPrinted": false,
		}
		if me != nil {
			out["name"] = me["name"]
			out["capability"] = me["capability"]
			out["operator"] = me["operator"]
			out["teamMode"] = me["teamMode"]
		}
		return printJSONOut(stdout, out)
	}
	write(stdout, fmt.Sprintf("profile=%s server=%s tokenSaved=true verified=%t", name, serverURL, verified))
	if me != nil {
		write(stdout, fmt.Sprintf("identity=%v capability=%v operator=%v teamMode=%v", me["name"], me["capability"], me["operator"], me["teamMode"]))
	}
	if *workspace != "" {
		write(stdout, "workspace="+strings.TrimSpace(*workspace))
	}
	return 0
}

func printLogoutUsage(w io.Writer) {
	write(w,
		"Usage: diffotter logout [--profile <name>] [--json]",
		"",
		"Clear the stored token for a server profile. The profile entry is kept",
		"so you can `diffotter login` again; use `diffotter profile remove` to",
		"delete it. Exit codes: 0 done, 1 file error, 2 invalid input.",
	)
}

func runLogout(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("logout", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printLogoutUsage(stderr) }
	profile := fs.String("profile", "", "")
	jsonOut := fs.Bool("json", false, "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 {
		printf(stderr, "diffotter: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	pf, err := loadProfiles()
	if err != nil {
		printf(stderr, "diffotter: %v\n", err)
		return 1
	}
	name := selectedProfileName(*profile, pf)
	prof, ok := pf.Profiles[name]
	cleared := false
	if ok && prof.Token != "" {
		prof.Token = ""
		pf.Profiles[name] = prof
		cleared = true
		if err := saveProfiles(pf); err != nil {
			printf(stderr, "diffotter: save profiles: %v\n", err)
			return 1
		}
	}
	if *jsonOut {
		return printJSONOut(stdout, map[string]any{"profile": name, "tokenCleared": cleared})
	}
	if cleared {
		write(stdout, "profile="+name+" tokenCleared=true")
	} else {
		write(stdout, "profile="+name+" tokenCleared=false (no token stored)")
	}
	return 0
}

func printWhoamiUsage(w io.Writer) {
	write(w,
		"Usage: diffotter whoami [--profile <name>] [--api-url <url>] [--json]",
		"",
		"Show the authenticated identity, effective capability and team mode for",
		"the selected server profile (token from env or profile, never printed).",
		"Exit codes: 0 ok, 1 server/auth error, 2 invalid input.",
	)
}

func runWhoami(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("whoami", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printWhoamiUsage(stderr) }
	profile := fs.String("profile", "", "")
	apiURL := fs.String("api-url", "", "")
	server := fs.String("server", "", "")
	jsonOut := fs.Bool("json", false, "")
	if err := fs.Parse(reorderFlagArgs(args, map[string]bool{"profile": true, "api-url": true, "server": true, "json": true})); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 {
		printf(stderr, "diffotter: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	srv := *server
	if strings.TrimSpace(srv) == "" {
		srv = *apiURL
	}
	conn, err := resolveRemoteConnection(srv, "", *profile)
	if err != nil {
		printf(stderr, "diffotter: %v\n", err)
		return 2
	}
	me, err := fetchMe(conn.Server, conn.Token)
	if err != nil {
		printf(stderr, "diffotter: whoami: %v\n", err)
		return 1
	}
	if *jsonOut {
		me["server"] = conn.Server
		me["profile"] = conn.Profile
		return printJSONOut(stdout, me)
	}
	write(stdout, fmt.Sprintf("server=%s profile=%s name=%v capability=%v operator=%v teamMode=%v",
		conn.Server, conn.Profile, me["name"], me["capability"], me["operator"], me["teamMode"]))
	return 0
}

func printProfileUsage(w io.Writer) {
	write(w,
		"Usage: diffotter profile <list|show|use|remove> [options]",
		"",
		"Subcommands:",
		"  list                 List server profiles (server, workspace, token stored, current)",
		"  show [name]          Show one profile with the token redacted",
		"  use <name>           Select the default profile",
		"  remove <name> --yes  Delete a local profile and its stored token",
		"",
		"Exit codes: 0 ok, 1 file error, 2 invalid input.",
	)
}

func runProfile(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printProfileUsage(stderr)
		return 2
	}
	switch args[0] {
	case "list":
		return runProfileList(args[1:], stdout, stderr)
	case "show":
		return runProfileShow(args[1:], stdout, stderr)
	case "use":
		return runProfileUse(args[1:], stdout, stderr)
	case "remove":
		return runProfileRemove(args[1:], stdout, stderr)
	case "help", "-h", "--help":
		printProfileUsage(stdout)
		return 0
	default:
		printf(stderr, "diffotter: unknown profile subcommand %q\n", args[0])
		printProfileUsage(stderr)
		return 2
	}
}

func profileSummary(name string, p serverProfile, current bool) map[string]any {
	return map[string]any{
		"name": name, "server": p.Server, "workspace": p.Workspace,
		"tokenStored": p.Token != "", "current": current,
	}
}

func runProfileList(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("profile list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printProfileUsage(stderr) }
	jsonOut := fs.Bool("json", false, "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 {
		printf(stderr, "diffotter: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	pf, err := loadProfiles()
	if err != nil {
		printf(stderr, "diffotter: %v\n", err)
		return 1
	}
	names := make([]string, 0, len(pf.Profiles))
	for name := range pf.Profiles {
		names = append(names, name)
	}
	sort.Strings(names)
	current := selectedProfileName("", pf)
	if *jsonOut {
		out := make([]map[string]any, 0, len(names))
		for _, name := range names {
			out = append(out, profileSummary(name, pf.Profiles[name], name == current))
		}
		return printJSONOut(stdout, map[string]any{"current": current, "profiles": out, "count": len(out)})
	}
	if len(names) == 0 {
		write(stdout, "no profiles configured (run `diffotter login --server <url>`)")
		return 0
	}
	for _, name := range names {
		p := pf.Profiles[name]
		mark := ""
		if name == current {
			mark = " current=true"
		}
		write(stdout, fmt.Sprintf("profile=%s server=%s workspace=%s tokenStored=%t%s", name, p.Server, p.Workspace, p.Token != "", mark))
	}
	return 0
}

func runProfileShow(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("profile show", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printProfileUsage(stderr) }
	jsonOut := fs.Bool("json", false, "")
	if err := fs.Parse(reorderFS(args, fs)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() > 1 {
		write(stderr, "diffotter: profile show accepts at most one profile name")
		return 2
	}
	pf, err := loadProfiles()
	if err != nil {
		printf(stderr, "diffotter: %v\n", err)
		return 1
	}
	name := selectedProfileName("", pf)
	if fs.NArg() == 1 {
		name = strings.TrimSpace(fs.Arg(0))
	}
	p, ok := pf.Profiles[name]
	if !ok {
		printf(stderr, "diffotter: profile %q not found (run `diffotter profile list`)\n", name)
		return 2
	}
	if *jsonOut {
		return printJSONOut(stdout, profileSummary(name, p, name == selectedProfileName("", pf)))
	}
	write(stdout, fmt.Sprintf("profile=%s server=%s workspace=%s tokenStored=%t token=redacted", name, p.Server, p.Workspace, p.Token != ""))
	return 0
}

func runProfileUse(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("profile use", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printProfileUsage(stderr) }
	jsonOut := fs.Bool("json", false, "")
	if err := fs.Parse(reorderFS(args, fs)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 1 {
		write(stderr, "diffotter: profile use requires exactly one profile name")
		return 2
	}
	name := strings.TrimSpace(fs.Arg(0))
	pf, err := loadProfiles()
	if err != nil {
		printf(stderr, "diffotter: %v\n", err)
		return 1
	}
	if _, ok := pf.Profiles[name]; !ok {
		printf(stderr, "diffotter: profile %q not found (run `diffotter profile list`)\n", name)
		return 2
	}
	pf.Current = name
	if err := saveProfiles(pf); err != nil {
		printf(stderr, "diffotter: save profiles: %v\n", err)
		return 1
	}
	if *jsonOut {
		return printJSONOut(stdout, map[string]any{"current": name})
	}
	write(stdout, "current="+name)
	return 0
}

func runProfileRemove(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("profile remove", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printProfileUsage(stderr) }
	jsonOut := fs.Bool("json", false, "")
	yes := fs.Bool("yes", false, "")
	if err := fs.Parse(reorderFS(args, fs)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 1 {
		write(stderr, "diffotter: profile remove requires exactly one profile name")
		return 2
	}
	name := strings.TrimSpace(fs.Arg(0))
	pf, err := loadProfiles()
	if err != nil {
		printf(stderr, "diffotter: %v\n", err)
		return 1
	}
	p, ok := pf.Profiles[name]
	if !ok {
		printf(stderr, "diffotter: profile %q not found\n", name)
		return 2
	}
	if !*yes {
		if *jsonOut {
			return printJSONOut(stdout, map[string]any{"confirmationRequired": true, "profile": name, "server": p.Server, "action": "remove"})
		}
		write(stdout, fmt.Sprintf("preview: remove profile %s server=%s tokenStored=%t (re-run with --yes to delete)", name, p.Server, p.Token != ""))
		return 0
	}
	delete(pf.Profiles, name)
	if pf.Current == name {
		pf.Current = ""
	}
	if err := saveProfiles(pf); err != nil {
		printf(stderr, "diffotter: save profiles: %v\n", err)
		return 1
	}
	if *jsonOut {
		return printJSONOut(stdout, map[string]any{"removed": true, "profile": name})
	}
	write(stdout, "removed="+name)
	return 0
}
