package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type mcpInstallOutput struct {
	Client    string `json:"client"`
	Path      string `json:"path"`
	Changed   bool   `json:"changed"`
	DryRun    bool   `json:"dryRun"`
	Wrote     bool   `json:"wrote"`
	Transport string `json:"transport"`
	Diff      string `json:"diff,omitempty"`
	Notice    string `json:"notice,omitempty"`
}

func printMcpInstallUsage(w io.Writer) {
	write(w,
		"Usage: diffotter mcp install <claude|codex|cursor|opencode|vscode> [options]",
		"",
		"Preview a unified diff of the client config change, then write it",
		"atomically while preserving every other server and setting.",
		"",
		"Options:",
		"  --home <dir>        Home directory to resolve client config paths (default: $HOME or DIFFOTTER_HOME).",
		"  --dry-run           Show the preview diff and do not write anything.",
		"  --json              Machine-readable JSON result (token values are redacted).",
		"  --profile <name>    Use a saved server profile for Streamable HTTP (/v1/mcp).",
		"  --url <mcp-url>     Streamable HTTP MCP endpoint (for example http://127.0.0.1:8080/v1/mcp).",
		"  --state-file <p>    Pass --state-file <p> to the stdio `mcp serve --local` command.",
		"",
		"Without --url/--profile, installs the local stdio command `diffotter mcp serve --local`.",
		"With --url/--profile, the token is read from DIFFOTTER_API_TOKEN or stdin and",
		"is never accepted as an argument; token values are redacted from previews.",
		"Exit codes: 0 ok, 1 write or server error, 2 invalid input or config.",
	)
}

func runMcpInstall(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printMcpInstallUsage(stderr)
		return 2
	}
	client := strings.TrimSpace(args[0])
	switch client {
	case "claude", "codex", "cursor", "opencode", "vscode":
	case "help", "-h", "--help":
		printMcpInstallUsage(stdout)
		return 0
	default:
		printf(stderr, "diffotter: unknown MCP client %q (want claude, codex, cursor, opencode, or vscode)\n", client)
		return 2
	}
	for _, arg := range args {
		if arg == "--token" || strings.HasPrefix(arg, "--token=") || arg == "-token" {
			write(stderr, "diffotter: tokens are never accepted as an argument; set DIFFOTTER_API_TOKEN or pipe the token on stdin")
			return 2
		}
	}
	fs := flag.NewFlagSet("mcp install", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printMcpInstallUsage(stderr) }
	homeDir := fs.String("home", "", "")
	dryRun := fs.Bool("dry-run", false, "")
	jsonOut := fs.Bool("json", false, "")
	profile := fs.String("profile", "", "")
	mcpURL := fs.String("url", "", "")
	stateFile := fs.String("state-file", "", "")
	if err := fs.Parse(reorderFlagArgs(args[1:], map[string]bool{"home": true, "profile": true, "url": true, "state-file": true})); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 {
		printf(stderr, "diffotter: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	home := strings.TrimSpace(*homeDir)
	if home == "" {
		home = strings.TrimSpace(os.Getenv("DIFFOTTER_HOME"))
	}
	if home == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			write(stderr, "diffotter: cannot resolve home directory; pass --home <dir>")
			return 2
		}
		home = h
	}
	path := mcpClientPath(client, home)
	if strings.TrimSpace(path) == "" {
		return 2
	}

	useHTTP := strings.TrimSpace(*mcpURL) != "" || strings.TrimSpace(*profile) != ""
	var urlValue, tokenValue string
	if useHTTP {
		if strings.TrimSpace(*mcpURL) != "" {
			urlValue = strings.TrimRight(strings.TrimSpace(*mcpURL), "/")
			if err := validateServerURL(urlValue); err != nil {
				printf(stderr, "diffotter: %v\n", err)
				return 2
			}
		} else {
			pf, err := loadProfiles()
			if err != nil {
				printf(stderr, "diffotter: %v\n", err)
				return 2
			}
			name := selectedProfileName(*profile, pf)
			prof, ok := pf.Profiles[name]
			if !ok {
				printf(stderr, "diffotter: profile %q not found (run `diffotter profile list`)\n", name)
				return 2
			}
			if strings.TrimSpace(prof.Server) == "" {
				printf(stderr, "diffotter: profile %q has no server URL\n", name)
				return 2
			}
			urlValue = strings.TrimRight(strings.TrimSpace(prof.Server), "/") + "/v1/mcp"
		}
		var err error
		tokenValue, err = readTokenFromEnvOrStdin(os.Stdin)
		if err != nil {
			printf(stderr, "diffotter: %v\n", err)
			return 2
		}
	}

	newContent, err := renderMCPClientConfig(client, path, useHTTP, urlValue, tokenValue, strings.TrimSpace(*stateFile))
	if err != nil {
		printf(stderr, "diffotter: %v\n", err)
		return 2
	}
	oldContent := ""
	if raw, err := os.ReadFile(path); err == nil {
		oldContent = string(raw)
	} else if !errors.Is(err, os.ErrNotExist) {
		printf(stderr, "diffotter: read %s: %v\n", path, err)
		return 1
	}
	changed := oldContent != newContent
	// Preview diff with any token redacted so the preview never prints secrets.
	redactedNew := newContent
	if tokenValue != "" {
		redactedNew = strings.ReplaceAll(newContent, tokenValue, "<redacted-token>")
	}
	previewDiff := unifiedDiff(oldContent, redactedNew, path, path)
	transport := "stdio"
	if useHTTP {
		transport = "http"
	}
	result := mcpInstallOutput{
		Client: client, Path: path, Changed: changed, DryRun: *dryRun, Transport: transport, Diff: previewDiff,
	}
	if changed && !*dryRun {
		if err := writeFileAtomicSecure(path, []byte(newContent)); err != nil {
			printf(stderr, "diffotter: write %s: %v\n", path, err)
			return 1
		}
		result.Wrote = true
	} else if !changed {
		result.Notice = "client config already contains this DiffOtter entry"
	}
	if *jsonOut {
		return printJSONOut(stdout, result)
	}
	if previewDiff != "" {
		write(stdout, previewDiff)
	} else {
		write(stdout, fmt.Sprintf("%s already configured for DiffOtter", path))
	}
	if *dryRun {
		write(stdout, fmt.Sprintf("dry-run: would write %s (%s)", path, transport))
	} else if result.Wrote {
		write(stdout, fmt.Sprintf("wrote %s (%s, mode 0600)", path, transport))
	}
	return 0
}

func mcpClientPath(client, home string) string {
	switch client {
	case "claude":
		return filepath.Join(home, ".claude.json")
	case "codex":
		return filepath.Join(home, ".codex", "config.toml")
	case "cursor":
		return filepath.Join(home, ".cursor", "mcp.json")
	case "opencode":
		return filepath.Join(home, ".config", "opencode", "opencode.json")
	case "vscode":
		return filepath.Join(home, ".config", "Code", "User", "mcp.json")
	}
	return ""
}

func stdioMCPArgs(stateFile string) []string {
	args := []string{"mcp", "serve", "--local"}
	if strings.TrimSpace(stateFile) != "" {
		args = append(args, "--state-file", strings.TrimSpace(stateFile))
	}
	return args
}

func renderMCPClientConfig(client, path string, useHTTP bool, urlValue, tokenValue, stateFile string) (string, error) {
	if client == "codex" {
		old := ""
		if raw, err := os.ReadFile(path); err == nil {
			old = string(raw)
		}
		return mergeCodexTOML(old, useHTTP, urlValue, tokenValue, stateFile), nil
	}
	old := ""
	if raw, err := os.ReadFile(path); err == nil {
		old = string(raw)
	}
	root := map[string]any{}
	if strings.TrimSpace(old) != "" {
		dec := json.NewDecoder(strings.NewReader(old))
		// keep numbers as json.Number so existing values round-trip exactly.
		dec.UseNumber()
		if err := dec.Decode(&root); err != nil {
			return "", fmt.Errorf("%s is not a valid JSON object; fix or back it up before installing (file left untouched)", path)
		}
		if root == nil {
			root = map[string]any{}
		}
	}
	var entry map[string]any
	var containerKey string
	switch client {
	case "claude", "cursor":
		containerKey = "mcpServers"
		if useHTTP {
			entry = map[string]any{"type": "http", "url": urlValue, "headers": map[string]any{"Authorization": "Bearer " + tokenValue}}
		} else {
			entry = map[string]any{"command": "diffotter", "args": stdioMCPArgs(stateFile)}
		}
	case "vscode":
		containerKey = "servers"
		if useHTTP {
			entry = map[string]any{"type": "http", "url": urlValue, "headers": map[string]any{"Authorization": "Bearer " + tokenValue}}
		} else {
			entry = map[string]any{"type": "stdio", "command": "diffotter", "args": stdioMCPArgs(stateFile)}
		}
	case "opencode":
		containerKey = "mcp"
		if useHTTP {
			entry = map[string]any{"type": "remote", "url": urlValue, "headers": map[string]any{"Authorization": "Bearer " + tokenValue}, "enabled": true}
		} else {
			cmd := append([]string{"diffotter"}, stdioMCPArgs(stateFile)...)
			entry = map[string]any{"type": "local", "command": cmd, "enabled": true}
		}
	}
	container, ok := root[containerKey].(map[string]any)
	if !ok || container == nil {
		container = map[string]any{}
	}
	container["diffotter"] = entry
	root[containerKey] = container
	raw, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return "", err
	}
	return string(raw) + "\n", nil
}

// mergeCodexTOML replaces or appends the [mcp_servers.diffotter] section while
// preserving every other line of the existing TOML file.
func mergeCodexTOML(old string, useHTTP bool, urlValue, tokenValue, stateFile string) string {
	sectionLines := []string{"[mcp_servers.diffotter]"}
	if useHTTP {
		sectionLines = append(sectionLines, fmt.Sprintf("url = %q", urlValue))
		sectionLines = append(sectionLines, fmt.Sprintf("http_headers = { Authorization = %q }", "Bearer "+tokenValue))
	} else {
		sectionLines = append(sectionLines, `command = "diffotter"`)
		quoted := make([]string, 0, len(stdioMCPArgs(stateFile)))
		for _, a := range stdioMCPArgs(stateFile) {
			quoted = append(quoted, fmt.Sprintf("%q", a))
		}
		sectionLines = append(sectionLines, "args = ["+strings.Join(quoted, ", ")+"]")
	}
	sectionText := strings.Join(sectionLines, "\n") + "\n"
	if strings.TrimSpace(old) == "" {
		return sectionText
	}
	lines := strings.Split(old, "\n")
	start := -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "[mcp_servers.diffotter]" {
			start = i
			break
		}
	}
	if start < 0 {
		base := strings.TrimRight(old, "\n")
		if base == "" {
			return sectionText
		}
		return base + "\n\n" + sectionText
	}
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if strings.HasPrefix(trimmed, "[") {
			end = i
			break
		}
	}
	before := strings.Join(lines[:start], "\n")
	if before != "" {
		before += "\n"
	}
	after := strings.Join(lines[end:], "\n")
	if after != "" && !strings.HasPrefix(after, "\n") {
		after = "\n" + after
	}
	if strings.TrimSpace(after) != "" && !strings.HasPrefix(after, "\n") {
		after = "\n" + after
	}
	out := before + sectionText
	if strings.TrimSpace(after) != "" {
		if !strings.HasPrefix(after, "\n") {
			after = "\n" + after
		}
		// keep a separator only when there was another section after.
		out += strings.TrimPrefix(after, "\n")
		if !strings.HasSuffix(out, "\n") {
			out += "\n"
		}
	}
	return out
}

func writeFileAtomicSecure(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// Always keep config files private because remote MCP configs may hold a token.
	const mode os.FileMode = 0o600
	tmp, err := os.CreateTemp(dir, ".diffotter-mcp-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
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
	return nil
}

// unifiedDiff produces a compact unified diff of two small text files using a
// standard LCS table.
func unifiedDiff(oldText, newText, oldName, newName string) string {
	if oldText == newText {
		return ""
	}
	a := splitKeepLines(oldText)
	b := splitKeepLines(newText)
	n, m := len(a), len(b)
	lcs := make([][]int, n+1)
	for i := range lcs {
		lcs[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else if lcs[i+1][j] >= lcs[i][j+1] {
				lcs[i][j] = lcs[i+1][j]
			} else {
				lcs[i][j] = lcs[i][j+1]
			}
		}
	}
	var out []string
	out = append(out, "--- a/"+oldName, "+++ b/"+newName)
	i, j := 0, 0
	for i < n || j < m {
		if i < n && j < m && a[i] == b[j] {
			out = append(out, " "+strings.TrimRight(a[i], "\n"))
			i++
			j++
			continue
		}
		if j < m && (i == n || lcs[i][j+1] >= lcs[i+1][j]) {
			out = append(out, "+"+strings.TrimRight(b[j], "\n"))
			j++
		} else if i < n {
			out = append(out, "-"+strings.TrimRight(a[i], "\n"))
			i++
		}
	}
	return strings.Join(out, "\n") + "\n"
}

func splitKeepLines(s string) []string {
	if s == "" {
		return nil
	}
	lines := strings.SplitAfter(s, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}
