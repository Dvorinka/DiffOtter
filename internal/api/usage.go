package api

import (
	"encoding/csv"
	"io"
	"strconv"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/store"
)

// UsageExportRow is one aggregated usage group in a workspace usage export.
// Unknown usage and cost stay in their own count columns and are never added
// to the known token or cost sums.
type UsageExportRow struct {
	Repository       string  `json:"repository"`
	Provider         string  `json:"provider"`
	Day              string  `json:"day"`
	Runs             int64   `json:"runs"`
	InputTokens      int64   `json:"inputTokens"`
	OutputTokens     int64   `json:"outputTokens"`
	CostUSD          float64 `json:"costUsd"`
	UsageKnownRuns   int64   `json:"usageKnownRuns"`
	UnknownUsageRuns int64   `json:"unknownUsageRuns"`
	CostKnownRuns    int64   `json:"costKnownRuns"`
	UnknownCostRuns  int64   `json:"unknownCostRuns"`
}

// UsageExportTotals sums every row of a usage export.
type UsageExportTotals struct {
	Runs             int64   `json:"runs"`
	InputTokens      int64   `json:"inputTokens"`
	OutputTokens     int64   `json:"outputTokens"`
	CostUSD          float64 `json:"costUsd"`
	UsageKnownRuns   int64   `json:"usageKnownRuns"`
	UnknownUsageRuns int64   `json:"unknownUsageRuns"`
	CostKnownRuns    int64   `json:"costKnownRuns"`
	UnknownCostRuns  int64   `json:"unknownCostRuns"`
}

// UsageExport is the deterministic JSON wire form of GET /v1/workspace/usage
// and `diffotter usage --format json`.
type UsageExport struct {
	Workspace string            `json:"workspace"`
	From      time.Time         `json:"from"`
	To        time.Time         `json:"to"`
	Rows      []UsageExportRow  `json:"rows"`
	Totals    UsageExportTotals `json:"totals"`
}

// NewUsageExport converts aggregated store rows into the wire export. Rows
// keep the deterministic day/repository/provider order from
// store.AggregateUsage.
func NewUsageExport(workspace string, rng store.UsageRange, rows []*store.UsageRow) *UsageExport {
	export := &UsageExport{
		Workspace: workspace,
		From:      rng.From.UTC(),
		To:        rng.To.UTC(),
		Rows:      make([]UsageExportRow, 0, len(rows)),
	}
	for _, row := range rows {
		export.Rows = append(export.Rows, UsageExportRow{
			Repository:       row.Repository,
			Provider:         row.Provider,
			Day:              row.Day,
			Runs:             row.Runs,
			InputTokens:      row.InputTokens,
			OutputTokens:     row.OutputTokens,
			CostUSD:          row.CostUSD,
			UsageKnownRuns:   row.UsageKnownRuns,
			UnknownUsageRuns: row.UnknownUsageRuns,
			CostKnownRuns:    row.CostKnownRuns,
			UnknownCostRuns:  row.UnknownCostRuns,
		})
	}
	totals := store.SumUsageRows(rows)
	export.Totals = UsageExportTotals{
		Runs:             totals.Runs,
		InputTokens:      totals.InputTokens,
		OutputTokens:     totals.OutputTokens,
		CostUSD:          totals.CostUSD,
		UsageKnownRuns:   totals.UsageKnownRuns,
		UnknownUsageRuns: totals.UnknownUsageRuns,
		CostKnownRuns:    totals.CostKnownRuns,
		UnknownCostRuns:  totals.UnknownCostRuns,
	}
	return export
}

// neutraliseCSVCell prefixes a single quote when a text cell starts with a
// character spreadsheet programs treat as a formula or command (= + - @ tab
// CR), so exported repository and provider names cannot execute formulas on
// open.
func neutraliseCSVCell(cell string) string {
	if cell == "" {
		return cell
	}
	switch cell[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + cell
	}
	return cell
}

// usageCSVHeader is the CSV column order for usage exports.
var usageCSVHeader = []string{
	"repository", "provider", "day", "runs",
	"input_tokens", "output_tokens", "cost_usd",
	"usage_known_runs", "unknown_usage_runs",
	"cost_known_runs", "unknown_cost_runs",
}

// WriteUsageCSV writes the export as CSV with a header row, one row per
// group in deterministic order, and a final TOTAL row. Line endings are CRLF.
// Every text cell is neutralised against formula injection.
func WriteUsageCSV(w io.Writer, export *UsageExport) error {
	cw := csv.NewWriter(w)
	cw.UseCRLF = true
	if err := cw.Write(usageCSVHeader); err != nil {
		return err
	}
	writeRow := func(repository, provider, day string, runs, input, output int64, cost float64, usageKnown, usageUnknown, costKnown, costUnknown int64) error {
		return cw.Write([]string{
			neutraliseCSVCell(repository),
			neutraliseCSVCell(provider),
			neutraliseCSVCell(day),
			strconv.FormatInt(runs, 10),
			strconv.FormatInt(input, 10),
			strconv.FormatInt(output, 10),
			strconv.FormatFloat(cost, 'f', -1, 64),
			strconv.FormatInt(usageKnown, 10),
			strconv.FormatInt(usageUnknown, 10),
			strconv.FormatInt(costKnown, 10),
			strconv.FormatInt(costUnknown, 10),
		})
	}
	for _, row := range export.Rows {
		if err := writeRow(row.Repository, row.Provider, row.Day, row.Runs,
			row.InputTokens, row.OutputTokens, row.CostUSD,
			row.UsageKnownRuns, row.UnknownUsageRuns, row.CostKnownRuns, row.UnknownCostRuns); err != nil {
			return err
		}
	}
	t := export.Totals
	if err := writeRow("TOTAL", "", "", t.Runs, t.InputTokens, t.OutputTokens, t.CostUSD,
		t.UsageKnownRuns, t.UnknownUsageRuns, t.CostKnownRuns, t.UnknownCostRuns); err != nil {
		return err
	}
	cw.Flush()
	return cw.Error()
}
