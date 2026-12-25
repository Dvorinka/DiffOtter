package impact

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

// ReleaseNotesSchemaVersion is the release notes JSON schema version.
const ReleaseNotesSchemaVersion = 1

// Category names in fixed output order.
const (
	CategoryFeatures        = "features"
	CategoryFixes           = "fixes"
	CategoryPerformance     = "performance"
	CategoryDocs            = "docs"
	CategoryTests           = "tests"
	CategoryRefactorsChores = "refactors/chores"
	CategoryOther           = "other"
)

// categoryOrder is the deterministic category output order.
var categoryOrder = []string{
	CategoryFeatures, CategoryFixes, CategoryPerformance, CategoryDocs,
	CategoryTests, CategoryRefactorsChores, CategoryOther,
}

// OpenFindingsDefinition states exactly which stored findings count as open.
const OpenFindingsDefinition = "stored findings whose disposition is neither dismissed nor resolved (untriaged, open or accepted); dismissed and resolved findings are excluded"

const (
	maxOpenFindings = 200
	maxMessageRunes = 280
)

// CommitRef links one commit in the notes.
type CommitRef struct {
	SHA      string `json:"sha"`
	ShortSHA string `json:"shortSha"`
	Subject  string `json:"subject"`
}

// Category groups commits of one conventional-commit class.
type Category struct {
	Name    string      `json:"name"`
	Commits []CommitRef `json:"commits"`
}

// MigrationCommit links one migration touch to its commit.
type MigrationCommit struct {
	SHA      string `json:"sha"`
	ShortSHA string `json:"shortSha"`
	Subject  string `json:"subject"`
	Status   string `json:"status"`
}

// MigrationNote links one migration file to the commits that touched it.
type MigrationNote struct {
	Name    string            `json:"name"`
	Order   int               `json:"order"`
	Commits []MigrationCommit `json:"commits"`
}

// FindingNote is one open finding linked to its snapshot head commit.
type FindingNote struct {
	ID           string `json:"id"`
	Severity     string `json:"severity"`
	Category     string `json:"category"`
	Message      string `json:"message"`
	Path         string `json:"path,omitempty"`
	Repository   string `json:"repository"`
	SnapshotHead string `json:"snapshotHead"`
	RunID        string `json:"runId"`
}

// OpenFindings is the findings section of the notes.
type OpenFindings struct {
	Included   bool          `json:"included"`
	Reason     string        `json:"reason,omitempty"`
	Definition string        `json:"definition,omitempty"`
	Truncated  bool          `json:"truncated,omitempty"`
	Findings   []FindingNote `json:"findings"`
}

// ReleaseNotes is the deterministic release notes report. It contains no
// timestamps, no author identities and no per-developer aggregation; every
// list is sorted so repeated runs over unchanged tags are byte-identical.
type ReleaseNotes struct {
	SchemaVersion int             `json:"schemaVersion"`
	Repository    string          `json:"repository"`
	From          Ref             `json:"from"`
	To            Ref             `json:"to"`
	Categories    []Category      `json:"categories"`
	Migrations    []MigrationNote `json:"migrations"`
	OpenFindings  OpenFindings    `json:"openFindings"`
}

// ShortSHA returns the first 12 hex characters of a commit SHA.
func ShortSHA(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

// CategorizeSubject maps a commit subject to its deterministic category using
// conventional commit prefixes when present, and "other" otherwise.
func CategorizeSubject(subject string) string {
	type_, rest, found := strings.Cut(subject, ":")
	if !found {
		return CategoryOther
	}
	// A breaking-change marker "!" before the colon is part of the type token.
	type_ = strings.TrimSuffix(strings.TrimSpace(type_), "!")
	// Strip an optional scope: "fix(core): x" -> type "fix".
	if idx := strings.Index(type_, "("); idx >= 0 {
		if !strings.HasSuffix(type_, ")") {
			return CategoryOther
		}
		type_ = type_[:idx]
	}
	type_ = strings.ToLower(strings.TrimSpace(type_))
	rest = strings.TrimSpace(rest)
	if type_ == "" || rest == "" {
		return CategoryOther
	}
	switch type_ {
	case "feat":
		return CategoryFeatures
	case "fix":
		return CategoryFixes
	case "perf":
		return CategoryPerformance
	case "docs":
		return CategoryDocs
	case "test":
		return CategoryTests
	case "refactor", "chore", "style", "build", "ci":
		return CategoryRefactorsChores
	default:
		return CategoryOther
	}
}

// BuildReleaseNotes produces the git-derived sections of the release notes
// for the tag range from..to. Author identities are never read.
func BuildReleaseNotes(g Git, repo, from, to string) (*ReleaseNotes, error) {
	fromRef := strings.TrimSpace(from)
	toRef := strings.TrimSpace(to)
	if err := ValidateRef(fromRef); err != nil {
		return nil, err
	}
	if err := ValidateRef(toRef); err != nil {
		return nil, err
	}
	fromSHA, err := g.ResolveCommit(fromRef)
	if err != nil {
		return nil, fmt.Errorf("from tag: %w", err)
	}
	toSHA, err := g.ResolveCommit(toRef)
	if err != nil {
		return nil, fmt.Errorf("to tag: %w", err)
	}
	ancestor, err := g.IsAncestor(fromSHA, toSHA)
	if err != nil {
		return nil, err
	}
	if !ancestor {
		return nil, fmt.Errorf("%w: %s is not an ancestor of %s", ErrInvalidInput, fromRef, toRef)
	}

	notes := &ReleaseNotes{
		SchemaVersion: ReleaseNotesSchemaVersion,
		Repository:    repo,
		From:          Ref{Ref: fromRef, SHA: fromSHA},
		To:            Ref{Ref: toRef, SHA: toSHA},
		Categories:    []Category{},
		Migrations:    []MigrationNote{},
		OpenFindings:  OpenFindings{Included: false, Findings: []FindingNote{}},
	}

	entries, err := g.LogRange(fromSHA, toSHA, "", false)
	if err != nil {
		return nil, fmt.Errorf("git log %s..%s: %w", fromSHA, toSHA, err)
	}
	byCategory := map[string][]CommitRef{}
	for _, e := range entries {
		cat := CategorizeSubject(e.Subject)
		byCategory[cat] = append(byCategory[cat], CommitRef{
			SHA: e.SHA, ShortSHA: ShortSHA(e.SHA), Subject: e.Subject,
		})
	}
	for _, name := range categoryOrder {
		commits := byCategory[name]
		if len(commits) == 0 {
			continue
		}
		notes.Categories = append(notes.Categories, Category{Name: name, Commits: commits})
	}
	// Restore chronological-then-hash order inside each category using the
	// log timestamps.
	timestamps := map[string]int64{}
	for _, e := range entries {
		timestamps[e.SHA] = e.Timestamp
	}
	for ci := range notes.Categories {
		commits := notes.Categories[ci].Commits
		sort.Slice(commits, func(i, j int) bool {
			ti, tj := timestamps[commits[i].SHA], timestamps[commits[j].SHA]
			if ti != tj {
				return ti < tj
			}
			return commits[i].SHA < commits[j].SHA
		})
	}

	migrationEntries, err := g.LogRange(fromSHA, toSHA, migrationsDir, true)
	if err != nil {
		return nil, fmt.Errorf("git log migrations %s..%s: %w", fromSHA, toSHA, err)
	}
	byMigration := map[string][]MigrationCommit{}
	migrationTS := map[string]int64{}
	for _, e := range migrationEntries {
		migrationTS[e.SHA] = e.Timestamp
		for _, f := range e.Files {
			name := f.Path
			if idx := strings.LastIndex(name, "/"); idx >= 0 {
				name = name[idx+1:]
			}
			byMigration[name] = append(byMigration[name], MigrationCommit{
				SHA: e.SHA, ShortSHA: ShortSHA(e.SHA), Subject: e.Subject, Status: f.Status,
			})
		}
	}
	names := make([]string, 0, len(byMigration))
	for name := range byMigration {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		oi, oj := migrationOrder(names[i]), migrationOrder(names[j])
		if oi != oj {
			if oi == 0 {
				return false
			}
			if oj == 0 {
				return true
			}
			return oi < oj
		}
		return names[i] < names[j]
	})
	for _, name := range names {
		commits := byMigration[name]
		sort.Slice(commits, func(i, j int) bool {
			ti, tj := migrationTS[commits[i].SHA], migrationTS[commits[j].SHA]
			if ti != tj {
				return ti < tj
			}
			return commits[i].SHA < commits[j].SHA
		})
		notes.Migrations = append(notes.Migrations, MigrationNote{
			Name: name, Order: migrationOrder(name), Commits: commits,
		})
	}
	return notes, nil
}

// FindingSource is the read-only store surface needed to collect open
// findings. postgres.Store implements it.
type FindingSource interface {
	ListWorkspaces(ctx context.Context) ([]*store.Workspace, error)
	ListRepositories(ctx context.Context, workspaceID store.ID) ([]*store.Repository, error)
	ListSnapshotsMeta(ctx context.Context, repositoryID store.ID) ([]*store.Snapshot, error)
	ListRunsBySnapshot(ctx context.Context, snapshotID store.ID) ([]*store.Run, error)
	ListFindings(ctx context.Context, runID store.ID) ([]*store.Finding, error)
}

// CollectOpenFindings reads stored findings whose snapshot head commit is in
// headSHAs and whose disposition is neither dismissed nor resolved. Output is
// bounded and sorted; messages are truncated and only the first evidence path
// is included, never source text.
func CollectOpenFindings(ctx context.Context, src FindingSource, headSHAs map[string]bool) ([]FindingNote, bool, error) {
	out := []FindingNote{}
	truncated := false
	stop := false

	workspaces, err := src.ListWorkspaces(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("list workspaces: %w", err)
	}
	for _, ws := range workspaces {
		if stop {
			break
		}
		repos, err := src.ListRepositories(ctx, ws.ID)
		if err != nil {
			return nil, false, fmt.Errorf("list repositories: %w", err)
		}
		for _, repo := range repos {
			if stop {
				break
			}
			snapshots, err := src.ListSnapshotsMeta(ctx, repo.ID)
			if err != nil {
				return nil, false, fmt.Errorf("list snapshots: %w", err)
			}
			for _, snap := range snapshots {
				if stop {
					break
				}
				if snap.Head == "" || !headSHAs[snap.Head] {
					continue
				}
				runs, err := src.ListRunsBySnapshot(ctx, snap.ID)
				if err != nil {
					return nil, false, fmt.Errorf("list runs: %w", err)
				}
				for _, run := range runs {
					if stop {
						break
					}
					findings, err := src.ListFindings(ctx, run.ID)
					if err != nil {
						return nil, false, fmt.Errorf("list findings: %w", err)
					}
					for _, f := range findings {
						if f.Disposition == store.DispositionDismissed || f.Disposition == store.DispositionResolved {
							continue
						}
						if len(out) >= maxOpenFindings {
							truncated = true
							stop = true
							break
						}
						note := FindingNote{
							ID:           string(f.ID),
							Severity:     string(f.Severity),
							Category:     f.Category,
							Message:      truncateRunes(f.Message, maxMessageRunes),
							Repository:   repo.FullName,
							SnapshotHead: snap.Head,
							RunID:        string(run.ID),
						}
						if len(f.Evidence) > 0 {
							note.Path = f.Evidence[0].Path
						}
						out = append(out, note)
					}
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Repository != b.Repository {
			return a.Repository < b.Repository
		}
		if a.SnapshotHead != b.SnapshotHead {
			return a.SnapshotHead < b.SnapshotHead
		}
		if severityRank(a.Severity) != severityRank(b.Severity) {
			return severityRank(a.Severity) < severityRank(b.Severity)
		}
		if a.Category != b.Category {
			return a.Category < b.Category
		}
		return a.ID < b.ID
	})
	return out, truncated, nil
}

func severityRank(severity string) int {
	switch severity {
	case "error":
		return 0
	case "warning":
		return 1
	case "info":
		return 2
	default:
		return 3
	}
}

// truncateRunes shortens s to at most n runes, appending an ellipsis marker
// when truncated.
func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	runes := []rune(s)
	return string(runes[:n]) + "..."
}

// RenderNotesText renders release notes as readable deterministic text.
func RenderNotesText(notes *ReleaseNotes) string {
	var b strings.Builder
	fmt.Fprintf(&b, "release notes: %s (%s) .. %s (%s)\n", notes.From.Ref, notes.From.SHA, notes.To.Ref, notes.To.SHA)
	fmt.Fprintf(&b, "repository: %s\n\n", notes.Repository)
	b.WriteString("changes:\n")
	if len(notes.Categories) == 0 {
		b.WriteString("  none\n")
	}
	for _, c := range notes.Categories {
		fmt.Fprintf(&b, "  %s:\n", c.Name)
		for _, commit := range c.Commits {
			fmt.Fprintf(&b, "    %s %s\n", commit.ShortSHA, commit.Subject)
		}
	}
	b.WriteString("\nmigrations:\n")
	if len(notes.Migrations) == 0 {
		b.WriteString("  none\n")
	}
	for _, m := range notes.Migrations {
		fmt.Fprintf(&b, "  %s (order %d):\n", m.Name, m.Order)
		for _, c := range m.Commits {
			fmt.Fprintf(&b, "    %s %s [%s] %s\n", c.ShortSHA, c.Status, c.SHA, c.Subject)
		}
	}
	b.WriteString("\nopen findings:\n")
	of := notes.OpenFindings
	if !of.Included {
		fmt.Fprintf(&b, "  not included: %s\n", of.Reason)
	} else {
		fmt.Fprintf(&b, "  definition: %s\n", of.Definition)
		if len(of.Findings) == 0 {
			b.WriteString("  none\n")
		}
		for _, f := range of.Findings {
			fmt.Fprintf(&b, "  [%s] %s %s: %s (%s, head %s, run %s)\n",
				f.Severity, f.Category, f.ID, f.Message, f.Repository, ShortSHA(f.SnapshotHead), f.RunID)
		}
		if of.Truncated {
			fmt.Fprintf(&b, "  ... truncated at %d findings\n", maxOpenFindings)
		}
	}
	return b.String()
}

// RenderNotesMarkdown renders release notes as deterministic Markdown.
func RenderNotesMarkdown(notes *ReleaseNotes) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Release notes: %s to %s\n\n", notes.From.Ref, notes.To.Ref)
	fmt.Fprintf(&b, "- From: `%s` (%s)\n", notes.From.Ref, notes.From.SHA)
	fmt.Fprintf(&b, "- To: `%s` (%s)\n", notes.To.Ref, notes.To.SHA)
	fmt.Fprintf(&b, "- Repository: `%s`\n\n", notes.Repository)
	b.WriteString("## Changes\n\n")
	if len(notes.Categories) == 0 {
		b.WriteString("No commits in range.\n\n")
	}
	for _, c := range notes.Categories {
		fmt.Fprintf(&b, "### %s\n\n", c.Name)
		for _, commit := range c.Commits {
			fmt.Fprintf(&b, "- `%s` %s\n", commit.ShortSHA, escapeMarkdown(commit.Subject))
		}
		b.WriteString("\n")
	}
	b.WriteString("## Migrations\n\n")
	if len(notes.Migrations) == 0 {
		b.WriteString("No migrations touched in range.\n\n")
	}
	for _, m := range notes.Migrations {
		fmt.Fprintf(&b, "### %s (order %d)\n\n", m.Name, m.Order)
		for _, c := range m.Commits {
			fmt.Fprintf(&b, "- `%s` %s: %s (%s)\n", c.ShortSHA, c.Status, escapeMarkdown(c.Subject), c.SHA)
		}
		b.WriteString("\n")
	}
	b.WriteString("## Open findings\n\n")
	of := notes.OpenFindings
	if !of.Included {
		fmt.Fprintf(&b, "Not included: %s\n", of.Reason)
	} else {
		fmt.Fprintf(&b, "Definition: %s\n\n", of.Definition)
		if len(of.Findings) == 0 {
			b.WriteString("No open findings linked to commits in range.\n")
		}
		for _, f := range of.Findings {
			fmt.Fprintf(&b, "- [%s] %s `%s`: %s (%s, head `%s`, run `%s`)\n",
				f.Severity, f.Category, f.ID, escapeMarkdown(f.Message), f.Repository, ShortSHA(f.SnapshotHead), f.RunID)
		}
		if of.Truncated {
			fmt.Fprintf(&b, "\nTruncated at %d findings.\n", maxOpenFindings)
		}
	}
	return b.String()
}

// escapeMarkdown escapes characters that would break Markdown list text.
func escapeMarkdown(s string) string {
	replacer := strings.NewReplacer(
		"\\", "\\\\",
		"`", "\\`",
		"*", "\\*",
		"_", "\\_",
		"[", "\\[",
		"]", "\\]",
		"<", "\\<",
		">", "\\>",
	)
	return replacer.Replace(s)
}
