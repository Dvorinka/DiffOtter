package engine

import (
	"fmt"
	"unicode/utf8"

	"github.com/Dvorinka/DiffOtter/internal/patch"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

const (
	// MaxProviderBatchRequests bounds the total number of provider requests
	// for one run when a large text diff must be split across batches. The
	// per-request cap (Budgets.MaxPatchBytes) stays strict for every request.
	MaxProviderBatchRequests = 24
	// MaxProviderBatchBytes bounds the total patch bytes sent across all
	// provider batches for one run (including repeated file headers).
	MaxProviderBatchBytes = 4 * 1024 * 1024
	// maxProviderBatchSkipReasons bounds explicit skipped-chunk reasons.
	maxProviderBatchSkipReasons = 64
)

type batchBlock struct {
	path   string
	whole  []byte
	header []byte
	hunks  [][]byte
}

type batchBuilder struct {
	blocks []batchBlock
	size   int
}

func (b *batchBuilder) bytes() []byte {
	total := 0
	for _, block := range b.blocks {
		if block.whole != nil {
			total += len(block.whole)
		} else {
			total += len(block.header)
			for _, h := range block.hunks {
				total += len(h)
			}
		}
	}
	out := make([]byte, 0, total)
	for _, block := range b.blocks {
		if block.whole != nil {
			out = append(out, block.whole...)
			continue
		}
		out = append(out, block.header...)
		for _, h := range block.hunks {
			out = append(out, h...)
		}
	}
	return out
}

type providerUnit struct {
	path   string
	whole  []byte
	header []byte
	hunk   []byte
}

func providerFileEligible(snap *snapshot.Snapshot, file patch.File) bool {
	if file.Binary {
		return false
	}
	paths := []string{file.Path, file.OldPath, file.BinaryPath}
	if snap != nil {
		for _, sf := range snap.Files {
			if sf.Skipped || sf.Binary {
				for _, p := range paths {
					if p != "" && (sf.Path == p || sf.OldPath == p) {
						return false
					}
				}
			}
		}
	}
	return true
}

func rawFilePaths(raw []byte) (path string, binary bool) {
	parsed := patch.Parse(raw)
	if len(parsed) == 0 {
		return "", false
	}
	for _, f := range parsed {
		if f.Binary {
			binary = true
		}
		if f.Path != "" {
			path = f.Path
		} else if f.OldPath != "" {
			path = f.OldPath
		} else if f.BinaryPath != "" {
			path = f.BinaryPath
		}
	}
	return path, binary
}

// buildProviderBatches deterministically splits a complete snapshot patch into
// bounded provider requests. Each request is at most maxBytes and valid UTF-8.
// Files marked skipped or binary in the snapshot (or binary in the patch) are
// never sent. Oversized files split on hunk boundaries with exact original
// line numbers; a hunk that cannot fit is never truncated and is reported with
// its path and reason. Global request, byte and cancellation bounds are
// enforced by the caller; this function enforces request and byte caps and
// returns explicit skipped reasons.
func buildProviderBatches(snap *snapshot.Snapshot, maxBytes int) (batches [][]byte, skipped []string) {
	if maxBytes <= 0 {
		maxBytes = MaxProviderPatchBytes
	}
	if snap == nil {
		return nil, nil
	}
	if len(snap.Patch) == 0 {
		if len(snap.Files) == 0 {
			return [][]byte{{}}, nil
		}
		eligible := false
		for _, f := range snap.Files {
			if !f.Skipped && !f.Binary {
				eligible = true
				break
			}
		}
		if eligible {
			return [][]byte{{}}, nil
		}
		return nil, nil
	}
	rawFiles := patch.SplitRawFiles(snap.Patch)
	units := make([]providerUnit, 0, len(rawFiles))
	suppressedReasons := 0
	addSkip := func(format string, args ...any) {
		if len(skipped) >= maxProviderBatchSkipReasons {
			suppressedReasons++
			return
		}
		skipped = append(skipped, fmt.Sprintf(format, args...))
	}
	for _, raw := range rawFiles {
		path, parsedBinary := rawFilePaths(raw.Raw)
		eligible := !parsedBinary
		parsed := patch.Parse(raw.Raw)
		for _, f := range parsed {
			if !providerFileEligible(snap, f) {
				eligible = false
				break
			}
		}
		if !eligible {
			continue
		}
		if path == "" {
			path = "<unknown>"
		}
		if len(raw.Raw) <= maxBytes {
			if !utf8.Valid(raw.Raw) {
				addSkip("provider input requires UTF-8 patch text: path=%q bytes=%d", path, len(raw.Raw))
				continue
			}
			units = append(units, providerUnit{path: path, whole: raw.Raw})
			continue
		}
		if len(raw.Hunks) == 0 {
			addSkip("provider input limit exceeded: patch path=%q is %d bytes (limit %d)", path, len(raw.Raw), maxBytes)
			continue
		}
		for i, hunk := range raw.Hunks {
			pieceLen := len(raw.Header) + len(hunk)
			if pieceLen > maxBytes {
				addSkip("provider input limit exceeded: patch path=%q hunk=%d is %d bytes (limit %d)", path, i+1, pieceLen, maxBytes)
				continue
			}
			piece := make([]byte, 0, pieceLen)
			piece = append(piece, raw.Header...)
			piece = append(piece, hunk...)
			if !utf8.Valid(piece) {
				addSkip("provider input requires UTF-8 patch text: path=%q hunk=%d bytes=%d", path, i+1, pieceLen)
				continue
			}
			units = append(units, providerUnit{path: path, header: raw.Header, hunk: hunk})
		}
	}
	if len(units) == 0 {
		if suppressedReasons > 0 {
			skipped = append(skipped, fmt.Sprintf("provider batch skipped %d additional chunk(s) over reason bound", suppressedReasons))
		}
		return nil, skipped
	}
	var builders []*batchBuilder
	current := &batchBuilder{}
	flush := func() {
		if len(current.blocks) > 0 {
			builders = append(builders, current)
			current = &batchBuilder{}
		}
	}
	coveredBytes := 0
	for _, unit := range units {
		increment := len(unit.whole)
		if unit.whole == nil {
			increment = len(unit.hunk)
			if len(current.blocks) == 0 || current.blocks[len(current.blocks)-1].whole != nil || current.blocks[len(current.blocks)-1].path != unit.path {
				increment += len(unit.header)
			}
		}
		// Start a new request when the unit would exceed the per-request cap.
		if len(current.blocks) > 0 && current.size+increment > maxBytes {
			flush()
		}
		// Recompute the increment after a possible flush (new request means a
		// repeated file header for split hunks).
		if unit.whole == nil {
			increment = len(unit.hunk)
			if len(current.blocks) == 0 || current.blocks[len(current.blocks)-1].whole != nil || current.blocks[len(current.blocks)-1].path != unit.path {
				increment += len(unit.header)
			}
		}
		newRequest := len(current.blocks) == 0
		requestCount := len(builders)
		if newRequest {
			requestCount++
		}
		if requestCount > MaxProviderBatchRequests || coveredBytes+increment > MaxProviderBatchBytes {
			addSkip("provider batch skipped path=%q reason=batch_budget_exhausted bytes=%d requests=%d byte_budget=%d request_budget=%d", unit.path, increment, len(builders)+boolInt(newRequest), MaxProviderBatchBytes, MaxProviderBatchRequests)
			continue
		}
		if unit.whole != nil {
			current.blocks = append(current.blocks, batchBlock{path: unit.path, whole: unit.whole})
		} else if last := len(current.blocks) - 1; last >= 0 && current.blocks[last].whole == nil && current.blocks[last].path == unit.path {
			current.blocks[last].hunks = append(current.blocks[last].hunks, unit.hunk)
		} else {
			current.blocks = append(current.blocks, batchBlock{path: unit.path, header: unit.header, hunks: [][]byte{unit.hunk}})
		}
		current.size += increment
		coveredBytes += increment
	}
	flush()
	for _, b := range builders {
		batches = append(batches, b.bytes())
	}
	if suppressedReasons > 0 {
		skipped = append(skipped, fmt.Sprintf("provider batch skipped %d additional chunk(s) over reason bound", suppressedReasons))
	}
	return batches, skipped
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
