// Package quality implements DiffOtter's offline synthetic review-quality
// corpus and deterministic calibration report. It runs the existing
// deterministic engine, snapshot construction, SARIF ingestion and prompt
// renderer over embedded synthetic fixtures and measures precision, recall,
// duplicate suppression, labeling and citation accuracy, no-actionable rate,
// unsupported-language handling and incomplete-reporting honesty. No model,
// provider or network is involved; token cost is explicitly unknown.
package quality

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

const (
	// CorpusSchemaVersion is the corpus manifest schema this build reads.
	CorpusSchemaVersion = 1
	// MaxCorpusBytes bounds a corpus manifest document.
	MaxCorpusBytes = 1024 * 1024
	// MaxCases bounds the number of cases in one corpus.
	MaxCases = 200
	// MaxCaseIDBytes bounds one case identifier.
	MaxCaseIDBytes = 128
	// MaxDescriptionBytes bounds one case or finding description.
	MaxDescriptionBytes = 2000
	// MaxPatchBytes bounds one fixture patch file.
	MaxPatchBytes = 256 * 1024
	// MaxSARIFBytes bounds one fixture SARIF file.
	MaxSARIFBytes = 256 * 1024
	// MaxFilesPerCase bounds snapshot file entries per case.
	MaxFilesPerCase = 500
	// MaxExpectedFindings bounds expected findings per case.
	MaxExpectedFindings = 100
	// MaxLabelsPerCase bounds research/value labels per case or finding.
	MaxLabelsPerCase = 16
	// MaxIncompleteReasons bounds incomplete reasons per case.
	MaxIncompleteReasons = 16
)

//go:embed testdata
var embeddedTestdata embed.FS

// Case kinds classify what a corpus case exercises.
const (
	KindClean       = "clean"       // no actionable findings expected
	KindBug         = "bug"         // deterministic bugs expected to be detected
	KindNoisy       = "noisy"       // large/noisy diff
	KindGenerated   = "generated"   // generated/test/docs-only changes
	KindDuplicate   = "duplicate"   // duplicate finding inputs (engine/SARIF merge)
	KindRegression  = "regression"  // regression cases for previously fixed defects
	KindUnsupported = "unsupported" // language without deterministic analyzer coverage
	KindIncomplete  = "incomplete"  // intentionally incomplete snapshot
)

// ResearchLabels are the research-motivated category labels applied to cases
// and expected findings. They are motivated by public review-tool category
// taxonomies; no proprietary prompts or code are copied.
var ResearchLabels = map[string]bool{
	"functional_correctness": true,
	"data_integrity":         true,
	"stability_availability": true,
	"security":               true,
	"performance":            true,
	"maintainability":        true,
}

// ValueLabels are the optional value/effort labels applied to expected findings.
var ValueLabels = map[string]bool{
	"quick_win":   true,
	"low_value":   true,
	"moderate":    true,
	"high_effort": true,
}

// Corpus is a validated offline synthetic evaluation corpus.
type Corpus struct {
	SchemaVersion int          `json:"schemaVersion"`
	Name          string       `json:"name"`
	Description   string       `json:"description"`
	Cases         []CorpusCase `json:"cases"`

	// digest is the deterministic SHA-256 over the canonical corpus content.
	digest string
	// source labels where the corpus was loaded from.
	source string
}

// CorpusCase is one synthetic evaluation case.
type CorpusCase struct {
	ID                string         `json:"id"`
	Kind              string         `json:"kind"`
	Description       string         `json:"description"`
	Labels            []string       `json:"labels,omitempty"`
	PatchFile         string         `json:"patchFile"`
	SARIFFile         string         `json:"sarifFile,omitempty"`
	Files             []CorpusFile   `json:"files"`
	Complete          bool           `json:"complete"`
	IncompleteReasons []string       `json:"incompleteReasons,omitempty"`
	Expected          ExpectedResult `json:"expected"`

	// resolved content loaded during validation.
	patch []byte
	sarif []byte
}

// CorpusFile describes one changed file in the synthetic snapshot.
type CorpusFile struct {
	Path    string `json:"path"`
	OldPath string `json:"oldPath,omitempty"`
	Status  string `json:"status"`
	Added   int    `json:"added"`
	Deleted int    `json:"deleted"`
	Binary  bool   `json:"binary,omitempty"`
	Skipped bool   `json:"skipped,omitempty"`
}

// ExpectedResult is the expected deterministic engine outcome for a case.
type ExpectedResult struct {
	State                 string            `json:"state"`
	Verdict               string            `json:"verdict"`
	Findings              []ExpectedFinding `json:"findings"`
	AbsentCategories      []string          `json:"absentCategories,omitempty"`
	NotAnalysedExtensions []string          `json:"notAnalysedExtensions,omitempty"`
}

// ExpectedFinding is one finding the deterministic engine must produce.
type ExpectedFinding struct {
	Severity        string   `json:"severity"`
	Category        string   `json:"category"`
	Path            string   `json:"path"`
	Side            string   `json:"side,omitempty"`
	StartLine       int      `json:"startLine"`
	EndLine         int      `json:"endLine,omitempty"`
	MessageContains string   `json:"messageContains,omitempty"`
	Labels          []string `json:"labels,omitempty"`
}

// Digest returns the deterministic corpus content digest.
func (c *Corpus) Digest() string { return c.digest }

// Source returns where the corpus was loaded from.
func (c *Corpus) Source() string { return c.source }

// LoadEmbedded loads and validates the embedded synthetic corpus.
func LoadEmbedded() (*Corpus, error) {
	data, err := embeddedTestdata.ReadFile("testdata/corpus.json")
	if err != nil {
		return nil, fmt.Errorf("read embedded corpus: %w", err)
	}
	return loadCorpus(data, "embedded", func(name string) ([]byte, error) {
		return embeddedTestdata.ReadFile("testdata/" + name)
	})
}

// LoadFile loads and validates a corpus from a directory on disk. The
// directory must contain corpus.json plus the referenced patch/SARIF files.
// The directory is bounded and validated for tests and custom corpora.
func LoadFile(dir string) (*Corpus, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("stat corpus directory: %w", err)
	}
	if !info.IsDir() {
		return nil, errors.New("corpus path is not a directory")
	}
	data, err := readBounded(filepath.Join(dir, "corpus.json"), MaxCorpusBytes)
	if err != nil {
		return nil, fmt.Errorf("read corpus manifest: %w", err)
	}
	return loadCorpus(data, dir, func(name string) ([]byte, error) {
		clean := filepath.Clean(name)
		if clean != name || strings.HasPrefix(clean, "..") || filepath.IsAbs(clean) {
			return nil, fmt.Errorf("unsafe corpus file reference %q", name)
		}
		return readBounded(filepath.Join(dir, clean), MaxPatchBytes)
	})
}

// readBounded reads a file within the given byte limit.
func readBounded(path string, limit int64) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, fmt.Errorf("%s is a directory", path)
	}
	if info.Size() > limit {
		return nil, fmt.Errorf("%s is %d bytes (limit %d)", path, info.Size(), limit)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s is %d bytes (limit %d)", path, len(data), limit)
	}
	return data, nil
}

func loadCorpus(data []byte, source string, readFile func(name string) ([]byte, error)) (*Corpus, error) {
	if len(data) == 0 {
		return nil, errors.New("corpus manifest is empty")
	}
	if len(data) > MaxCorpusBytes {
		return nil, fmt.Errorf("corpus manifest is %d bytes (limit %d)", len(data), MaxCorpusBytes)
	}
	if !utf8.Valid(data) {
		return nil, errors.New("corpus manifest is not valid UTF-8")
	}
	var raw corpusJSON
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&raw); err != nil {
		return nil, fmt.Errorf("malformed corpus JSON: %w", err)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, errors.New("corpus manifest has trailing data after the JSON document")
	}
	c := &Corpus{
		SchemaVersion: raw.SchemaVersion,
		Name:          raw.Name,
		Description:   raw.Description,
		Cases:         make([]CorpusCase, 0, len(raw.Cases)),
		source:        source,
	}
	if err := c.validate(raw, readFile); err != nil {
		return nil, err
	}
	c.digest = c.computeDigest()
	return c, nil
}

// corpusJSON is the strict decoding shape; unknown fields are rejected.
type corpusJSON struct {
	SchemaVersion int              `json:"schemaVersion"`
	Name          string           `json:"name"`
	Description   string           `json:"description"`
	Cases         []corpusCaseJSON `json:"cases"`
}

type corpusCaseJSON struct {
	ID                string             `json:"id"`
	Kind              string             `json:"kind"`
	Description       string             `json:"description"`
	Labels            []string           `json:"labels"`
	PatchFile         string             `json:"patchFile"`
	SARIFFile         string             `json:"sarifFile"`
	Files             []corpusFileJSON   `json:"files"`
	Complete          bool               `json:"complete"`
	IncompleteReasons []string           `json:"incompleteReasons"`
	Expected          expectedResultJSON `json:"expected"`
}

type corpusFileJSON struct {
	Path    string `json:"path"`
	OldPath string `json:"oldPath"`
	Status  string `json:"status"`
	Added   int    `json:"added"`
	Deleted int    `json:"deleted"`
	Binary  bool   `json:"binary"`
	Skipped bool   `json:"skipped"`
}

type expectedResultJSON struct {
	State                 string                `json:"state"`
	Verdict               string                `json:"verdict"`
	Findings              []expectedFindingJSON `json:"findings"`
	AbsentCategories      []string              `json:"absentCategories"`
	NotAnalysedExtensions []string              `json:"notAnalysedExtensions"`
}

type expectedFindingJSON struct {
	Severity        string   `json:"severity"`
	Category        string   `json:"category"`
	Path            string   `json:"path"`
	Side            string   `json:"side"`
	StartLine       int      `json:"startLine"`
	EndLine         int      `json:"endLine"`
	MessageContains string   `json:"messageContains"`
	Labels          []string `json:"labels"`
}

var validKinds = map[string]bool{
	KindClean: true, KindBug: true, KindNoisy: true, KindGenerated: true,
	KindDuplicate: true, KindRegression: true, KindUnsupported: true, KindIncomplete: true,
}

var validStatuses = map[string]bool{
	"added": true, "modified": true, "deleted": true,
	"renamed": true, "copied": true, "type_changed": true,
}

var validSeverities = map[string]bool{
	"info": true, "warning": true, "error": true,
}

var validSides = map[string]bool{
	"new": true, "old": true, "": true,
}

// syntheticMarkers mark fixture content as obviously fake. Secret-like or
// PII-like matches must carry one of these markers or be uniformly
// repetitive to be accepted as synthetic.
var syntheticMarkers = []string{
	"SYNTHETIC", "synthetic", "FAKE", "fake", "TEST", "test",
	"EXAMPLE", "example", "PLACEHOLDER", "placeholder", "DUMMY", "dummy",
	"SAMPLE", "sample", "REDACTED", "redacted", "XXX", "xxx",
	"000", "AAA", "111", "TODO", "FIXME", "CHANGEME", "changeme",
}

var (
	reEmailLike  = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	rePrivateKey = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`)
	reSecretLike = regexp.MustCompile(
		`\b(?:gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|` +
			`(?:AKIA|ASIA)[0-9A-Z]{16}|AIza[0-9A-Za-z_-]{20,}|` +
			`xox[baprs]-[A-Za-z0-9-]{10,}|(?:sk|rk)_live_[0-9A-Za-z]{12,}|` +
			`sk-(?:proj-|ant-)?[A-Za-z0-9_-]{16,}|glpat-[A-Za-z0-9_-]{16,}|` +
			`npm_[A-Za-z0-9]{20,}|pypi-AgEIcHlwaS5vcmc[A-Za-z0-9_-]{16,})\b`)
	reIPLike = regexp.MustCompile(`\b\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}\b`)
)

// reservedDomains are email/IP domains always accepted as synthetic.
var reservedDomains = map[string]bool{
	"example.com": true, "example.invalid": true, "example.org": true,
	"example.net": true, "test.invalid": true, "localhost": true,
	"synthetic.invalid": true,
}

func (c *Corpus) validate(raw corpusJSON, readFile func(name string) ([]byte, error)) error {
	var problems []error
	add := func(format string, args ...any) {
		problems = append(problems, fmt.Errorf(format, args...))
	}

	if raw.SchemaVersion != CorpusSchemaVersion {
		add("schemaVersion %d is not supported (want %d)", raw.SchemaVersion, CorpusSchemaVersion)
	}
	if strings.TrimSpace(raw.Name) == "" {
		add("name is required")
	}
	if len(raw.Name) > 256 {
		add("name exceeds 256 bytes")
	}
	if len(raw.Description) > MaxDescriptionBytes {
		add("description exceeds %d bytes", MaxDescriptionBytes)
	}
	if len(raw.Cases) == 0 {
		add("corpus requires at least one case")
	}
	if len(raw.Cases) > MaxCases {
		add("corpus has %d cases (limit %d)", len(raw.Cases), MaxCases)
	}

	seenIDs := map[string]struct{}{}
	for i, rc := range raw.Cases {
		prefix := fmt.Sprintf("cases[%d]", i)
		id := strings.TrimSpace(rc.ID)
		if id == "" {
			add("%s.id is required", prefix)
			continue
		}
		if len(id) > MaxCaseIDBytes {
			add("%s.id exceeds %d bytes", prefix, MaxCaseIDBytes)
		}
		if !regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`).MatchString(id) {
			add("%s.id %q must be lowercase alphanumeric with hyphens", prefix, id)
		}
		if _, dup := seenIDs[id]; dup {
			add("%s.id %q is duplicated", prefix, id)
		}
		seenIDs[id] = struct{}{}
		prefix = fmt.Sprintf("cases[%s]", id)

		if !validKinds[rc.Kind] {
			add("%s.kind %q is not supported", prefix, rc.Kind)
		}
		if strings.TrimSpace(rc.Description) == "" {
			add("%s.description is required", prefix)
		}
		if len(rc.Description) > MaxDescriptionBytes {
			add("%s.description exceeds %d bytes", prefix, MaxDescriptionBytes)
		}
		if err := validateLabels(rc.Labels, prefix+".labels"); err != nil {
			add("%v", err)
		}
		if strings.TrimSpace(rc.PatchFile) == "" {
			add("%s.patchFile is required", prefix)
		}
		if len(rc.Files) == 0 {
			add("%s.files requires at least one entry", prefix)
		}
		if len(rc.Files) > MaxFilesPerCase {
			add("%s.files has %d entries (limit %d)", prefix, len(rc.Files), MaxFilesPerCase)
		}
		if len(rc.IncompleteReasons) > MaxIncompleteReasons {
			add("%s.incompleteReasons has %d entries (limit %d)", prefix, len(rc.IncompleteReasons), MaxIncompleteReasons)
		}
		if rc.Kind == KindIncomplete && rc.Complete {
			add("%s: incomplete kind requires complete=false", prefix)
		}
		if rc.Kind != KindIncomplete && !rc.Complete {
			add("%s: non-incomplete kind requires complete=true", prefix)
		}
		if !rc.Complete && len(rc.IncompleteReasons) == 0 {
			add("%s: incomplete case requires at least one incompleteReason", prefix)
		}

		// Load and validate the patch fixture.
		var patchBytes []byte
		if rc.PatchFile != "" {
			data, err := readFile(rc.PatchFile)
			if err != nil {
				add("%s.patchFile %q: %v", prefix, rc.PatchFile, err)
			} else {
				if len(data) > MaxPatchBytes {
					add("%s.patchFile %q is %d bytes (limit %d)", prefix, rc.PatchFile, len(data), MaxPatchBytes)
				} else if !utf8.Valid(data) {
					add("%s.patchFile %q is not valid UTF-8", prefix, rc.PatchFile)
				} else if err := scanFixtureContent(string(data), prefix+".patchFile"); err != nil {
					add("%v", err)
				} else if len(patch.Parse(data)) == 0 {
					add("%s.patchFile %q does not parse as a unified diff", prefix, rc.PatchFile)
				} else {
					patchBytes = data
				}
			}
		}

		// Load and validate the optional SARIF fixture.
		var sarifBytes []byte
		if rc.SARIFFile != "" {
			data, err := readFile(rc.SARIFFile)
			if err != nil {
				add("%s.sarifFile %q: %v", prefix, rc.SARIFFile, err)
			} else {
				if len(data) > MaxSARIFBytes {
					add("%s.sarifFile %q is %d bytes (limit %d)", prefix, rc.SARIFFile, len(data), MaxSARIFBytes)
				} else if !utf8.Valid(data) {
					add("%s.sarifFile %q is not valid UTF-8", prefix, rc.SARIFFile)
				} else if err := scanFixtureContent(string(data), prefix+".sarifFile"); err != nil {
					add("%v", err)
				} else {
					sarifBytes = data
				}
			}
		}

		// Validate file entries.
		seenPaths := map[string]struct{}{}
		for j, f := range rc.Files {
			fprefix := fmt.Sprintf("%s.files[%d]", prefix, j)
			if strings.TrimSpace(f.Path) == "" {
				add("%s.path is required", fprefix)
			}
			if _, dup := seenPaths[f.Path]; dup {
				add("%s.path %q is duplicated", fprefix, f.Path)
			}
			seenPaths[f.Path] = struct{}{}
			if !validStatuses[f.Status] {
				add("%s.status %q is not supported", fprefix, f.Status)
			}
			if f.Added < 0 || f.Deleted < 0 {
				add("%s added/deleted must not be negative", fprefix)
			}
			if strings.Contains(f.Path, "..") || filepath.IsAbs(f.Path) {
				add("%s.path %q must be repository-relative without traversal", fprefix, f.Path)
			}
		}

		// Validate expected result.
		eprefix := prefix + ".expected"
		switch rc.Expected.State {
		case "completed", "incomplete":
		default:
			add("%s.state %q is not supported (want completed or incomplete)", eprefix, rc.Expected.State)
		}
		switch rc.Expected.Verdict {
		case "clean", "needs_attention", "unknown":
		default:
			add("%s.verdict %q is not supported", eprefix, rc.Expected.Verdict)
		}
		if rc.Expected.State == "completed" && rc.Expected.Verdict == "unknown" {
			add("%s: completed state requires a concrete verdict", eprefix)
		}
		if rc.Expected.State == "incomplete" && rc.Expected.Verdict != "unknown" {
			add("%s: incomplete state requires verdict unknown", eprefix)
		}
		if len(rc.Expected.Findings) > MaxExpectedFindings {
			add("%s.findings has %d entries (limit %d)", eprefix, len(rc.Expected.Findings), MaxExpectedFindings)
		}
		for j, ef := range rc.Expected.Findings {
			fprefix := fmt.Sprintf("%s.findings[%d]", eprefix, j)
			if !validSeverities[ef.Severity] {
				add("%s.severity %q is not supported", fprefix, ef.Severity)
			}
			if strings.TrimSpace(ef.Category) == "" {
				add("%s.category is required", fprefix)
			}
			if strings.TrimSpace(ef.Path) == "" {
				add("%s.path is required", fprefix)
			}
			if !validSides[ef.Side] {
				add("%s.side %q is not supported", fprefix, ef.Side)
			}
			if ef.StartLine < 1 {
				add("%s.startLine must be >= 1", fprefix)
			}
			end := ef.EndLine
			if end == 0 {
				end = ef.StartLine
			}
			if end < ef.StartLine {
				add("%s.endLine %d is before startLine %d", fprefix, end, ef.StartLine)
			}
			if err := validateLabels(ef.Labels, fprefix+".labels"); err != nil {
				add("%v", err)
			}
		}
		for j, cat := range rc.Expected.AbsentCategories {
			if strings.TrimSpace(cat) == "" {
				add("%s.absentCategories[%d] is empty", eprefix, j)
			}
		}
		for j, ext := range rc.Expected.NotAnalysedExtensions {
			if !strings.HasPrefix(ext, ".") {
				add("%s.notAnalysedExtensions[%d] %q must start with a dot", eprefix, j, ext)
			}
		}

		c.Cases = append(c.Cases, CorpusCase{
			ID:                id,
			Kind:              rc.Kind,
			Description:       rc.Description,
			Labels:            rc.Labels,
			PatchFile:         rc.PatchFile,
			SARIFFile:         rc.SARIFFile,
			Files:             convertFiles(rc.Files),
			Complete:          rc.Complete,
			IncompleteReasons: rc.IncompleteReasons,
			Expected: ExpectedResult{
				State:                 rc.Expected.State,
				Verdict:               rc.Expected.Verdict,
				Findings:              convertExpectedFindings(rc.Expected.Findings),
				AbsentCategories:      rc.Expected.AbsentCategories,
				NotAnalysedExtensions: rc.Expected.NotAnalysedExtensions,
			},
			patch: patchBytes,
			sarif: sarifBytes,
		})
	}

	return errors.Join(problems...)
}

func convertFiles(files []corpusFileJSON) []CorpusFile {
	out := make([]CorpusFile, 0, len(files))
	for _, f := range files {
		out = append(out, CorpusFile(f))
	}
	return out
}

func convertExpectedFindings(findings []expectedFindingJSON) []ExpectedFinding {
	out := make([]ExpectedFinding, 0, len(findings))
	for _, f := range findings {
		end := f.EndLine
		if end == 0 {
			end = f.StartLine
		}
		side := f.Side
		if side == "" {
			side = "new"
		}
		out = append(out, ExpectedFinding{
			Severity: f.Severity, Category: f.Category, Path: f.Path,
			Side: side, StartLine: f.StartLine, EndLine: end,
			MessageContains: f.MessageContains, Labels: f.Labels,
		})
	}
	return out
}

func validateLabels(labels []string, prefix string) error {
	if len(labels) > MaxLabelsPerCase {
		return fmt.Errorf("%s has %d entries (limit %d)", prefix, len(labels), MaxLabelsPerCase)
	}
	seen := map[string]struct{}{}
	for i, label := range labels {
		if !ResearchLabels[label] && !ValueLabels[label] {
			return fmt.Errorf("%s[%d] %q is not a known research or value label", prefix, i, label)
		}
		if _, dup := seen[label]; dup {
			return fmt.Errorf("%s[%d] %q is duplicated", prefix, i, label)
		}
		seen[label] = struct{}{}
	}
	return nil
}

// scanFixtureContent rejects fixture text that carries real-looking secrets
// or PII. Clearly synthetic values (marked or uniformly repetitive) pass.
func scanFixtureContent(text, prefix string) error {
	var problems []error
	add := func(format string, args ...any) {
		problems = append(problems, fmt.Errorf("%s: %s", prefix, fmt.Sprintf(format, args...)))
	}

	if rePrivateKey.MatchString(text) {
		add("private key material is never accepted in fixtures, even synthetic")
	}
	for _, m := range reEmailLike.FindAllString(text, -1) {
		parts := strings.SplitN(m, "@", 2)
		domain := strings.ToLower(parts[1])
		if !reservedDomains[domain] && !strings.HasSuffix(domain, ".example") &&
			!strings.HasSuffix(domain, ".invalid") && !strings.HasSuffix(domain, ".test") {
			add("email-like value %q uses a non-reserved domain; use example.invalid or similar", m)
		}
	}
	for _, m := range reSecretLike.FindAllString(text, -1) {
		if !isObviouslySynthetic(m) {
			add("secret-like value %q is not clearly synthetic; use marked fake values (for example all-zero tokens)", truncateForError(m))
		}
	}
	for _, m := range reIPLike.FindAllString(text, -1) {
		if !isObviouslySyntheticIP(m) {
			add("IP-like value %q is not a reserved address; use 192.0.2.x (TEST-NET-1) or 203.0.113.x (TEST-NET-3)", m)
		}
	}
	return errors.Join(problems...)
}

// isObviouslySynthetic reports whether a secret-shaped token is clearly fake:
// carrying an explicit synthetic marker, a uniformly repetitive body after a
// separator prefix, or a run of 8+ identical characters anywhere in the token.
func isObviouslySynthetic(token string) bool {
	upper := strings.ToUpper(token)
	for _, marker := range syntheticMarkers {
		if strings.Contains(upper, strings.ToUpper(marker)) {
			return true
		}
	}
	// Check for a run of 8+ identical characters (for example 16 zeros
	// after an AKIA prefix, or 36 zeros after ghp_).
	run := 1
	for i := 1; i < len(token); i++ {
		if token[i] == token[i-1] {
			run++
			if run >= 8 {
				return true
			}
		} else {
			run = 1
		}
	}
	// Uniformly repetitive body after a separator prefix.
	body := token
	if idx := strings.IndexAny(token, "_-"); idx >= 0 {
		body = token[idx+1:]
	}
	if len(body) < 8 {
		return false
	}
	first := body[0]
	for i := 1; i < len(body); i++ {
		if body[i] != first {
			return false
		}
	}
	return true
}

// isObviouslySyntheticIP reports whether an IP-like value is a reserved
// documentation address (TEST-NET-1/2/3) or loopback.
func isObviouslySyntheticIP(ip string) bool {
	for _, prefix := range []string{"192.0.2.", "198.51.100.", "203.0.113.", "127.", "0.0.0.0", "255.255.255.255"} {
		if strings.HasPrefix(ip, prefix) {
			return true
		}
	}
	return false
}

func truncateForError(s string) string {
	if len(s) <= 24 {
		return s
	}
	return s[:24] + "..."
}

// computeDigest returns a deterministic SHA-256 over the canonical corpus
// content: schema version, name, and each case's id, kind, patch and SARIF
// bytes, files and expectations in declaration order.
func (c *Corpus) computeDigest() string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "diffotter-quality-corpus-v%d\x00%s\x00%s\x00", CorpusSchemaVersion, c.Name, c.Description)
	for _, cs := range c.Cases {
		_, _ = fmt.Fprintf(h, "case\x00%s\x00%s\x00%t\x00", cs.ID, cs.Kind, cs.Complete)
		for _, label := range cs.Labels {
			_, _ = fmt.Fprintf(h, "label\x00%s\x00", label)
		}
		_, _ = fmt.Fprintf(h, "patch\x00%d\x00", len(cs.patch))
		h.Write(cs.patch)
		_, _ = fmt.Fprintf(h, "\x00sarif\x00%d\x00", len(cs.sarif))
		h.Write(cs.sarif)
		for _, f := range cs.Files {
			_, _ = fmt.Fprintf(h, "file\x00%s\x00%s\x00%s\x00%d\x00%d\x00%t\x00%t\x00",
				f.Path, f.OldPath, f.Status, f.Added, f.Deleted, f.Binary, f.Skipped)
		}
		for _, reason := range cs.IncompleteReasons {
			_, _ = fmt.Fprintf(h, "reason\x00%s\x00", reason)
		}
		_, _ = fmt.Fprintf(h, "expected\x00%s\x00%s\x00", cs.Expected.State, cs.Expected.Verdict)
		for _, ef := range cs.Expected.Findings {
			_, _ = fmt.Fprintf(h, "ef\x00%s\x00%s\x00%s\x00%s\x00%d\x00%d\x00%s\x00",
				ef.Severity, ef.Category, ef.Path, ef.Side, ef.StartLine, ef.EndLine, ef.MessageContains)
			for _, label := range ef.Labels {
				_, _ = fmt.Fprintf(h, "efl\x00%s\x00", label)
			}
		}
		for _, cat := range cs.Expected.AbsentCategories {
			_, _ = fmt.Fprintf(h, "absent\x00%s\x00", cat)
		}
		for _, ext := range cs.Expected.NotAnalysedExtensions {
			_, _ = fmt.Fprintf(h, "na\x00%s\x00", ext)
		}
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

// Patch returns the resolved patch bytes for a case.
func (c *CorpusCase) Patch() []byte { return c.patch }

// SARIF returns the resolved SARIF bytes for a case, or nil.
func (c *CorpusCase) SARIF() []byte { return c.sarif }
func (c *CorpusCase) Snapshot() *snapshot.Snapshot {
	files := make([]snapshot.File, 0, len(c.Files))
	for _, f := range c.Files {
		status := snapshot.FileModified
		switch f.Status {
		case "added":
			status = snapshot.FileAdded
		case "deleted":
			status = snapshot.FileDeleted
		case "renamed":
			status = snapshot.FileRenamed
		case "copied":
			status = snapshot.FileCopied
		case "type_changed":
			status = snapshot.FileTypeChanged
		}
		skipReason := ""
		if f.Skipped && !f.Binary {
			skipReason = "skipped"
		}
		if f.Binary {
			skipReason = "binary"
		}
		files = append(files, snapshot.File{
			Path: f.Path, OldPath: f.OldPath, Status: status,
			Added: f.Added, Deleted: f.Deleted,
			Binary: f.Binary, Skipped: f.Skipped || f.Binary, SkipReason: skipReason,
		})
	}
	sum := sha256.Sum256(c.patch)
	return &snapshot.Snapshot{
		Source:            "synthetic-corpus",
		Mode:              snapshot.ModeWorkingTree,
		Base:              "synthetic-base-" + c.ID,
		Head:              "synthetic-head-" + c.ID,
		PatchDigest:       "sha256:" + hex.EncodeToString(sum[:]),
		Complete:          c.Complete,
		IncompleteReasons: c.IncompleteReasons,
		Patch:             c.patch,
		Files:             files,
	}
}
