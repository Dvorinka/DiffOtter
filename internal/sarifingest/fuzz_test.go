package sarifingest

import "testing"

func FuzzParse(f *testing.F) {
	f.Add([]byte(`{"version":"2.1.0","runs":[]}`))
	f.Add([]byte(sarifDoc("gosec", "G101", "error", "msg", 1, 2)))
	f.Add([]byte(`{"version":"2.1.0","runs":[{"tool":{"driver":{"name":"t"}},"results":[{"ruleId":"r","message":{"text":"m"},"locations":[{"physicalLocation":{"artifactLocation":{"uri":"a.go"},"region":{"startLine":1}}}]}]}]}`))
	f.Add([]byte(`{`))
	f.Fuzz(func(t *testing.T, data []byte) {
		log, err := Parse(data)
		if err != nil {
			return
		}
		if len(log.Runs) > MaxRuns {
			t.Fatalf("runs = %d exceeds limit", len(log.Runs))
		}
		snap := fixtureSnapshot()
		if _, err := Ingest(data, snap, nil); err != nil {
			t.Fatalf("Parse succeeded but Ingest failed: %v", err)
		}
	})
}
