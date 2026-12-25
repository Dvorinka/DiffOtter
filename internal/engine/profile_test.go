package engine

import (
	"context"
	"testing"

	"github.com/Dvorinka/DiffOtter/internal/policy"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/snapshot"
)

func profileFixtureSnapshot() *snapshot.Snapshot {
	return testSnapshot(`diff --git a/app.js b/app.js
--- a/app.js
+++ b/app.js
@@ -1,2 +1,3 @@
 console.log("start")
+debugger;
 console.log("end")
`, snapshot.File{Path: "app.js", Status: snapshot.FileModified, Added: 1})
}

func TestRunProfileThresholds(t *testing.T) {
	snap := profileFixtureSnapshot()

	defaultResult := Run(context.Background(), snap, Options{})
	validateResult(t, defaultResult)
	if defaultResult.Verdict != review.VerdictNeedsAttention || len(defaultResult.Findings) != 1 || len(defaultResult.Suppressed) != 0 {
		t.Fatalf("default result = %+v", defaultResult)
	}

	quiet, err := policy.Parse([]byte(`{"schemaVersion":1,"profile":"quiet"}`))
	if err != nil {
		t.Fatal(err)
	}
	qResult := Run(context.Background(), snap, Options{Policy: quiet})
	validateResult(t, qResult)
	if qResult.State != review.StateCompleted || qResult.Verdict != review.VerdictClean || len(qResult.Findings) != 0 {
		t.Fatalf("quiet result = %+v", qResult)
	}
	if len(qResult.Suppressed) != 1 || qResult.Suppressed[0].Reason != "below quiet profile minimum severity (error)" {
		t.Fatalf("quiet suppressed = %+v", qResult.Suppressed)
	}
	if quiet.EffectiveFailOn() != "error" {
		t.Fatalf("quiet failOn = %q", quiet.EffectiveFailOn())
	}

	chill, _ := policy.Parse([]byte(`{"schemaVersion":1,"profile":"chill"}`))
	cResult := Run(context.Background(), snap, Options{Policy: chill})
	validateResult(t, cResult)
	if cResult.Verdict != review.VerdictNeedsAttention || len(cResult.Findings) != 1 || len(cResult.Suppressed) != 0 {
		t.Fatalf("chill result = %+v", cResult)
	}

	assertive, _ := policy.Parse([]byte(`{"schemaVersion":1,"profile":"assertive"}`))
	aResult := Run(context.Background(), snap, Options{Policy: assertive})
	validateResult(t, aResult)
	if aResult.Verdict != review.VerdictNeedsAttention || len(aResult.Findings) != 1 {
		t.Fatalf("assertive result = %+v", aResult)
	}

	override, _ := policy.Parse([]byte(`{"schemaVersion":1,"profile":"quiet","minSeverity":"info"}`))
	oResult := Run(context.Background(), snap, Options{Policy: override})
	validateResult(t, oResult)
	if oResult.Verdict != review.VerdictNeedsAttention || len(oResult.Findings) != 1 || len(oResult.Suppressed) != 0 {
		t.Fatalf("override result = %+v", oResult)
	}

	explicitMin, _ := policy.Parse([]byte(`{"schemaVersion":1,"profile":"assertive","minSeverity":"error"}`))
	eResult := Run(context.Background(), snap, Options{Policy: explicitMin})
	validateResult(t, eResult)
	if len(eResult.Findings) != 0 || len(eResult.Suppressed) != 1 || eResult.Suppressed[0].Reason != "below minimum severity (error)" {
		t.Fatalf("explicit min suppression = %+v", eResult.Suppressed)
	}
}
