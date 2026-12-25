package cli

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/store"
	"github.com/Dvorinka/DiffOtter/internal/store/postgres"
)

func printPrincipalUsage(w io.Writer) {
	write(w,
		"Usage: diffotter principal <subcommand> [options]",
		"",
		"Subcommands:",
		"  create <name> [--dsn <dsn>] [--config <path>]",
		"  grant <name|id> --workspace <id|name> --capability read|review|operate [--repo <owner/repo>] [--dsn <dsn>]",
		"  list [--format text|json] [--dsn <dsn>]",
		"  revoke <name|id> [--workspace <id|name> --capability <cap> [--repo <owner/repo>]] [--dsn <dsn>]",
		"  link <name|id> --oidc-issuer <issuer> --oidc-subject <subject> [--dsn <dsn>]",
		"  unlink <name|id> [--dsn <dsn>]",
		"",
		"create prints the opaque dot_ bearer token once; only its SHA-256 digest",
		"is stored. grant adds a workspace-wide or repository-scoped capability;",
		"revoke without scope flags revokes the principal's token immediately, or",
		"with scope flags removes matching memberships. link associates the",
		"principal with an exact OIDC (issuer, subject) pair for single sign-on;",
		"unlink removes that association. Exit codes: 0 ok, 1 store failure or",
		"missing record, 2 invalid input or configuration.",
	)
}

func runPrincipal(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printPrincipalUsage(stderr)
		return 2
	}
	switch args[0] {
	case "create":
		return runPrincipalCreate(args[1:], stdout, stderr)
	case "grant":
		return runPrincipalGrant(args[1:], stdout, stderr)
	case "list":
		return runPrincipalList(args[1:], stdout, stderr)
	case "revoke":
		return runPrincipalRevoke(args[1:], stdout, stderr)
	case "link":
		return runPrincipalLink(args[1:], stdout, stderr)
	case "unlink":
		return runPrincipalUnlink(args[1:], stdout, stderr)
	case "help", "-h", "--help":
		printPrincipalUsage(stdout)
		return 0
	default:
		printf(stderr, "diffotter: unknown principal subcommand %q\n", args[0])
		printPrincipalUsage(stderr)
		return 2
	}
}

func openPrincipalStore(dsnFlag, configFlag string, stderr io.Writer) (*postgres.Store, int) {
	dsnValue := strings.TrimSpace(dsnFlag)
	if dsnValue == "" {
		opCfg, err := configstore.LoadEffective(strings.TrimSpace(configFlag))
		if err != nil {
			printf(stderr, "diffotter: %v\n", err)
			return nil, 2
		}
		dsnValue = strings.TrimSpace(opCfg.DSN)
	}
	if dsnValue == "" {
		write(stderr, "diffotter: --dsn is required")
		return nil, 2
	}
	pgStore, err := postgres.Open(dsnValue)
	if err != nil {
		printf(stderr, "diffotter: open postgres store: %s\n", redactedDSNError(err, dsnValue))
		return nil, 2
	}
	return pgStore, 0
}

func newPrincipalAuditEvent(action, target string) *store.AuditEvent {
	return &store.AuditEvent{
		Action: action, TargetType: "principal", TargetID: target,
		Outcome: store.AuditOutcomeFailure,
	}
}

func resolvePrincipalArg(ctx context.Context, pgStore *postgres.Store, arg string) (*store.Principal, error) {
	p, err := pgStore.GetPrincipal(ctx, store.ID(arg))
	if err == nil {
		return p, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	return pgStore.GetPrincipalByName(ctx, arg)
}

func generatePrincipalToken() (token, hash string, err error) {
	raw := make([]byte, 32)
	if _, err = rand.Read(raw); err != nil {
		return "", "", err
	}
	token = "dot_" + base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(token))
	return token, hex.EncodeToString(sum[:]), nil
}

func runPrincipalCreate(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("principal create", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printPrincipalUsage(stderr) }
	dsn := fs.String("dsn", "", "")
	configPath := fs.String("config", "", "")
	if err := fs.Parse(reorderFlagArgs(args, map[string]bool{"dsn": true, "config": true})); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 1 {
		write(stderr, "diffotter: principal create requires exactly one name")
		return 2
	}
	name := strings.TrimSpace(fs.Arg(0))
	if name == "" || strings.ContainsAny(name, " \t\r\n") {
		write(stderr, "diffotter: principal name must be a non-empty single token")
		return 2
	}
	pgStore, code := openPrincipalStore(*dsn, *configPath, stderr)
	if pgStore == nil {
		return code
	}
	defer func() { _ = pgStore.Close() }()
	auditEvent := newPrincipalAuditEvent("principal.create", name)
	defer func() { appendCLIAudit(context.Background(), pgStore, auditEvent) }()
	token, hash, err := generatePrincipalToken()
	if err != nil {
		printf(stderr, "diffotter: generate principal token: %v\n", err)
		return 1
	}
	principal := &store.Principal{Name: name, TokenHash: hash}
	if err := pgStore.CreatePrincipal(context.Background(), principal); err != nil {
		printf(stderr, "diffotter: create principal: %v\n", err)
		return 1
	}
	auditEvent.Outcome = store.AuditOutcomeSuccess
	auditEvent.TargetID = string(principal.ID)
	write(stdout,
		fmt.Sprintf("principal %s name=%s", principal.ID, principal.Name),
		fmt.Sprintf("token=%s", token),
	)
	printf(stderr, "diffotter: token shown once; store it securely\n")
	return 0
}

func runPrincipalGrant(args []string, stdout, stderr io.Writer) int {
	valueFlags := map[string]bool{"dsn": true, "config": true, "workspace": true, "repo": true, "capability": true}
	fs := flag.NewFlagSet("principal grant", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printPrincipalUsage(stderr) }
	dsn := fs.String("dsn", "", "")
	configPath := fs.String("config", "", "")
	workspace := fs.String("workspace", "", "")
	repo := fs.String("repo", "", "")
	capability := fs.String("capability", "", "")
	if err := fs.Parse(reorderFlagArgs(args, valueFlags)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 1 {
		write(stderr, "diffotter: principal grant requires exactly one principal name or id")
		return 2
	}
	capabilityValue := strings.TrimSpace(*capability)
	if !store.ValidMembershipCapability(capabilityValue) {
		write(stderr, "diffotter: --capability must be read, review, or operate")
		return 2
	}
	workspaceArg := strings.TrimSpace(*workspace)
	if workspaceArg == "" {
		write(stderr, "diffotter: --workspace is required")
		return 2
	}
	pgStore, code := openPrincipalStore(*dsn, *configPath, stderr)
	if pgStore == nil {
		return code
	}
	defer func() { _ = pgStore.Close() }()
	ctx := context.Background()
	principal, err := resolvePrincipalArg(ctx, pgStore, fs.Arg(0))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			printf(stderr, "diffotter: principal %q not found\n", fs.Arg(0))
		} else {
			printf(stderr, "diffotter: get principal: %v\n", err)
		}
		return 1
	}
	ws, err := pgStore.FindWorkspace(ctx, workspaceArg)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			printf(stderr, "diffotter: workspace %q not found\n", workspaceArg)
		} else {
			printf(stderr, "diffotter: get workspace: %v\n", err)
		}
		return 1
	}
	var repoID store.ID
	repoArg := strings.TrimSpace(*repo)
	if repoArg != "" {
		repos, err := pgStore.ListRepositories(ctx, ws.ID)
		if err != nil {
			printf(stderr, "diffotter: list repositories: %v\n", err)
			return 1
		}
		for _, candidate := range repos {
			if candidate.FullName == repoArg || string(candidate.ID) == repoArg {
				repoID = candidate.ID
				break
			}
		}
		if repoID == "" {
			printf(stderr, "diffotter: repository %q not found in workspace %s\n", repoArg, ws.ID)
			return 1
		}
	}
	membership, err := pgStore.CreateMembership(ctx, &store.Membership{
		PrincipalID:  principal.ID,
		WorkspaceID:  ws.ID,
		RepositoryID: repoID,
		Capability:   capabilityValue,
	})
	auditEvent := newPrincipalAuditEvent("principal.grant", string(principal.ID))
	auditEvent.WorkspaceID = ws.ID
	auditEvent.Detail = map[string]string{"capability": capabilityValue, "workspace": string(ws.ID)}
	if err != nil {
		appendCLIAudit(ctx, pgStore, auditEvent)
		printf(stderr, "diffotter: grant membership: %v\n", err)
		return 1
	}
	auditEvent.Outcome = store.AuditOutcomeSuccess
	appendCLIAudit(ctx, pgStore, auditEvent)
	scope := "*"
	if membership.RepositoryID != "" {
		scope = string(membership.RepositoryID)
	}
	write(stdout, fmt.Sprintf("membership %s principal=%s workspace=%s repo=%s capability=%s",
		membership.ID, principal.Name, membership.WorkspaceID, scope, membership.Capability))
	return 0
}

func runPrincipalList(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("principal list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printPrincipalUsage(stderr) }
	dsn := fs.String("dsn", "", "")
	configPath := fs.String("config", "", "")
	format := fs.String("format", "text", "")
	if err := fs.Parse(reorderFlagArgs(args, map[string]bool{"dsn": true, "config": true, "format": true})); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 {
		printf(stderr, "diffotter: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	fmtValue := strings.ToLower(strings.TrimSpace(*format))
	if fmtValue != "text" && fmtValue != "json" {
		write(stderr, "diffotter: --format must be text or json")
		return 2
	}
	pgStore, code := openPrincipalStore(*dsn, *configPath, stderr)
	if pgStore == nil {
		return code
	}
	defer func() { _ = pgStore.Close() }()
	ctx := context.Background()
	principals, err := pgStore.ListPrincipals(ctx)
	if err != nil {
		printf(stderr, "diffotter: list principals: %v\n", err)
		return 1
	}
	type jsonMembership struct {
		ID           store.ID `json:"id"`
		WorkspaceID  store.ID `json:"workspaceId"`
		RepositoryID store.ID `json:"repositoryId,omitempty"`
		Capability   string   `json:"capability"`
	}
	type jsonPrincipal struct {
		ID          store.ID         `json:"id"`
		Name        string           `json:"name"`
		RevokedAt   string           `json:"revokedAt,omitempty"`
		Memberships []jsonMembership `json:"memberships"`
	}
	if fmtValue == "json" {
		out := make([]jsonPrincipal, 0, len(principals))
		for _, p := range principals {
			memberships, err := pgStore.ListMemberships(ctx, p.ID)
			if err != nil {
				printf(stderr, "diffotter: list memberships: %v\n", err)
				return 1
			}
			jp := jsonPrincipal{ID: p.ID, Name: p.Name, Memberships: make([]jsonMembership, 0, len(memberships))}
			if p.RevokedAt != nil {
				jp.RevokedAt = p.RevokedAt.Format("2006-01-02T15:04:05Z07:00")
			}
			for _, m := range memberships {
				jp.Memberships = append(jp.Memberships, jsonMembership{ID: m.ID, WorkspaceID: m.WorkspaceID, RepositoryID: m.RepositoryID, Capability: m.Capability})
			}
			out = append(out, jp)
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(out); err != nil {
			printf(stderr, "diffotter: encode principals: %v\n", err)
			return 1
		}
		return 0
	}
	for _, p := range principals {
		status := "active"
		if p.RevokedAt != nil {
			status = "revoked"
		}
		write(stdout, fmt.Sprintf("principal %s name=%s status=%s", p.ID, p.Name, status))
		memberships, err := pgStore.ListMemberships(ctx, p.ID)
		if err != nil {
			printf(stderr, "diffotter: list memberships: %v\n", err)
			return 1
		}
		for _, m := range memberships {
			scope := "*"
			if m.RepositoryID != "" {
				scope = string(m.RepositoryID)
			}
			write(stdout, fmt.Sprintf("  membership %s workspace=%s repo=%s capability=%s", m.ID, m.WorkspaceID, scope, m.Capability))
		}
	}
	return 0
}

func runPrincipalRevoke(args []string, stdout, stderr io.Writer) int {
	valueFlags := map[string]bool{"dsn": true, "config": true, "workspace": true, "repo": true, "capability": true}
	fs := flag.NewFlagSet("principal revoke", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printPrincipalUsage(stderr) }
	dsn := fs.String("dsn", "", "")
	configPath := fs.String("config", "", "")
	workspace := fs.String("workspace", "", "")
	repo := fs.String("repo", "", "")
	capability := fs.String("capability", "", "")
	if err := fs.Parse(reorderFlagArgs(args, valueFlags)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 1 {
		write(stderr, "diffotter: principal revoke requires exactly one principal name or id")
		return 2
	}
	workspaceArg := strings.TrimSpace(*workspace)
	repoArg := strings.TrimSpace(*repo)
	capArg := strings.TrimSpace(*capability)
	scoped := workspaceArg != "" || repoArg != "" || capArg != ""
	if scoped {
		if workspaceArg == "" || capArg == "" {
			write(stderr, "diffotter: scoped revoke requires --workspace and --capability")
			return 2
		}
		if !store.ValidMembershipCapability(capArg) {
			write(stderr, "diffotter: --capability must be read, review, or operate")
			return 2
		}
	}
	pgStore, code := openPrincipalStore(*dsn, *configPath, stderr)
	if pgStore == nil {
		return code
	}
	defer func() { _ = pgStore.Close() }()
	ctx := context.Background()
	principal, err := resolvePrincipalArg(ctx, pgStore, fs.Arg(0))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			printf(stderr, "diffotter: principal %q not found\n", fs.Arg(0))
		} else {
			printf(stderr, "diffotter: get principal: %v\n", err)
		}
		return 1
	}
	if !scoped {
		revoked, err := pgStore.RevokePrincipal(ctx, principal.ID)
		auditEvent := newPrincipalAuditEvent("principal.revoke", string(principal.ID))
		if err != nil {
			appendCLIAudit(ctx, pgStore, auditEvent)
			printf(stderr, "diffotter: revoke principal: %v\n", err)
			return 1
		}
		auditEvent.Outcome = store.AuditOutcomeSuccess
		appendCLIAudit(ctx, pgStore, auditEvent)
		write(stdout, fmt.Sprintf("principal %s name=%s status=revoked", revoked.ID, revoked.Name))
		return 0
	}
	ws, err := pgStore.FindWorkspace(ctx, workspaceArg)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			printf(stderr, "diffotter: workspace %q not found\n", workspaceArg)
		} else {
			printf(stderr, "diffotter: get workspace: %v\n", err)
		}
		return 1
	}
	var repoID store.ID
	if repoArg != "" {
		repos, err := pgStore.ListRepositories(ctx, ws.ID)
		if err != nil {
			printf(stderr, "diffotter: list repositories: %v\n", err)
			return 1
		}
		for _, candidate := range repos {
			if candidate.FullName == repoArg || string(candidate.ID) == repoArg {
				repoID = candidate.ID
				break
			}
		}
		if repoID == "" {
			printf(stderr, "diffotter: repository %q not found in workspace %s\n", repoArg, ws.ID)
			return 1
		}
	}
	memberships, err := pgStore.ListMemberships(ctx, principal.ID)
	if err != nil {
		printf(stderr, "diffotter: list memberships: %v\n", err)
		return 1
	}
	auditEvent := newPrincipalAuditEvent("principal.revoke", string(principal.ID))
	auditEvent.WorkspaceID = ws.ID
	auditEvent.Detail = map[string]string{"capability": capArg, "workspace": string(ws.ID)}
	removed := 0
	for _, m := range memberships {
		if m.WorkspaceID != ws.ID || m.Capability != capArg {
			continue
		}
		if repoArg != "" {
			if m.RepositoryID != repoID {
				continue
			}
		} else if m.RepositoryID != "" {
			continue
		}
		if err := pgStore.DeleteMembership(ctx, m.ID); err != nil {
			appendCLIAudit(ctx, pgStore, auditEvent)
			printf(stderr, "diffotter: revoke membership %s: %v\n", m.ID, err)
			return 1
		}
		removed++
	}
	auditEvent.Outcome = store.AuditOutcomeSuccess
	appendCLIAudit(ctx, pgStore, auditEvent)
	write(stdout, fmt.Sprintf("revoked %d membership(s) for %s", removed, principal.Name))
	return 0
}

func runPrincipalLink(args []string, stdout, stderr io.Writer) int {
	valueFlags := map[string]bool{"dsn": true, "config": true, "oidc-issuer": true, "oidc-subject": true}
	fs := flag.NewFlagSet("principal link", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printPrincipalUsage(stderr) }
	dsn := fs.String("dsn", "", "")
	configPath := fs.String("config", "", "")
	oidcIssuer := fs.String("oidc-issuer", "", "")
	oidcSubject := fs.String("oidc-subject", "", "")
	if err := fs.Parse(reorderFlagArgs(args, valueFlags)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 1 {
		write(stderr, "diffotter: principal link requires exactly one principal name or id")
		return 2
	}
	issuer := strings.TrimSpace(*oidcIssuer)
	subject := strings.TrimSpace(*oidcSubject)
	if issuer == "" || subject == "" {
		write(stderr, "diffotter: --oidc-issuer and --oidc-subject are both required")
		return 2
	}
	pgStore, code := openPrincipalStore(*dsn, *configPath, stderr)
	if pgStore == nil {
		return code
	}
	defer func() { _ = pgStore.Close() }()
	ctx := context.Background()
	principal, err := resolvePrincipalArg(ctx, pgStore, fs.Arg(0))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			printf(stderr, "diffotter: principal %q not found\n", fs.Arg(0))
		} else {
			printf(stderr, "diffotter: get principal: %v\n", err)
		}
		return 1
	}
	updated, err := pgStore.SetPrincipalOIDC(ctx, principal.ID, issuer, subject)
	auditEvent := newPrincipalAuditEvent("principal.link", string(principal.ID))
	auditEvent.Detail = map[string]string{"method": "oidc"}
	if err != nil {
		appendCLIAudit(ctx, pgStore, auditEvent)
		printf(stderr, "diffotter: link principal: %v\n", err)
		return 1
	}
	auditEvent.Outcome = store.AuditOutcomeSuccess
	appendCLIAudit(ctx, pgStore, auditEvent)
	write(stdout, fmt.Sprintf("principal %s name=%s oidc_issuer=%s oidc_subject=%s",
		updated.ID, updated.Name, updated.OIDCIssuer, updated.OIDCSubject))
	return 0
}

func runPrincipalUnlink(args []string, stdout, stderr io.Writer) int {
	valueFlags := map[string]bool{"dsn": true, "config": true}
	fs := flag.NewFlagSet("principal unlink", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printPrincipalUsage(stderr) }
	dsn := fs.String("dsn", "", "")
	configPath := fs.String("config", "", "")
	if err := fs.Parse(reorderFlagArgs(args, valueFlags)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 1 {
		write(stderr, "diffotter: principal unlink requires exactly one principal name or id")
		return 2
	}
	pgStore, code := openPrincipalStore(*dsn, *configPath, stderr)
	if pgStore == nil {
		return code
	}
	defer func() { _ = pgStore.Close() }()
	ctx := context.Background()
	principal, err := resolvePrincipalArg(ctx, pgStore, fs.Arg(0))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			printf(stderr, "diffotter: principal %q not found\n", fs.Arg(0))
		} else {
			printf(stderr, "diffotter: get principal: %v\n", err)
		}
		return 1
	}
	updated, err := pgStore.SetPrincipalOIDC(ctx, principal.ID, "", "")
	auditEvent := newPrincipalAuditEvent("principal.unlink", string(principal.ID))
	auditEvent.Detail = map[string]string{"method": "oidc"}
	if err != nil {
		appendCLIAudit(ctx, pgStore, auditEvent)
		printf(stderr, "diffotter: unlink principal: %v\n", err)
		return 1
	}
	auditEvent.Outcome = store.AuditOutcomeSuccess
	appendCLIAudit(ctx, pgStore, auditEvent)
	write(stdout, fmt.Sprintf("principal %s name=%s oidc unlinked", updated.ID, updated.Name))
	return 0
}
