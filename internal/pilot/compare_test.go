package pilot

import (
	"testing"
)

func TestCompareLedgersExactVariantAndCost(t *testing.T) {
	l1 := `{"schemaVersion":1,"kind":"pilot-ledger-row","caseId":"c1","engine":"diffotter","buildSha":"aaa","manifestDigest":"m1","case":{"repo":"octo/a","mode":"base","base":"b1","head":"h1","patchDigest":"p1"},"engineInput":{"scope":"offline","permissions":"none"},"result":{"state":"completed","verdict":"needs_attention","coverageFilesSeen":1,"coverageFilesAnalyzed":1,"suppressed":0,"evidenceRefs":[]},"ops":{"status":"pass","startedAt":"","finishedAt":"","durationMs":10,"attempts":1,"replayCommand":""},"cost":{"execMs":10,"basis":"provider","costKnown":true,"cost":0.01,"currency":"USD"},"decision":{"matched":1,"matchedFindings":[{"severity":"warning","category":"security","path":"a.go","side":"new","startLine":3,"endLine":3,"message":"msg A"}],"missed":[],"unexpected":[]}}`
	l2 := `{"schemaVersion":1,"kind":"pilot-ledger-row","caseId":"c1","engine":"baseline","buildSha":"bbb","manifestDigest":"m1","case":{"repo":"octo/a","mode":"base","base":"b1","head":"h1","patchDigest":"p1"},"engineInput":{"scope":"offline","permissions":"none"},"result":{"state":"completed","verdict":"needs_attention","coverageFilesSeen":1,"coverageFilesAnalyzed":1,"suppressed":0,"evidenceRefs":[]},"ops":{"status":"pass","startedAt":"","finishedAt":"","durationMs":20,"attempts":1,"replayCommand":""},"cost":{"execMs":20,"basis":"provider","costKnown":true,"cost":0.02,"currency":"USD"},"decision":{"matched":1,"matchedFindings":[{"severity":"warning","category":"security","path":"a.go","side":"new","startLine":3,"endLine":3,"message":"msg B"}],"missed":[],"unexpected":[]}}`
	report, err := CompareLedgers([]NamedLedger{
		{Name: "diffotter.jsonl", Content: l1},
		{Name: "baseline.jsonl", Content: l2},
	})
	if err != nil {
		t.Fatalf("CompareLedgers: %v", err)
	}
	if report.Summary.Cases != 1 || report.Summary.ComparableCases != 1 || report.Summary.MatchedAllAnchorVariant != 1 {
		t.Fatalf("unexpected summary: %+v", report.Summary)
	}
	if !report.Cost.Comparable || report.Cost.Basis != "provider" {
		t.Fatalf("unexpected cost: %+v", report.Cost)
	}
}
