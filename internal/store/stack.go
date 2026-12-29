package store

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
)

// Finding lifecycle states set automatically by DiffOtter (R50-11).
const (
	LifecyclePosted     = "posted"
	LifecycleFixed      = "fixed"
	LifecycleMergedOpen = "merged_open"
	LifecycleOutdated   = "outdated"
)

// ComputeFindingFingerprint returns a stable fingerprint based on category,
// normalized path, and surrounding context/message so findings can be matched
// across pushes even when line numbers shift.
func ComputeFindingFingerprint(category, path, message string) string {
	normCat := strings.ToLower(strings.TrimSpace(category))
	normPath := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(path, "\\", "/")))
	normMsg := strings.ToLower(strings.Join(strings.Fields(message), " "))
	if len(normMsg) > 120 {
		normMsg = normMsg[:120]
	}
	sum := sha256.Sum256([]byte(normCat + "|" + normPath + "|" + normMsg))
	return hex.EncodeToString(sum[:12])
}

// StackInfo describes a PR's position in a Graphite-style base->head PR chain.
type StackInfo struct {
	ChainID  string `json:"chainId"`
	Index    int    `json:"index"` // 1-based from bottom of stack
	Total    int    `json:"total"`
	ParentPR int    `json:"parentPr,omitempty"`
	ChildPRs []int  `json:"childPrs,omitempty"`
}

// StackCandidate represents the minimal PR metadata for chain detection.
type StackCandidate struct {
	Number  int
	BaseRef string
	HeadRef string
}

// DetectStacks identifies chains where pr.BaseRef == other.HeadRef inside one
// repository and returns StackInfo keyed by PR number.
func DetectStacks(prs []StackCandidate) map[int]StackInfo {
	byHead := make(map[string]int, len(prs))
	for _, pr := range prs {
		if pr.HeadRef != "" && pr.Number > 0 {
			byHead[pr.HeadRef] = pr.Number
		}
	}
	parent := map[int]int{}
	children := map[int][]int{}
	for _, pr := range prs {
		if pr.BaseRef == "" {
			continue
		}
		if pNum, ok := byHead[pr.BaseRef]; ok && pNum != pr.Number {
			parent[pr.Number] = pNum
			children[pNum] = append(children[pNum], pr.Number)
		}
	}
	for k := range children {
		sort.Ints(children[k])
	}
	out := map[int]StackInfo{}
	visited := map[int]bool{}
	for _, pr := range prs {
		if _, hasParent := parent[pr.Number]; hasParent {
			continue
		}
		if len(children[pr.Number]) == 0 {
			continue
		}
		// Walk down BFS from root of stack.
		var order []int
		queue := []int{pr.Number}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			if visited[cur] {
				continue
			}
			visited[cur] = true
			order = append(order, cur)
			queue = append(queue, children[cur]...)
		}
		if len(order) < 2 {
			continue
		}
		sum := sha256.Sum256([]byte(pr.HeadRef))
		chainID := "stack-" + hex.EncodeToString(sum[:4])
		for idx, num := range order {
			info := StackInfo{
				ChainID:  chainID,
				Index:    idx + 1,
				Total:    len(order),
				ParentPR: parent[num],
				ChildPRs: children[num],
			}
			out[num] = info
		}
	}
	return out
}
