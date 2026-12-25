package review

import (
	"fmt"
	"strings"
)

// Change-stack analysis statuses shared by every impact section. "ok" means
// the section ran over all visible inputs; "partial" means some inputs were
// skipped or capped with explicit reasons; "not_analysed" means the section
// could not run at all and says why. Nothing is ever guessed.
const (
	ChangeAnalysisOK          = "ok"
	ChangeAnalysisPartial     = "partial"
	ChangeAnalysisNotAnalysed = "not_analysed"
)

// Change-stack layer identifiers in fixed display order.
const (
	ChangeLayerData    = "data"
	ChangeLayerAPI     = "api"
	ChangeLayerUI      = "ui"
	ChangeLayerRuntime = "runtime"
	ChangeLayerTests   = "tests"
	ChangeLayerDocs    = "docs"
)

// Bounds for change-stack payloads. Every list is capped so a hostile or
// huge diff cannot produce an unbounded result.
const (
	// MaxChangeStackLayers bounds the review layers on one stack.
	MaxChangeStackLayers = 6
	// MaxChangeLayerFiles bounds the files listed on one layer.
	MaxChangeLayerFiles = 500
	// MaxChangeGoSymbols bounds the changed Go symbols on one stack.
	MaxChangeGoSymbols = 500
	// MaxChangeGoSymbolFiles bounds the Go files scanned for symbols.
	MaxChangeGoSymbolFiles = 500
	// MaxChangeGoSymbolsPerFile bounds the symbols recorded per Go file.
	MaxChangeGoSymbolsPerFile = 100
	// MaxChangeUnparseableHunks bounds the explicit unparseable-hunk records.
	MaxChangeUnparseableHunks = 50
	// MaxChangeAPIOperations bounds the changed API operations on one stack.
	MaxChangeAPIOperations = 200
	// MaxChangeDependents bounds the listed direct dependents.
	MaxChangeDependents = 100
	// MaxChangeAPIConsumers bounds the listed API consumer references.
	MaxChangeAPIConsumers = 100
	// MaxChangeExplainLines bounds the grounded explain lines.
	MaxChangeExplainLines = 40
	// MaxChangeExplainLineBytes bounds one explain line.
	MaxChangeExplainLineBytes = 500
	// MaxChangeLayerSummaryBytes bounds one layer walkthrough summary.
	MaxChangeLayerSummaryBytes = 500
	// MaxChangeReasonBytes bounds one status or truncation reason string.
	MaxChangeReasonBytes = 500
	// MaxChangeHunkHeaderBytes bounds a recorded hunk header.
	MaxChangeHunkHeaderBytes = 200
	// MaxChangeEvidenceBytes bounds one consumer evidence snippet.
	MaxChangeEvidenceBytes = 200
	// MaxChangePathBytes bounds one recorded path.
	MaxChangePathBytes = 500
	// DefaultDependentScanMaxFiles bounds the local dependent scan file count.
	DefaultDependentScanMaxFiles = 5000
	// DefaultDependentScanMaxBytes bounds the local dependent scan bytes (8 MiB).
	DefaultDependentScanMaxBytes = 8 << 20
	// MaxDependentFileBytes bounds one scanned file's read size (1 MiB).
	MaxDependentFileBytes = 1 << 20
)

// ChangeStack is the additive deterministic change-stack and impact view for
// one review. It is computed only from captured snapshot facts (parsed patch
// files, findings, completeness) and, when a local checkout root is
// available, a bounded local scan. It never uses timestamps, randomness,
// network or a model, and unsupported inputs are reported as not_analysed
// with explicit reasons instead of being guessed.
type ChangeStack struct {
	// Layers groups every changed file exactly once into ordered review
	// layers. Only non-empty layers are present, in fixed order.
	Layers []ChangeLayer `json:"layers"`
	// Impact carries the bounded impact analysis derived from the diff.
	Impact ChangeImpact `json:"impact"`
	// Explain carries the deterministic grounded explain lines with
	// citations to file paths and changed line anchors where available.
	Explain []ChangeExplainLine `json:"explain,omitempty"`
	// Unsupported lists code languages seen in the diff that have no
	// symbol-level analyzer, with explicit reasons.
	Unsupported []ChangeUnsupported `json:"unsupported,omitempty"`
	// Complete is true only when the snapshot and run are complete. An
	// incomplete stack describes captured facts only and says so.
	Complete bool `json:"complete"`
	// IncompleteReasons lists the explicit reasons the input is incomplete.
	IncompleteReasons []string `json:"incompleteReasons,omitempty"`
	// Truncated is true when any cap stopped part of the analysis.
	Truncated bool `json:"truncated,omitempty"`
	// TruncationReasons lists the explicit caps that were hit.
	TruncationReasons []string `json:"truncationReasons,omitempty"`
}

// ChangeLayer is one ordered review layer grouping changed files.
type ChangeLayer struct {
	ID           string            `json:"id"`
	Title        string            `json:"title"`
	Order        int               `json:"order"`
	Summary      string            `json:"summary"`
	Files        []ChangeLayerFile `json:"files"`
	FileCount    int               `json:"fileCount"`
	Added        int               `json:"added"`
	Deleted      int               `json:"deleted"`
	FindingCount int               `json:"findingCount"`
	// Truncated is true when the layer had more files than listed.
	Truncated bool `json:"truncated,omitempty"`
}

// ChangeLayerFile is one changed file inside a layer.
type ChangeLayerFile struct {
	Path         string `json:"path"`
	Status       string `json:"status"`
	Added        int    `json:"added"`
	Deleted      int    `json:"deleted"`
	FindingCount int    `json:"findingCount"`
	Test         bool   `json:"test,omitempty"`
	Sensitive    bool   `json:"sensitive,omitempty"`
	Migration    bool   `json:"migration,omitempty"`
	Binary       bool   `json:"binary,omitempty"`
}

// ChangeImpact is the bounded impact analysis derived from the captured diff.
type ChangeImpact struct {
	GoSymbols        ChangeGoSymbolImpact       `json:"goSymbols"`
	APIOperations    ChangeAPIOperationImpact   `json:"apiOperations"`
	Migrations       ChangeMigrationImpact      `json:"migrations"`
	ConfigSecurity   ChangeConfigSecurityImpact `json:"configSecurity"`
	BlastRadius      ChangeBlastRadius          `json:"blastRadius"`
	DirectDependents ChangeDirectDependents     `json:"directDependents"`
}

// ChangeGoSymbolImpact reports changed Go symbols detected in visible
// new-side hunks. Hunks that do not parse are recorded explicitly.
type ChangeGoSymbolImpact struct {
	Status              string                  `json:"status"`
	Reason              string                  `json:"reason,omitempty"`
	Symbols             []ChangeGoSymbol        `json:"symbols,omitempty"`
	Unparseable         []ChangeUnparseableHunk `json:"unparseable,omitempty"`
	FilesScanned        int                     `json:"filesScanned"`
	DeletedFilesSkipped int                     `json:"deletedFilesSkipped,omitempty"`
	Truncated           bool                    `json:"truncated,omitempty"`
}

// ChangeGoSymbol is one changed Go declaration on an added new-side line.
type ChangeGoSymbol struct {
	Path     string `json:"path"`
	Name     string `json:"name"`
	Kind     string `json:"kind"` // func, method, type, var, const
	Exported bool   `json:"exported"`
	Line     int    `json:"line"`
	Receiver string `json:"receiver,omitempty"`
	// Source is "ast" when the hunk parsed as Go and "pattern" when only
	// declaration patterns matched on an unparseable hunk.
	Source string `json:"source"`
}

// ChangeUnparseableHunk records one hunk that could not be fully analysed,
// with the explicit reason.
type ChangeUnparseableHunk struct {
	Path   string `json:"path"`
	Hunk   string `json:"hunk"`
	Reason string `json:"reason"`
}

// ChangeAPIOperationImpact reports changed OpenAPI operations detected in
// the visible hunks of changed specification files.
type ChangeAPIOperationImpact struct {
	Status      string                  `json:"status"`
	Reason      string                  `json:"reason,omitempty"`
	SpecFiles   []string                `json:"specFiles,omitempty"`
	Operations  []ChangeAPIOperation    `json:"operations,omitempty"`
	Unparseable []ChangeUnparseableHunk `json:"unparseable,omitempty"`
	Truncated   bool                    `json:"truncated,omitempty"`
}

// ChangeAPIOperation is one changed API operation (method + path).
type ChangeAPIOperation struct {
	SpecFile      string `json:"specFile"`
	Method        string `json:"method"`
	OperationPath string `json:"operationPath"`
	// Change is added, removed or modified (seen on both diff sides).
	Change string `json:"change"`
	Line   int    `json:"line,omitempty"`
}

// ChangeMigrationImpact reports changed migration and SQL paths.
type ChangeMigrationImpact struct {
	Status string   `json:"status"`
	Reason string   `json:"reason,omitempty"`
	Paths  []string `json:"paths,omitempty"`
	Count  int      `json:"count"`
}

// ChangeConfigSecurityImpact reports changed config, CI and
// security-relevant paths.
type ChangeConfigSecurityImpact struct {
	Status        string   `json:"status"`
	ConfigPaths   []string `json:"configPaths,omitempty"`
	SecurityPaths []string `json:"securityPaths,omitempty"`
	WorkflowPaths []string `json:"workflowPaths,omitempty"`
}

// ChangeBlastRadius is the bounded dependency and security blast-radius
// summary. Counts and bounded text only; nothing is invented.
type ChangeBlastRadius struct {
	Status                 string                 `json:"status"`
	Summary                string                 `json:"summary"`
	DependencyFiles        []ChangeDependencyFile `json:"dependencyFiles,omitempty"`
	DependencyFileCount    int                    `json:"dependencyFileCount"`
	SecuritySensitiveCount int                    `json:"securitySensitiveCount"`
	WorkflowCount          int                    `json:"workflowCount"`
}

// ChangeDependencyFile is one changed dependency, build or CI file.
type ChangeDependencyFile struct {
	Path string `json:"path"`
	Kind string `json:"kind"` // go_mod, go_sum, npm_manifest, lockfile, other_manifest, dockerfile, workflow
}

// ChangeDirectDependents reports direct dependents where local analysis is
// available. When no local checkout exists it is not_analysed with a reason;
// dependents are never invented.
type ChangeDirectDependents struct {
	Status   string `json:"status"`
	Reason   string `json:"reason,omitempty"`
	GoStatus string `json:"goStatus"`
	GoReason string `json:"goReason,omitempty"`
	// GoDependents lists local files importing a changed Go package.
	GoDependents []ChangeGoDependent `json:"goDependents,omitempty"`
	APIStatus    string              `json:"apiStatus"`
	APIReason    string              `json:"apiReason,omitempty"`
	// APIConsumers lists local web client references to changed API paths.
	APIConsumers []ChangeAPIConsumer `json:"apiConsumers,omitempty"`
	FilesScanned int                 `json:"filesScanned"`
	BytesScanned int64               `json:"bytesScanned"`
	Truncated    bool                `json:"truncated,omitempty"`
	Caps         ChangeScanCaps      `json:"caps"`
}

// ChangeScanCaps records the bounds a local scan ran under.
type ChangeScanCaps struct {
	MaxFiles int   `json:"maxFiles"`
	MaxBytes int64 `json:"maxBytes"`
}

// ChangeGoDependent is one local file importing a changed Go package.
type ChangeGoDependent struct {
	File    string `json:"file"`
	Package string `json:"package"`
	Imports string `json:"imports"`
}

// ChangeAPIConsumer is one local web client reference to a changed API path.
type ChangeAPIConsumer struct {
	File          string `json:"file"`
	Line          int    `json:"line"`
	OperationPath string `json:"operationPath"`
	Evidence      string `json:"evidence"`
}

// ChangeExplainLine is one grounded explain line with citations.
type ChangeExplainLine struct {
	Text      string           `json:"text"`
	Citations []ChangeCitation `json:"citations,omitempty"`
}

// ChangeCitation anchors an explain line to a file path and, when visible,
// a changed line.
type ChangeCitation struct {
	Path string `json:"path"`
	Line int    `json:"line,omitempty"`
}

// ChangeUnsupported reports one code language seen in the diff that has no
// symbol-level analyzer.
type ChangeUnsupported struct {
	Language string `json:"language"`
	Files    int    `json:"files"`
	Reason   string `json:"reason"`
}

// ValidateChangeStack checks the additive change-stack invariants.
func ValidateChangeStack(s *ChangeStack) error {
	if s == nil {
		return nil
	}
	if len(s.Layers) > MaxChangeStackLayers {
		return fmt.Errorf("changeStack.layers has %d entries (limit %d)", len(s.Layers), MaxChangeStackLayers)
	}
	seenLayers := make(map[string]struct{}, len(s.Layers))
	seenFiles := make(map[string]struct{})
	lastOrder := 0
	for i, layer := range s.Layers {
		prefix := fmt.Sprintf("changeStack.layers[%d]", i)
		if strings.TrimSpace(layer.ID) == "" {
			return fmt.Errorf("%s.id is required", prefix)
		}
		if _, dup := seenLayers[layer.ID]; dup {
			return fmt.Errorf("%s has duplicate layer id %q", prefix, layer.ID)
		}
		seenLayers[layer.ID] = struct{}{}
		if strings.TrimSpace(layer.Title) == "" {
			return fmt.Errorf("%s.title is required", prefix)
		}
		if layer.Order <= lastOrder {
			return fmt.Errorf("%s.order %d is not strictly increasing", prefix, layer.Order)
		}
		lastOrder = layer.Order
		if strings.TrimSpace(layer.Summary) == "" {
			return fmt.Errorf("%s.summary is required", prefix)
		}
		if len(layer.Summary) > MaxChangeLayerSummaryBytes {
			return fmt.Errorf("%s.summary exceeds %d bytes", prefix, MaxChangeLayerSummaryBytes)
		}
		if len(layer.Files) > MaxChangeLayerFiles {
			return fmt.Errorf("%s.files has %d entries (limit %d)", prefix, len(layer.Files), MaxChangeLayerFiles)
		}
		if layer.FileCount < len(layer.Files) {
			return fmt.Errorf("%s.fileCount %d is smaller than the listed files %d", prefix, layer.FileCount, len(layer.Files))
		}
		if layer.Added < 0 || layer.Deleted < 0 || layer.FindingCount < 0 {
			return fmt.Errorf("%s counts must not be negative", prefix)
		}
		for j, f := range layer.Files {
			fprefix := fmt.Sprintf("%s.files[%d]", prefix, j)
			if strings.TrimSpace(f.Path) == "" {
				return fmt.Errorf("%s.path is required", fprefix)
			}
			if len(f.Path) > MaxChangePathBytes {
				return fmt.Errorf("%s.path exceeds %d bytes", fprefix, MaxChangePathBytes)
			}
			if _, dup := seenFiles[f.Path]; dup {
				return fmt.Errorf("changeStack lists file %q in more than one layer", f.Path)
			}
			seenFiles[f.Path] = struct{}{}
			if strings.TrimSpace(f.Status) == "" {
				return fmt.Errorf("%s.status is required", fprefix)
			}
			if f.Added < 0 || f.Deleted < 0 || f.FindingCount < 0 {
				return fmt.Errorf("%s counts must not be negative", fprefix)
			}
		}
	}
	if err := validateChangeImpact(&s.Impact); err != nil {
		return err
	}
	if len(s.Explain) > MaxChangeExplainLines {
		return fmt.Errorf("changeStack.explain has %d entries (limit %d)", len(s.Explain), MaxChangeExplainLines)
	}
	for i, line := range s.Explain {
		if strings.TrimSpace(line.Text) == "" {
			return fmt.Errorf("changeStack.explain[%d].text is required", i)
		}
		if len(line.Text) > MaxChangeExplainLineBytes {
			return fmt.Errorf("changeStack.explain[%d].text exceeds %d bytes", i, MaxChangeExplainLineBytes)
		}
		for j, c := range line.Citations {
			if strings.TrimSpace(c.Path) == "" {
				return fmt.Errorf("changeStack.explain[%d].citations[%d].path is required", i, j)
			}
			if c.Line < 0 {
				return fmt.Errorf("changeStack.explain[%d].citations[%d].line must not be negative", i, j)
			}
		}
	}
	for i, u := range s.Unsupported {
		if strings.TrimSpace(u.Language) == "" {
			return fmt.Errorf("changeStack.unsupported[%d].language is required", i)
		}
		if u.Files <= 0 {
			return fmt.Errorf("changeStack.unsupported[%d].files must be positive", i)
		}
		if strings.TrimSpace(u.Reason) == "" {
			return fmt.Errorf("changeStack.unsupported[%d].reason is required", i)
		}
	}
	for i, reason := range s.IncompleteReasons {
		if strings.TrimSpace(reason) == "" {
			return fmt.Errorf("changeStack.incompleteReasons[%d] is empty", i)
		}
		if len(reason) > MaxChangeReasonBytes {
			return fmt.Errorf("changeStack.incompleteReasons[%d] exceeds %d bytes", i, MaxChangeReasonBytes)
		}
	}
	for i, reason := range s.TruncationReasons {
		if strings.TrimSpace(reason) == "" {
			return fmt.Errorf("changeStack.truncationReasons[%d] is empty", i)
		}
		if len(reason) > MaxChangeReasonBytes {
			return fmt.Errorf("changeStack.truncationReasons[%d] exceeds %d bytes", i, MaxChangeReasonBytes)
		}
	}
	if s.Truncated && len(s.TruncationReasons) == 0 {
		return fmt.Errorf("changeStack.truncated requires at least one truncation reason")
	}
	return nil
}

func validateChangeImpact(im *ChangeImpact) error {
	validStatus := func(st string) bool {
		switch st {
		case ChangeAnalysisOK, ChangeAnalysisPartial, ChangeAnalysisNotAnalysed:
			return true
		}
		return false
	}
	if !validStatus(im.GoSymbols.Status) {
		return fmt.Errorf("changeStack.impact.goSymbols.status %q is not supported", im.GoSymbols.Status)
	}
	if len(im.GoSymbols.Symbols) > MaxChangeGoSymbols {
		return fmt.Errorf("changeStack.impact.goSymbols.symbols has %d entries (limit %d)", len(im.GoSymbols.Symbols), MaxChangeGoSymbols)
	}
	seenSymbols := make(map[string]struct{}, len(im.GoSymbols.Symbols))
	for i, sym := range im.GoSymbols.Symbols {
		prefix := fmt.Sprintf("changeStack.impact.goSymbols.symbols[%d]", i)
		if strings.TrimSpace(sym.Path) == "" || strings.TrimSpace(sym.Name) == "" {
			return fmt.Errorf("%s.path and name are required", prefix)
		}
		switch sym.Kind {
		case "func", "method", "type", "var", "const":
		default:
			return fmt.Errorf("%s.kind %q is not supported", prefix, sym.Kind)
		}
		if sym.Source != "ast" && sym.Source != "pattern" {
			return fmt.Errorf("%s.source %q is not supported", prefix, sym.Source)
		}
		if sym.Line < 1 {
			return fmt.Errorf("%s.line must be >= 1", prefix)
		}
		key := fmt.Sprintf("%s|%s|%s|%d", sym.Path, sym.Kind, sym.Name, sym.Line)
		if _, dup := seenSymbols[key]; dup {
			return fmt.Errorf("%s duplicates symbol %q", prefix, sym.Name)
		}
		seenSymbols[key] = struct{}{}
	}
	if err := validateUnparseable("goSymbols", im.GoSymbols.Unparseable); err != nil {
		return err
	}
	if !validStatus(im.APIOperations.Status) {
		return fmt.Errorf("changeStack.impact.apiOperations.status %q is not supported", im.APIOperations.Status)
	}
	if len(im.APIOperations.Operations) > MaxChangeAPIOperations {
		return fmt.Errorf("changeStack.impact.apiOperations.operations has %d entries (limit %d)", len(im.APIOperations.Operations), MaxChangeAPIOperations)
	}
	for i, op := range im.APIOperations.Operations {
		prefix := fmt.Sprintf("changeStack.impact.apiOperations.operations[%d]", i)
		if strings.TrimSpace(op.SpecFile) == "" || strings.TrimSpace(op.Method) == "" || strings.TrimSpace(op.OperationPath) == "" {
			return fmt.Errorf("%s.specFile, method and operationPath are required", prefix)
		}
		switch op.Change {
		case "added", "removed", "modified":
		default:
			return fmt.Errorf("%s.change %q is not supported", prefix, op.Change)
		}
	}
	if err := validateUnparseable("apiOperations", im.APIOperations.Unparseable); err != nil {
		return err
	}
	if !validStatus(im.Migrations.Status) {
		return fmt.Errorf("changeStack.impact.migrations.status %q is not supported", im.Migrations.Status)
	}
	if im.Migrations.Count < len(im.Migrations.Paths) {
		return fmt.Errorf("changeStack.impact.migrations.count %d is smaller than the listed paths %d", im.Migrations.Count, len(im.Migrations.Paths))
	}
	if !validStatus(im.ConfigSecurity.Status) {
		return fmt.Errorf("changeStack.impact.configSecurity.status %q is not supported", im.ConfigSecurity.Status)
	}
	if !validStatus(im.BlastRadius.Status) {
		return fmt.Errorf("changeStack.impact.blastRadius.status %q is not supported", im.BlastRadius.Status)
	}
	if strings.TrimSpace(im.BlastRadius.Summary) == "" {
		return fmt.Errorf("changeStack.impact.blastRadius.summary is required")
	}
	if len(im.BlastRadius.Summary) > MaxChangeLayerSummaryBytes {
		return fmt.Errorf("changeStack.impact.blastRadius.summary exceeds %d bytes", MaxChangeLayerSummaryBytes)
	}
	if im.BlastRadius.DependencyFileCount < len(im.BlastRadius.DependencyFiles) {
		return fmt.Errorf("changeStack.impact.blastRadius.dependencyFileCount %d is smaller than the listed files %d", im.BlastRadius.DependencyFileCount, len(im.BlastRadius.DependencyFiles))
	}
	if !validStatus(im.DirectDependents.Status) || !validStatus(im.DirectDependents.GoStatus) || !validStatus(im.DirectDependents.APIStatus) {
		return fmt.Errorf("changeStack.impact.directDependents has an unsupported status")
	}
	if im.DirectDependents.Status == ChangeAnalysisNotAnalysed && strings.TrimSpace(im.DirectDependents.Reason) == "" {
		return fmt.Errorf("changeStack.impact.directDependents.not_analysed requires a reason")
	}
	if len(im.DirectDependents.GoDependents) > MaxChangeDependents {
		return fmt.Errorf("changeStack.impact.directDependents.goDependents has %d entries (limit %d)", len(im.DirectDependents.GoDependents), MaxChangeDependents)
	}
	if len(im.DirectDependents.APIConsumers) > MaxChangeAPIConsumers {
		return fmt.Errorf("changeStack.impact.directDependents.apiConsumers has %d entries (limit %d)", len(im.DirectDependents.APIConsumers), MaxChangeAPIConsumers)
	}
	for i, d := range im.DirectDependents.GoDependents {
		if strings.TrimSpace(d.File) == "" || strings.TrimSpace(d.Imports) == "" {
			return fmt.Errorf("changeStack.impact.directDependents.goDependents[%d].file and imports are required", i)
		}
	}
	for i, c := range im.DirectDependents.APIConsumers {
		if strings.TrimSpace(c.File) == "" || strings.TrimSpace(c.OperationPath) == "" {
			return fmt.Errorf("changeStack.impact.directDependents.apiConsumers[%d].file and operationPath are required", i)
		}
		if c.Line < 1 {
			return fmt.Errorf("changeStack.impact.directDependents.apiConsumers[%d].line must be >= 1", i)
		}
	}
	if im.DirectDependents.Caps.MaxFiles <= 0 || im.DirectDependents.Caps.MaxBytes <= 0 {
		return fmt.Errorf("changeStack.impact.directDependents.caps must be positive")
	}
	return nil
}

func validateUnparseable(section string, items []ChangeUnparseableHunk) error {
	if len(items) > MaxChangeUnparseableHunks {
		return fmt.Errorf("changeStack.impact.%s.unparseable has %d entries (limit %d)", section, len(items), MaxChangeUnparseableHunks)
	}
	for i, u := range items {
		prefix := fmt.Sprintf("changeStack.impact.%s.unparseable[%d]", section, i)
		if strings.TrimSpace(u.Path) == "" {
			return fmt.Errorf("%s.path is required", prefix)
		}
		if strings.TrimSpace(u.Reason) == "" {
			return fmt.Errorf("%s.reason is required", prefix)
		}
		if len(u.Reason) > MaxChangeReasonBytes {
			return fmt.Errorf("%s.reason exceeds %d bytes", prefix, MaxChangeReasonBytes)
		}
		if len(u.Hunk) > MaxChangeHunkHeaderBytes {
			return fmt.Errorf("%s.hunk exceeds %d bytes", prefix, MaxChangeHunkHeaderBytes)
		}
	}
	return nil
}
