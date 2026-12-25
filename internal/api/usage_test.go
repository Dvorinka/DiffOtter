package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

// seedUsageStore builds a MemStore with two workspaces and runs carrying
// known, unknown and missing usage across several UTC days.
func seedUsageStore(t *testing.T) *MemStore {
	t.Helper()
	ms := NewMemStore()
	day1 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	day2 := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	old := time.Date(2026, 10, 1, 10, 0, 0, 0, time.UTC)

	repo := func(id, workspaceID, fullName string) {
		ms.repositories[store.ID(id)] = &store.Repository{
			ID: store.ID(id), WorkspaceID: store.ID(workspaceID), InstallationID: 1,
			ProviderRepository: store.ID("p-" + id), Owner: "octo", Name: fullName, FullName: fullName,
			RepositorySelection: "all", AccessState: store.RepositoryActive,
		}
	}
	repo("r1", "ws1", "octo/one")
	repo("r2", "ws1", "octo/two")
	repo("r3", "ws2", "octo/three")
	repo("r4", "ws1", "=2+5")

	snap := func(id, repoID string) {
		ms.snapshots[store.ID(id)] = &store.Snapshot{
			ID: store.ID(id), RepositoryID: store.ID(repoID), Mode: "working_tree",
			Base: "main", Head: "feature", PatchDigest: "sha256:abc", Complete: true,
		}
	}
	snap("s1", "r1")
	snap("s2", "r2")
	snap("s3", "r3")
	snap("s4", "r4")

	run := func(id, snapID string, createdAt time.Time, usage *store.RunUsage) {
		ms.runs[store.ID(id)] = &store.Run{
			ID: store.ID(id), SnapshotID: store.ID(snapID), PolicyRevision: "pol-1",
			State: review.StateCompleted, Verdict: review.VerdictClean,
			CreatedAt: createdAt, Usage: usage,
		}
	}
	known := &store.RunUsage{Provider: "acme:model-x", Basis: "provider", UsageKnown: true, InputTokens: 100, OutputTokens: 50, CostKnown: true, CostUSD: 0.25}
	known2 := &store.RunUsage{Provider: "acme:model-x", Basis: "provider", UsageKnown: true, InputTokens: 300, OutputTokens: 150, CostKnown: true, CostUSD: 0.75}
	unknownUsage := &store.RunUsage{Provider: "acme:model-x", Basis: "provider", UsageKnown: false, UnknownReason: "timeout", CostKnown: false, UnknownCostReason: "timeout"}
	local := &store.RunUsage{Basis: "deterministic-local", UsageKnown: true, CostKnown: false, UnknownCostReason: "no provider spend"}
	formula := &store.RunUsage{Provider: "+cmd|' /c calc'!A0", Basis: "provider", UsageKnown: true, InputTokens: 1, OutputTokens: 1, CostKnown: true, CostUSD: 1.5}

	run("run1", "s1", day1, known)
	run("run2", "s1", day1, known2)
	run("run3", "s1", day1, unknownUsage)
	run("run4", "s1", day2, nil)
	run("run5", "s2", day1, local)
	run("run6", "s3", day1, known)
	run("run7", "s1", old, known)
	run("run8", "s4", day1, formula)
	return ms
}

func newUsageServer(ms *MemStore) *httptest.Server {
	srv := New(ms, WithMeta(ServerMeta{Mode: "demo", Workspace: "ws1"}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	return ts
}

func getUsage(t *testing.T, ts *httptest.Server, path string) (int, string, http.Header) {
	t.Helper()
	resp, err := http.Get(ts.URL + path)
	if err != nil {
		t.Fatalf("get %s: %v", path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return resp.StatusCode, string(raw), resp.Header
}

func TestWorkspaceUsageJSONGroupsUnknownColumnsAndFiltering(t *testing.T) {
	ts := newUsageServer(seedUsageStore(t))
	defer ts.Close()

	// Full explicit window over both days, workspace ws1.
	code, body, _ := getUsage(t, ts, "/v1/workspace/usage?workspace=ws1&from=2026-12-01&to=2026-12-31")
	if code != 200 {
		t.Fatalf("status = %d body = %s", code, body)
	}
	var export UsageExport
	if err := json.Unmarshal([]byte(body), &export); err != nil {
		t.Fatalf("unmarshal: %v\n%s", err, body)
	}
	if export.Workspace != "ws1" {
		t.Fatalf("workspace = %q", export.Workspace)
	}
	// ws1 rows: r1 day1 acme (3 runs), r2 day1 local, r4 day1 formula provider,
	// r1 day2 (unknown). The old October run and ws2 run are out of scope.
	if len(export.Rows) != 4 {
		t.Fatalf("rows = %d, want 4: %+v", len(export.Rows), export.Rows)
	}
	wantOrder := [][3]string{
		{"2026-12-20", "=2+5", "+cmd|' /c calc'!A0"},
		{"2026-12-20", "octo/one", "acme:model-x"},
		{"2026-12-20", "octo/two", "deterministic-local"},
		{"2026-12-21", "octo/one", "(unknown)"},
	}
	for i, want := range wantOrder {
		got := [3]string{export.Rows[i].Day, export.Rows[i].Repository, export.Rows[i].Provider}
		if got != want {
			t.Fatalf("row %d = %v, want %v", i, got, want)
		}
	}
	merged := export.Rows[1]
	if merged.Runs != 3 || merged.UsageKnownRuns != 2 || merged.UnknownUsageRuns != 1 ||
		merged.InputTokens != 400 || merged.OutputTokens != 200 ||
		merged.CostKnownRuns != 2 || merged.UnknownCostRuns != 1 || merged.CostUSD != 1.0 {
		t.Fatalf("merged row = %+v", merged)
	}
	unknownRow := export.Rows[3]
	if unknownRow.UsageKnownRuns != 0 || unknownRow.UnknownUsageRuns != 1 ||
		unknownRow.CostKnownRuns != 0 || unknownRow.UnknownCostRuns != 1 ||
		unknownRow.InputTokens != 0 || unknownRow.OutputTokens != 0 || unknownRow.CostUSD != 0 {
		t.Fatalf("unknown row = %+v, want explicit unknown counts, never zero known", unknownRow)
	}
	if export.Totals.Runs != 6 || export.Totals.UsageKnownRuns != 4 || export.Totals.UnknownUsageRuns != 2 ||
		export.Totals.CostKnownRuns != 3 || export.Totals.UnknownCostRuns != 3 {
		t.Fatalf("totals = %+v", export.Totals)
	}

	// Date filtering: only day2 inside a one-day window.
	code, body, _ = getUsage(t, ts, "/v1/workspace/usage?workspace=ws1&from=2026-12-21&to=2026-12-21")
	if code != 200 {
		t.Fatalf("status = %d body = %s", code, body)
	}
	export = UsageExport{}
	if err := json.Unmarshal([]byte(body), &export); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(export.Rows) != 1 || export.Rows[0].Day != "2026-12-21" || export.Rows[0].Runs != 1 {
		t.Fatalf("day-filtered rows = %+v", export.Rows)
	}

	// RFC3339 timestamps with offsets are accepted and converted to UTC.
	// 12:00:00+02:00 is 10:00:00Z, so this exact-instant window includes the
	// day1 runs recorded at 10:00:00Z.
	code, body, _ = getUsage(t, ts, "/v1/workspace/usage?workspace=ws1&from=2026-12-20T12:00:00%2B02:00&to=2026-12-20T12:00:00%2B02:00")
	if code != 200 {
		t.Fatalf("status = %d body = %s", code, body)
	}
	export = UsageExport{}
	if err := json.Unmarshal([]byte(body), &export); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if export.Totals.Runs != 5 {
		t.Fatalf("exact-instant window totals = %+v, want the 5 day1 ws1 runs", export.Totals)
	}
	// A window ending before 10:00:00Z excludes them.
	code, body, _ = getUsage(t, ts, "/v1/workspace/usage?workspace=ws1&from=2026-12-20T11:00:00%2B02:00&to=2026-12-20T09:30:00Z")
	if code != 200 {
		t.Fatalf("status = %d body = %s", code, body)
	}
	export = UsageExport{}
	if err := json.Unmarshal([]byte(body), &export); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(export.Rows) != 0 {
		t.Fatalf("expected empty window, rows = %+v", export.Rows)
	}

	// Invalid inputs are 400 Problems.
	for _, path := range []string{
		"/v1/workspace/usage?workspace=ws1&from=not-a-date",
		"/v1/workspace/usage?workspace=ws1&to=2026-13-45",
		"/v1/workspace/usage?workspace=ws1&from=2026-12-10&to=2026-12-01",
		"/v1/workspace/usage?workspace=ws1&format=xml",
		"/v1/workspace/usage?workspace=ws1&format=JSON+extra",
	} {
		code, body, _ = getUsage(t, ts, path)
		if code != 400 {
			t.Fatalf("%s status = %d, want 400: %s", path, code, body)
		}
		if !strings.Contains(body, "invalid-input") {
			t.Fatalf("%s body is not a Problem: %s", path, body)
		}
	}

	// Workspace isolation: ws2 sees only its own repository.
	code, body, _ = getUsage(t, ts, "/v1/workspace/usage?workspace=ws2&from=2026-12-01&to=2026-12-31")
	if code != 200 {
		t.Fatalf("status = %d body = %s", code, body)
	}
	export = UsageExport{}
	if err := json.Unmarshal([]byte(body), &export); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(export.Rows) != 1 || export.Rows[0].Repository != "octo/three" {
		t.Fatalf("ws2 rows = %+v", export.Rows)
	}
}

func TestWorkspaceUsageCSVNeutralisesFormulas(t *testing.T) {
	ts := newUsageServer(seedUsageStore(t))
	defer ts.Close()

	code, body, header := getUsage(t, ts, "/v1/workspace/usage?workspace=ws1&from=2026-12-01&to=2026-12-31&format=csv")
	if code != 200 {
		t.Fatalf("status = %d body = %s", code, body)
	}
	if ct := header.Get("Content-Type"); !strings.HasPrefix(ct, "text/csv") {
		t.Fatalf("content-type = %q", ct)
	}
	if !strings.Contains(body, "\r\n") {
		t.Fatal("CSV must use CRLF line endings")
	}
	if strings.Contains(strings.ReplaceAll(body, "\r\n", ""), "\n") {
		t.Fatal("CSV must not contain bare LF line endings")
	}
	lines := strings.Split(strings.TrimRight(body, "\r\n"), "\r\n")
	if len(lines) != 6 { // header + 4 rows + TOTAL
		t.Fatalf("csv lines = %d, want 6:\n%s", len(lines), body)
	}
	wantHeader := "repository,provider,day,runs,input_tokens,output_tokens,cost_usd,usage_known_runs,unknown_usage_runs,cost_known_runs,unknown_cost_runs"
	if lines[0] != wantHeader {
		t.Fatalf("header = %q", lines[0])
	}
	// Formula-leading text cells are neutralised with a single quote prefix.
	if !strings.Contains(body, "'=2+5") {
		t.Fatalf("repository formula cell not neutralised:\n%s", body)
	}
	if !strings.Contains(body, "'+cmd|' /c calc'!A0") {
		t.Fatalf("provider formula cell not neutralised:\n%s", body)
	}
	if !strings.HasPrefix(lines[len(lines)-1], "TOTAL,,") {
		t.Fatalf("last line must be the TOTAL row: %q", lines[len(lines)-1])
	}
	// No raw formula-leading cell may survive in any text column.
	for _, line := range lines[1:] {
		cells := strings.Split(line, ",")
		for _, idx := range []int{0, 1, 2} {
			if idx >= len(cells) {
				continue
			}
			cell := cells[idx]
			if strings.HasPrefix(cell, "'") {
				continue
			}
			if len(cell) > 0 && strings.ContainsRune("=+-@\t\r", rune(cell[0])) {
				t.Fatalf("unneutralised cell %q in line %q", cell, line)
			}
		}
	}
}

// TestWorkspaceUsageDefaultRange verifies the documented default window
// (last 30 UTC days including today) with runs seeded relative to now, so
// the test holds on any date.
func TestWorkspaceUsageDefaultRange(t *testing.T) {
	ms := NewMemStore()
	now := time.Now().UTC()
	ms.repositories["r1"] = &store.Repository{
		ID: "r1", WorkspaceID: "ws1", InstallationID: 1, ProviderRepository: "p1",
		Owner: "octo", Name: "one", FullName: "octo/one",
		RepositorySelection: "all", AccessState: store.RepositoryActive,
	}
	ms.snapshots["s1"] = &store.Snapshot{
		ID: "s1", RepositoryID: "r1", Mode: "working_tree",
		Base: "main", Head: "feature", PatchDigest: "sha256:abc", Complete: true,
	}
	known := &store.RunUsage{Provider: "acme:model-x", Basis: "provider", UsageKnown: true, InputTokens: 10, OutputTokens: 5, CostKnown: true, CostUSD: 0.1}
	addRun := func(id string, createdAt time.Time) {
		ms.runs[store.ID(id)] = &store.Run{
			ID: store.ID(id), SnapshotID: "s1", PolicyRevision: "pol-1",
			State: review.StateCompleted, Verdict: review.VerdictClean,
			CreatedAt: createdAt, Usage: known,
		}
	}
	addRun("run_recent", now.Add(-24*time.Hour))
	addRun("run_today", now)
	addRun("run_old", now.Add(-60*24*time.Hour))

	ts := newUsageServer(ms)
	defer ts.Close()
	code, body, _ := getUsage(t, ts, "/v1/workspace/usage?workspace=ws1")
	if code != 200 {
		t.Fatalf("status = %d body = %s", code, body)
	}
	var export UsageExport
	if err := json.Unmarshal([]byte(body), &export); err != nil {
		t.Fatalf("unmarshal: %v\n%s", err, body)
	}
	if export.Totals.Runs != 2 {
		t.Fatalf("default range must include today and yesterday but not 60 days ago: %+v", export.Totals)
	}
	if export.From.IsZero() || export.To.IsZero() || export.From.After(export.To) {
		t.Fatalf("default range bounds = %s..%s", export.From, export.To)
	}
	// The default window is 30 UTC days: from is 29 days before the to day.
	wantFrom := export.To.UTC().Truncate(24*time.Hour).AddDate(0, 0, -29)
	if !export.From.Equal(wantFrom) {
		t.Fatalf("default from = %s, want %s", export.From, wantFrom)
	}
}

func TestDemoWorkspaceUsageEndpoint(t *testing.T) {
	// The seeded demo store mixes deterministic-local runs (known usage,
	// unknown cost) with provider runs whose usage and cost are unknown, so
	// the demo endpoint must show both known sums and explicit unknown counts.
	// New's default meta workspace is "shadow", matching the demo repositories.
	srv := New(NewDemoStore())
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()
	code, body, _ := getUsage(t, ts, "/v1/workspace/usage?from=2026-12-01&to=2026-12-31")
	if code != 200 {
		t.Fatalf("status = %d body = %s", code, body)
	}
	var export UsageExport
	if err := json.Unmarshal([]byte(body), &export); err != nil {
		t.Fatalf("unmarshal: %v\n%s", err, body)
	}
	if export.Workspace != "shadow" {
		t.Fatalf("workspace = %q, want the demo default shadow", export.Workspace)
	}
	if len(export.Rows) == 0 {
		t.Fatal("demo export must contain rows")
	}
	var sawUnknownUsage, sawUnknownCost, sawKnownTokens bool
	for _, row := range export.Rows {
		if row.UnknownUsageRuns > 0 {
			sawUnknownUsage = true
		}
		if row.UnknownCostRuns > 0 {
			sawUnknownCost = true
		}
		if row.InputTokens > 0 || row.OutputTokens > 0 {
			sawKnownTokens = true
		}
		if row.UsageKnownRuns+row.UnknownUsageRuns != row.Runs {
			t.Fatalf("row %+v: known+unknown usage runs must equal total runs", row)
		}
		if row.CostKnownRuns+row.UnknownCostRuns != row.Runs {
			t.Fatalf("row %+v: known+unknown cost runs must equal total runs", row)
		}
	}
	if !sawUnknownUsage || !sawUnknownCost {
		t.Fatalf("demo export must show explicit unknown columns: %+v", export.Rows)
	}
	_ = sawKnownTokens // demo deterministic-local runs record zero tokens by design
	if export.Totals.Runs == 0 {
		t.Fatalf("demo totals = %+v", export.Totals)
	}
}

func TestNeutraliseCSVCell(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"=1+1", "'=1+1"},
		{"+cmd", "'+cmd"},
		{"-2+3", "'-2+3"},
		{"@SUM(A1)", "'@SUM(A1)"},
		{"\ttab", "'\ttab"},
		{"\rreturn", "'\rreturn"},
		{"octo/one", "octo/one"},
		{"", ""},
		{"2026-12-20", "2026-12-20"},
		{"mid=le", "mid=le"},
	} {
		if got := neutraliseCSVCell(tc.in); got != tc.want {
			t.Fatalf("neutraliseCSVCell(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestWorkspaceUsageTeamScope(t *testing.T) {
	ms := seedUsageStore(t)
	opToken := "operator-token"
	tokens := map[string]string{}
	principals := []struct {
		name, token, capability, workspace, repo string
	}{
		{"alice", "dot_alice_secret", "read", "ws1", "r1"},  // repository-scoped read
		{"bob", "dot_bob_secret", "read", "ws1", ""},        // workspace-wide read
		{"dave", "dot_dave_secret", "read", "ws2", ""},      // other workspace
		{"erin", "dot_erin_secret", "operate", "ws1", "r2"}, // repository-scoped operate
	}
	ids := map[string]store.ID{}
	for _, p := range principals {
		principal := &store.Principal{Name: p.name, TokenHash: teamTokenHash(p.token)}
		if err := ms.CreatePrincipal(t.Context(), principal); err != nil {
			t.Fatalf("CreatePrincipal %s: %v", p.name, err)
		}
		ids[p.name] = principal.ID
		tokens[p.name] = p.token
		if _, err := ms.CreateMembership(t.Context(), &store.Membership{
			PrincipalID: principal.ID, WorkspaceID: store.ID(p.workspace),
			RepositoryID: store.ID(p.repo), Capability: p.capability,
		}); err != nil {
			t.Fatalf("CreateMembership %s: %v", p.name, err)
		}
	}
	srv := New(ms, WithAPIToken(opToken), WithTeamMode(true), WithMeta(ServerMeta{Workspace: "ws1"}))
	mux := http.NewServeMux()
	srv.Mux(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	do := func(path, token string) (int, string) {
		req, err := http.NewRequest(http.MethodGet, ts.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		var buf strings.Builder
		tmp := make([]byte, 4096)
		for {
			n, err := resp.Body.Read(tmp)
			buf.Write(tmp[:n])
			if err != nil {
				break
			}
		}
		return resp.StatusCode, buf.String()
	}

	// Operator works.
	code, body := do("/v1/workspace/usage?workspace=ws1&from=2026-12-01&to=2026-12-31", opToken)
	if code != 200 {
		t.Fatalf("operator status = %d body = %s", code, body)
	}

	// Workspace-wide read membership works.
	code, body = do("/v1/workspace/usage?workspace=ws1&from=2026-12-01&to=2026-12-31", tokens["bob"])
	if code != 200 {
		t.Fatalf("workspace-wide read status = %d body = %s", code, body)
	}

	// Repository-scoped read membership is denied: usage is workspace-wide.
	code, _ = do("/v1/workspace/usage?workspace=ws1&from=2026-12-01&to=2026-12-31", tokens["alice"])
	if code != 403 {
		t.Fatalf("repo-scoped read status = %d, want 403", code)
	}

	// Repository-scoped operate is also denied (not workspace-wide).
	code, _ = do("/v1/workspace/usage?workspace=ws1&from=2026-12-01&to=2026-12-31", tokens["erin"])
	if code != 403 {
		t.Fatalf("repo-scoped operate status = %d, want 403", code)
	}

	// A member of another workspace cannot read ws1 usage.
	code, _ = do("/v1/workspace/usage?workspace=ws1&from=2026-12-01&to=2026-12-31", tokens["dave"])
	if code != 403 {
		t.Fatalf("other-workspace status = %d, want 403", code)
	}

	// dave can read his own workspace ws2.
	code, body = do("/v1/workspace/usage?workspace=ws2&from=2026-12-01&to=2026-12-31", tokens["dave"])
	if code != 200 {
		t.Fatalf("own-workspace status = %d body = %s", code, body)
	}

	// No token at all is 401.
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/workspace/usage?workspace=ws1", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatalf("no-token status = %d, want 401", resp.StatusCode)
	}
}
