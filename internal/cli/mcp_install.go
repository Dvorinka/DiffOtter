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
	Client    string            `json:"client"`
	Path      string            `json:"path"`
	Changed   bool              `json:"changed"`
	DryRun    bool              `json:"dryRun"`
	Wrote     bool              `json:"wrote"`
	Transport string            `json:"transport"`
	Preview   mcpInstallPreview `json:"preview"`
	Diff      string            `json:"diff"`
	Notice    string            `json:"notice,omitempty"`
}

// mcpInstallPreview describes only the DiffOtter entry that would be written.
// Existing config is never echoed and every value-bearing field is redacted.
type mcpInstallPreview struct {
	Action    string   `json:"action"`
	Container string   `json:"container"`
	Entry     string   `json:"entry"`
	Transport string   `json:"transport"`
	Type      string   `json:"type,omitempty"`
	Command   string   `json:"command,omitempty"`
	Args      []string `json:"args,omitempty"`
	URL       string   `json:"url,omitempty"`
	Headers   []string `json:"headers,omitempty"`
	Enabled   *bool    `json:"enabled,omitempty"`
}

func printMcpInstallUsage(w io.Writer) {
	write(w,
		"Usage: diffotter mcp install <claude|codex|cursor|opencode|vscode> [options]",
		"",
		"Preview only the DiffOtter entry with URLs, headers and arguments",
		"redacted, then write it atomically while preserving every other server",
		"and setting. Existing config is never printed.",
		"",
		"Options:",
		"  --home <dir>        Home directory to resolve client config paths (default: $HOME or DIFFOTTER_HOME).",
		"  --dry-run           Show the sanitized preview and do not write anything.",
		"  --json              Machine-readable JSON result (URL, header, argument and token values are redacted).",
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
		if err := validateServerURL(urlValue); err != nil {
			printf(stderr, "diffotter: %v\n", err)
			return 2
		}
		var err error
		tokenValue, err = readTokenFromEnvOrStdin(os.Stdin)
		if err != nil {
			printf(stderr, "diffotter: %v\n", err)
			return 2
		}
	}

	oldContent := ""
	if raw, err := os.ReadFile(path); err == nil {
		oldContent = string(raw)
	} else if !errors.Is(err, os.ErrNotExist) {
		printf(stderr, "diffotter: read %s: %v\n", path, err)
		return 1
	}
	newContent, hadEntry, err := renderMCPClientConfig(client, path, oldContent, useHTTP, urlValue, tokenValue, strings.TrimSpace(*stateFile))
	if err != nil {
		printf(stderr, "diffotter: %v\n", err)
		return 2
	}
	changed := oldContent != newContent
	action := "unchanged"
	if changed {
		action = "add"
		if hadEntry {
			action = "update"
		}
	}
	transport := "stdio"
	if useHTTP {
		transport = "http"
	}
	preview := buildMCPInstallPreview(client, action, transport, useHTTP)
	previewDiff := renderSanitizedMCPPreview(path, preview)
	result := mcpInstallOutput{
		Client: client, Path: path, Changed: changed, DryRun: *dryRun, Transport: transport, Preview: preview, Diff: previewDiff,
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
		if changed {
			write(stdout, fmt.Sprintf("dry-run: would write %s (%s)", path, transport))
		} else {
			write(stdout, fmt.Sprintf("dry-run: no changes to write for %s (%s)", path, transport))
		}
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

func mcpJSONContainerKey(client string) string {
	switch client {
	case "claude", "cursor":
		return "mcpServers"
	case "vscode":
		return "servers"
	case "opencode":
		return "mcp"
	}
	return ""
}

func mcpContainerName(client string) string {
	if client == "codex" {
		return "mcp_servers"
	}
	return mcpJSONContainerKey(client)
}

func codexTOMLHasDiffotter(old string) bool {
	for _, line := range strings.Split(old, "\n") {
		if strings.TrimSpace(line) == "[mcp_servers.diffotter]" {
			return true
		}
	}
	return false
}

func renderMCPClientConfig(client, path, old string, useHTTP bool, urlValue, tokenValue, stateFile string) (string, bool, error) {
	if client == "codex" {
		return mergeCodexTOML(old, useHTTP, urlValue, tokenValue, stateFile), codexTOMLHasDiffotter(old), nil
	}
	root := map[string]any{}
	if strings.TrimSpace(old) != "" {
		dec := json.NewDecoder(strings.NewReader(old))
		// keep numbers as json.Number so existing values round-trip exactly.
		dec.UseNumber()
		if err := dec.Decode(&root); err != nil {
			return "", false, fmt.Errorf("%s is not a valid JSON object; fix or back it up before installing (file left untouched)", path)
		}
		if root == nil {
			root = map[string]any{}
		}
	}
	containerKey := mcpJSONContainerKey(client)
	var entry map[string]any
	switch client {
	case "claude", "cursor":
		if useHTTP {
			entry = map[string]any{"type": "http", "url": urlValue, "headers": map[string]any{"Authorization": "Bearer " + tokenValue}}
		} else {
			entry = map[string]any{"command": "diffotter", "args": stdioMCPArgs(stateFile)}
		}
	case "vscode":
		if useHTTP {
			entry = map[string]any{"type": "http", "url": urlValue, "headers": map[string]any{"Authorization": "Bearer " + tokenValue}}
		} else {
			entry = map[string]any{"type": "stdio", "command": "diffotter", "args": stdioMCPArgs(stateFile)}
		}
	case "opencode":
		if useHTTP {
			entry = map[string]any{"type": "remote", "url": urlValue, "headers": map[string]any{"Authorization": "Bearer " + tokenValue}, "enabled": true}
		} else {
			cmd := append([]string{"diffotter"}, stdioMCPArgs(stateFile)...)
			entry = map[string]any{"type": "local", "command": cmd, "enabled": true}
		}
	}
	container, ok := root[containerKey].(map[string]any)
	hadEntry := false
	if ok && container != nil {
		_, hadEntry = container["diffotter"]
	} else {
		container = map[string]any{}
	}
	container["diffotter"] = entry
	root[containerKey] = container
	raw, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return "", hadEntry, err
	}
	return string(raw) + "\n", hadEntry, nil
}

func buildMCPInstallPreview(client, action, transport string, useHTTP bool) mcpInstallPreview {
	p := mcpInstallPreview{
		Action:    action,
		Container: mcpContainerName(client),
		Entry:     "diffotter",
		Transport: transport,
	}
	if useHTTP {
		p.URL = "<redacted>"
		p.Headers = []string{"Authorization"}
		switch client {
		case "claude", "cursor", "vscode":
			p.Type = "http"
		case "opencode":
			p.Type = "remote"
		}
		return p
	}
	p.Command = "diffotter"
	p.Args = []string{"<redacted>"}
	switch client {
	case "vscode":
		p.Type = "stdio"
	case "opencode":
		p.Type = "local"
		enabled := true
		p.Enabled = &enabled
	}
	return p
}

func renderSanitizedMCPPreview(path string, p mcpInstallPreview) string {
	if p.Action == "unchanged" {
		return ""
	}
	lines := []string{
		"--- a/" + path,
		"+++ b/" + path,
		fmt.Sprintf("@@ %s entry in %s (action=%s; old values and secrets redacted) @@", p.Entry, p.Container, p.Action),
		fmt.Sprintf("+[%s.%s]", p.Container, p.Entry),
		fmt.Sprintf("+transport = %q", p.Transport),
	}
	if p.Type != "" {
		lines = append(lines, fmt.Sprintf("+type = %q", p.Type))
	}
	if p.Command != "" {
		lines = append(lines, fmt.Sprintf("+command = %q", p.Command))
	}
	if len(p.Args) > 0 {
		lines = append(lines, `+args = ["<redacted>"]`)
	}
	if p.URL != "" {
		lines = append(lines, fmt.Sprintf("+url = %q", p.URL))
	}
	if len(p.Headers) > 0 {
		quoted := make([]string, 0, len(p.Headers))
		for _, h := range p.Headers {
			quoted = append(quoted, fmt.Sprintf("%q", h))
		}
		lines = append(lines, "+headers = ["+strings.Join(quoted, ", ")+"] (names only; values redacted)")
	}
	if p.Enabled != nil {
		lines = append(lines, fmt.Sprintf("+enabled = %t", *p.Enabled))
	}
	return strings.Join(lines, "\n") + "\n"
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
