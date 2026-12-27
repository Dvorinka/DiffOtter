package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

const (
	localStateSchemaVersion = 1
	maxLocalStateBytes      = 16 << 20
)

// errLocalStateCorrupt marks a state file that exists but cannot be parsed or
// validated. Callers may optionally quarantine it instead of failing startup.
var errLocalStateCorrupt = errors.New("local state file is corrupt")

type localStateFinding struct {
	Signature       string                `json:"signature"`
	Disposition     string                `json:"disposition"`
	DispositionNote string                `json:"dispositionNote,omitempty"`
	DispositionBy   string                `json:"dispositionBy,omitempty"`
	DispositionAt   *time.Time            `json:"dispositionAt,omitempty"`
	Audits          []*store.FindingAudit `json:"audits,omitempty"`
}

type localStateFile struct {
	SchemaVersion   int                     `json:"schemaVersion"`
	UpdatedAt       time.Time               `json:"updatedAt"`
	FileReviews     []*store.FileReview     `json:"fileReviews,omitempty"`
	Dispositions    []localStateFinding     `json:"dispositions,omitempty"`
	Notes           []*store.ReviewNote     `json:"notes,omitempty"`
	LearnedRules    []*store.LearnedRule    `json:"learnedRules,omitempty"`
	QueueViews      []*store.QueueSavedView `json:"queueViews,omitempty"`
	ReviewLooks     []*store.ReviewLook     `json:"reviewLooks,omitempty"`
	PolicyOverrides []*store.PolicyOverride `json:"policyOverrides,omitempty"`
}

func findingContentSignature(f *store.Finding) string {
	path, side := "", ""
	startLine := 0
	if len(f.Evidence) > 0 {
		path = f.Evidence[0].Path
		side = string(f.Evidence[0].Side)
		startLine = f.Evidence[0].StartLine
	}
	return fmt.Sprintf("%s|%s|%s|%s|%d|%s", f.Severity, f.Category, path, side, startLine, f.Message)
}

// AttachLocalStateFile enables zero-Postgres JSON persistence for local mode
// human review state (file reviews, finding dispositions and audit history,
// inline notes, learned rules, saved queue views, and policy overrides).
// Symlink target paths are refused and writes are atomic (temp file + fsync +
// rename, mode 0600).
func (m *MemStore) AttachLocalStateFile(path string) error {
	_, err := m.AttachLocalStateFileWithOptions(path, false)
	return err
}

// AttachLocalStateFileWithOptions attaches a local JSON state file. When the
// file exists but is corrupt (bad JSON, unsupported schema or oversized) and
// quarantineCorrupt is true, the corrupt file is renamed to path+".bak" and a
// fresh empty state is used instead of failing startup or silently
// overwriting the file. It reports whether quarantine happened.
func (m *MemStore) AttachLocalStateFileWithOptions(path string, quarantineCorrupt bool) (bool, error) {
	clean := filepath.Clean(path)
	if clean == "" || clean == "." {
		return false, errors.New("state file path must not be empty")
	}
	if info, err := os.Lstat(clean); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return false, fmt.Errorf("state file %q must not be a symlink", clean)
		}
		if info.IsDir() {
			return false, fmt.Errorf("state file %q is a directory", clean)
		}
		if info.Size() > maxLocalStateBytes {
			if !quarantineCorrupt {
				return false, fmt.Errorf("state file %q exceeds %d byte limit", clean, maxLocalStateBytes)
			}
		} else if err := m.loadLocalStateLocked(clean); err != nil {
			if !quarantineCorrupt || !errors.Is(err, errLocalStateCorrupt) {
				return false, err
			}
		} else {
			m.mu.Lock()
			m.localStatePath = clean
			m.localStateErr = ""
			m.mu.Unlock()
			return false, nil
		}
		backup := clean + ".bak"
		if _, err := os.Lstat(backup); err == nil {
			return false, fmt.Errorf("cannot quarantine corrupt state file: backup %q already exists", backup)
		} else if !errors.Is(err, os.ErrNotExist) {
			return false, fmt.Errorf("stat state backup %q: %w", backup, err)
		}
		if err := os.Rename(clean, backup); err != nil {
			return false, fmt.Errorf("quarantine corrupt state file: %w", err)
		}
		m.mu.Lock()
		m.localStatePath = clean
		m.localStateErr = ""
		m.mu.Unlock()
		return true, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("stat state file %q: %w", clean, err)
	}
	m.mu.Lock()
	m.localStatePath = clean
	m.localStateErr = ""
	m.mu.Unlock()
	return false, nil
}

// LocalStatePersistError returns the bounded redacted detail of the most
// recent state persistence failure, or an empty string when the last write (or
// attach) succeeded. It never includes file paths or file contents.
func (m *MemStore) LocalStatePersistError() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.localStateErr
}

// LocalStatePersisted reports whether a local JSON state file is attached.
func (m *MemStore) LocalStatePersisted() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.localStatePath != ""
}

func (m *MemStore) loadLocalStateLocked(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open state file %q: %w", path, err)
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxLocalStateBytes+1))
	if err != nil {
		return fmt.Errorf("read state file %q: %w", path, err)
	}
	if len(data) > maxLocalStateBytes {
		return fmt.Errorf("%w: state file exceeds %d byte limit", errLocalStateCorrupt, maxLocalStateBytes)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	var state localStateFile
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&state); err != nil {
		return fmt.Errorf("%w: parse error", errLocalStateCorrupt)
	}
	if state.SchemaVersion != localStateSchemaVersion {
		return fmt.Errorf("%w: unsupported schema version %d", errLocalStateCorrupt, state.SchemaVersion)
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if m.savedDispositions == nil {
		m.savedDispositions = map[string]localStateFinding{}
	}
	for _, fr := range state.FileReviews {
		if fr == nil || fr.Path == "" {
			continue
		}
		if m.savedFileReviews == nil {
			m.savedFileReviews = map[string]*store.FileReview{}
		}
		cp := *fr
		m.savedFileReviews[fr.Path+"\x00"+fr.ContentDigest] = &cp
		if fr.SnapshotID != "" {
			if m.fileReviews[fr.SnapshotID] == nil {
				m.fileReviews[fr.SnapshotID] = map[string]*store.FileReview{}
			}
			cp := *fr
			m.fileReviews[fr.SnapshotID][fr.Path] = &cp
		}
	}
	for _, d := range state.Dispositions {
		if d.Signature == "" || !store.ValidDisposition(d.Disposition) {
			continue
		}
		m.savedDispositions[d.Signature] = d
	}
	for _, n := range state.Notes {
		if n == nil || n.ID == "" || n.Path == "" || n.Body == "" {
			continue
		}
		cp := *n
		m.notes[cp.ID] = &cp
		m.savedNotes = append(m.savedNotes, &cp)
	}
	for _, lr := range state.LearnedRules {
		if lr == nil || lr.ID == "" || lr.Category == "" {
			continue
		}
		cp := *lr
		m.learnedRules[cp.ID] = &cp
	}
	for _, v := range state.QueueViews {
		if v == nil || v.ID == "" {
			continue
		}
		cp := *v
		m.queueViews[cp.ID] = &cp
	}
	for _, l := range state.ReviewLooks {
		if l.Validate() != nil {
			continue
		}
		cp := *l
		m.reviewLooks[cp.ID] = &cp
	}
	for _, o := range state.PolicyOverrides {
		if o == nil || o.WorkspaceID == "" {
			continue
		}
		cp := clonePolicyOverride(o)
		m.policyOverrides[policyOverrideKey(cp.WorkspaceID, cp.RepositoryID)] = cp
	}

	m.rehydrateLocalStateLocked()
	return nil
}

// rehydrateLocalStateLocked applies saved dispositions, file reviews, and notes
// onto the latest local snapshot in memory so restarting `ui --local` restores
// human work even when snapshot and finding IDs are newly generated.
func (m *MemStore) rehydrateLocalStateLocked() {
	var latestSnap *store.Snapshot
	for _, sn := range m.snapshots {
		if sn.RepositoryID == "repo_local" && (latestSnap == nil || sn.CreatedAt.After(latestSnap.CreatedAt)) {
			latestSnap = sn
		}
	}
	if latestSnap == nil {
		return
	}
	if len(m.savedFileReviews) > 0 {
		if m.fileReviews[latestSnap.ID] == nil {
			m.fileReviews[latestSnap.ID] = map[string]*store.FileReview{}
		}
		for _, fr := range m.savedFileReviews {
			existing, exists := m.fileReviews[latestSnap.ID][fr.Path]
			if !exists || fr.ReviewedAt.After(existing.ReviewedAt) {
				cp := *fr
				cp.SnapshotID = latestSnap.ID
				m.fileReviews[latestSnap.ID][fr.Path] = &cp
			}
		}
	}
	if len(m.savedDispositions) > 0 {
		for _, f := range m.findings {
			sig := findingContentSignature(f)
			saved, ok := m.savedDispositions[sig]
			if !ok {
				continue
			}
			f.Disposition = saved.Disposition
			f.DispositionNote = saved.DispositionNote
			f.DispositionBy = saved.DispositionBy
			f.DispositionAt = cloneTimePtr(saved.DispositionAt)
			if len(saved.Audits) > 0 {
				audits := make([]*store.FindingAudit, len(saved.Audits))
				for i, a := range saved.Audits {
					cp := *a
					cp.FindingID = f.ID
					audits[i] = &cp
				}
				m.audits[f.ID] = audits
			}
		}
	}
	if len(m.savedNotes) > 0 {
		existingKeys := map[string]struct{}{}
		for _, n := range m.notes {
			if n.SnapshotID == latestSnap.ID {
				existingKeys[fmt.Sprintf("%s|%s|%d|%s", n.Path, n.Side, n.StartLine, n.Body)] = struct{}{}
			}
		}
		for _, n := range m.savedNotes {
			key := fmt.Sprintf("%s|%s|%d|%s", n.Path, n.Side, n.StartLine, n.Body)
			if _, dup := existingKeys[key]; dup {
				continue
			}
			cp := *n
			cp.SnapshotID = latestSnap.ID
			m.notes[cp.ID] = &cp
			existingKeys[key] = struct{}{}
		}
	}
}

// persistLocalStateLocked writes the current human review state atomically when
// a state file is attached. Callers must hold m.mu.
func (m *MemStore) persistLocalStateLocked() {
	if m.localStatePath == "" {
		return
	}
	path := m.localStatePath
	// Sync saved maps from live maps so latest edits survive snapshot changes.
	if m.savedDispositions == nil {
		m.savedDispositions = map[string]localStateFinding{}
	}
	if m.savedFileReviews == nil {
		m.savedFileReviews = map[string]*store.FileReview{}
	}
	for _, f := range m.findings {
		disp := f.Disposition
		if disp == "" {
			disp = store.DispositionOpen
		}
		if disp == store.DispositionOpen && len(m.audits[f.ID]) == 0 {
			continue
		}
		sig := findingContentSignature(f)
		audits := make([]*store.FindingAudit, len(m.audits[f.ID]))
		for i, a := range m.audits[f.ID] {
			cp := *a
			audits[i] = &cp
		}
		m.savedDispositions[sig] = localStateFinding{
			Signature:       sig,
			Disposition:     disp,
			DispositionNote: f.DispositionNote,
			DispositionBy:   f.DispositionBy,
			DispositionAt:   cloneTimePtr(f.DispositionAt),
			Audits:          audits,
		}
	}
	var fileReviews []*store.FileReview
	for _, byPath := range m.fileReviews {
		for _, fr := range byPath {
			cp := *fr
			fileReviews = append(fileReviews, &cp)
			m.savedFileReviews[fr.Path+"\x00"+fr.ContentDigest] = &cp
		}
	}
	sort.Slice(fileReviews, func(i, j int) bool {
		if fileReviews[i].SnapshotID != fileReviews[j].SnapshotID {
			return fileReviews[i].SnapshotID < fileReviews[j].SnapshotID
		}
		return fileReviews[i].Path < fileReviews[j].Path
	})
	disps := make([]localStateFinding, 0, len(m.savedDispositions))
	for _, d := range m.savedDispositions {
		disps = append(disps, d)
	}
	sort.Slice(disps, func(i, j int) bool { return disps[i].Signature < disps[j].Signature })

	notes := make([]*store.ReviewNote, 0, len(m.notes))
	for _, n := range m.notes {
		cp := *n
		notes = append(notes, &cp)
	}
	sort.Slice(notes, func(i, j int) bool { return notes[i].ID < notes[j].ID })
	m.savedNotes = notes

	rules := make([]*store.LearnedRule, 0, len(m.learnedRules))
	for _, lr := range m.learnedRules {
		cp := *lr
		rules = append(rules, &cp)
	}
	sort.Slice(rules, func(i, j int) bool { return rules[i].ID < rules[j].ID })

	views := make([]*store.QueueSavedView, 0, len(m.queueViews))
	for _, v := range m.queueViews {
		cp := *v
		views = append(views, &cp)
	}
	sort.Slice(views, func(i, j int) bool { return views[i].ID < views[j].ID })

	looks := make([]*store.ReviewLook, 0, len(m.reviewLooks))
	for _, l := range m.reviewLooks {
		cp := *l
		looks = append(looks, &cp)
	}
	sort.Slice(looks, func(i, j int) bool { return looks[i].ID < looks[j].ID })

	overrides := make([]*store.PolicyOverride, 0, len(m.policyOverrides))
	for _, o := range m.policyOverrides {
		overrides = append(overrides, clonePolicyOverride(o))
	}
	sort.Slice(overrides, func(i, j int) bool {
		return policyOverrideKey(overrides[i].WorkspaceID, overrides[i].RepositoryID) <
			policyOverrideKey(overrides[j].WorkspaceID, overrides[j].RepositoryID)
	})

	payload, err := json.MarshalIndent(localStateFile{
		SchemaVersion:   localStateSchemaVersion,
		UpdatedAt:       time.Now().UTC(),
		FileReviews:     fileReviews,
		Dispositions:    disps,
		Notes:           notes,
		LearnedRules:    rules,
		QueueViews:      views,
		ReviewLooks:     looks,
		PolicyOverrides: overrides,
	}, "", "  ")
	if err != nil {
		m.localStateErr = "local state persistence failed: encode error"
		return
	}
	payload = append(payload, '\n')
	if err := writeAtomicStateFile(path, payload); err != nil {
		m.localStateErr = "local state persistence failed: write error"
		return
	}
	m.localStateErr = ""
}

func writeAtomicStateFile(path string, data []byte) error {
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refuse symlink %q", path)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".diffotter-state-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if err := tmp.Chmod(0o600); err != nil {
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
