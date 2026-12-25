package api

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/explain"
)

// handleAskRun answers one bounded question strictly from the stored run,
// snapshot, findings and review facts of the exact reviewed head (R30-16).
// It is a read-only endpoint: it never writes, mutates or audits anything,
// never executes stored text, and never calls a provider unless one is
// explicitly configured (no server provider hook is wired in this slice, so
// provider requests are refused provider_not_configured). Unknown runs and
// out-of-scope repositories 404 through the shared authorizeRun scope check;
// stale expected-SHA pins are refused stale_head without leaking stored
// values; oversized questions or history are rejected 400.
func (s *Server) handleAskRun(w http.ResponseWriter, r *http.Request) {
	workspace, prob := s.authRequired(r)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	run, snap, repo, prob := s.authorizeRun(r, pathValue(r, "runId"), workspace)
	if prob != nil {
		writeProblem(w, prob)
		return
	}
	var req AskRequest
	if prob := decodeJSONBody(r, &req); prob != nil {
		writeProblem(w, prob)
		return
	}
	if strings.TrimSpace(req.Question) == "" {
		writeProblem(w, InvalidInput(routeOf(r), "question is required"))
		return
	}
	history := make([]explain.HistoryEntry, 0, len(req.History))
	for _, h := range req.History {
		history = append(history, explain.HistoryEntry{Question: h.Question, Status: h.Status})
	}
	if reason := explain.ValidateRequest(req.Question, history); reason != "" {
		switch reason {
		case explain.RefusalQuestionTooLarge:
			writeProblem(w, InvalidInput(routeOf(r), fmt.Sprintf("question exceeds the %d-byte bound", explain.MaxQuestionBytes)))
		default:
			writeProblem(w, InvalidInput(routeOf(r), fmt.Sprintf("history exceeds the bound of %d entries / %d bytes", explain.MaxHistoryEntries, explain.MaxHistoryTotalBytes)))
		}
		return
	}
	findings, err := s.store.ListFindings(r.Context(), run.ID)
	if err != nil {
		writeProblem(w, internalServerError(routeOf(r), fmt.Sprintf("list findings: %v", err)))
		return
	}
	// No server provider hook is wired: the provider interface defaults to
	// nil and provider requests are refused explicitly by the engine.
	out := explain.Answer(r.Context(), explain.Input{
		Run:                run,
		Snapshot:           snap,
		Repo:               repo,
		Findings:           findings,
		Question:           req.Question,
		History:            history,
		ExpectedHead:       req.ExpectedHead,
		ExpectedBase:       req.ExpectedBase,
		ExpectedSnapshotID: req.ExpectedSnapshotID,
		UseProvider:        req.Provider,
		Provider:           nil,
	})
	resp := AskResponse{
		Status:        out.Status,
		RefusalReason: out.RefusalReason,
		Answer:        out.Answer,
		Topics:        out.Topics,
		RunID:         out.RunID,
		SnapshotID:    out.SnapshotID,
		HeadSHA:       out.HeadSHA,
		BaseSHA:       out.BaseSHA,
	}
	for _, c := range out.Citations {
		resp.Citations = append(resp.Citations, AskCitation{
			Kind:       c.Kind,
			Path:       c.Path,
			Side:       c.Side,
			StartLine:  c.StartLine,
			EndLine:    c.EndLine,
			FindingID:  c.FindingID,
			RunID:      c.RunID,
			SnapshotID: c.SnapshotID,
			CheckID:    c.CheckID,
			RecipeID:   c.RecipeID,
			Label:      c.Label,
		})
	}
	writeJSON(w, http.StatusOK, resp)
}
