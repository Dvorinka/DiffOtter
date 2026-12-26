package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/api"
	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/forge"
	"github.com/Dvorinka/DiffOtter/internal/review"
)

type prReviewOptions struct {
	Target    string
	APIURL    string
	Workspace string
	Format    string
	FailOn    string
	Rerun     bool
	Quiet     bool
}

type parsedPRTarget struct {
	Owner  string
	Repo   string
	Number int
}

// parsePRTarget accepts https://github.com/<owner>/<repo>/pull/<n>,
// github.com/<owner>/<repo>/pull/<n>, or <owner>/<repo>#<n>.
func parsePRTarget(raw string) (parsedPRTarget, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return parsedPRTarget{}, fmt.Errorf("pull request target is required")
	}
	if strings.Contains(s, "#") && !strings.Contains(s, "://") {
		repoPart, numPart, ok := strings.Cut(s, "#")
		if !ok {
			return parsedPRTarget{}, fmt.Errorf("invalid PR target %q (want owner/repo#number or GitHub PR URL)", raw)
		}
		owner, repo, ok := strings.Cut(repoPart, "/")
		if !ok || strings.TrimSpace(owner) == "" || strings.TrimSpace(repo) == "" || strings.Contains(repo, "/") {
			return parsedPRTarget{}, fmt.Errorf("invalid PR target %q (want owner/repo#number)", raw)
		}
		n, err := strconv.Atoi(strings.TrimSpace(numPart))
		if err != nil || n <= 0 {
			return parsedPRTarget{}, fmt.Errorf("invalid PR number in %q", raw)
		}
		return parsedPRTarget{Owner: strings.TrimSpace(owner), Repo: strings.TrimSpace(repo), Number: n}, nil
	}
	candidate := s
	if !strings.Contains(candidate, "://") {
		candidate = "https://" + candidate
	}
	u, err := url.Parse(candidate)
	if err != nil || u.Host == "" {
		return parsedPRTarget{}, fmt.Errorf("invalid PR URL %q", raw)
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 4 || parts[2] != "pull" {
		return parsedPRTarget{}, fmt.Errorf("invalid PR URL %q (want .../owner/repo/pull/number)", raw)
	}
	n, err := strconv.Atoi(parts[3])
	if err != nil || n <= 0 {
		return parsedPRTarget{}, fmt.Errorf("invalid PR number in %q", raw)
	}
	if strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
		return parsedPRTarget{}, fmt.Errorf("invalid owner/repo in %q", raw)
	}
	return parsedPRTarget{Owner: parts[0], Repo: parts[1], Number: n}, nil
}

func runReviewPR(opts prReviewOptions, stdout, stderr io.Writer) int {
	target, err := parsePRTarget(opts.Target)
	if err != nil {
		printf(stderr, "diffotter: %v\n", err)
		return 2
	}
	opCfg, err := configstore.LoadEffective("")
	if err != nil {
		printf(stderr, "diffotter: %v\n", err)
		return 2
	}
	apiURL := strings.TrimSpace(opts.APIURL)
	if apiURL == "" {
		apiURL = strings.TrimSpace(opCfg.APIBaseURL)
	}
	if apiURL == "" {
		write(stderr, "diffotter: --api-url (or DIFFOTTER_API_URL / apiBaseUrl in config) is required with --pr")
		return 2
	}
	parsedAPI, err := url.Parse(apiURL)
	if err != nil || parsedAPI.Scheme == "" || parsedAPI.Host == "" {
		printf(stderr, "diffotter: invalid --api-url %q\n", apiURL)
		return 2
	}
	base := strings.TrimRight(apiURL, "/")
	token := strings.TrimSpace(opCfg.APIToken)
	client := forge.NoRedirectHTTPClient(nil, 30*time.Second)

	wsQuery := ""
	if ws := strings.TrimSpace(opts.Workspace); ws != "" {
		wsQuery = "?workspace=" + url.QueryEscape(ws)
	}
	doReq := func(method, path string) ([]byte, int, error) {
		req, reqErr := http.NewRequest(method, base+path, nil)
		if reqErr != nil {
			return nil, 0, reqErr
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, doErr := client.Do(req)
		if doErr != nil {
			return nil, 0, doErr
		}
		defer func() { _ = resp.Body.Close() }()
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		if readErr != nil {
			return nil, resp.StatusCode, readErr
		}
		return body, resp.StatusCode, nil
	}

	pullPath := fmt.Sprintf("/v1/repos/%s/%s/pulls/%d%s", url.PathEscape(target.Owner), url.PathEscape(target.Repo), target.Number, wsQuery)
	body, status, err := doReq(http.MethodGet, pullPath)
	if err != nil {
		printf(stderr, "diffotter: fetch pull request: %v\n", err)
		return 3
	}
	if status != http.StatusOK {
		printf(stderr, "diffotter: API returned HTTP %d for %s/%s#%d\n", status, target.Owner, target.Repo, target.Number)
		return 3
	}
	var rev api.PullRequestRevision
	if err := json.Unmarshal(body, &rev); err != nil {
		printf(stderr, "diffotter: decode pull request revision: %v\n", err)
		return 3
	}

	runID := ""
	if opts.Rerun {
		runPath := fmt.Sprintf("/v1/snapshots/%s/runs%s", url.PathEscape(rev.SnapshotID), wsQuery)
		runBody, runStatus, runErr := doReq(http.MethodPost, runPath)
		if runErr != nil || (runStatus != http.StatusCreated && runStatus != http.StatusOK) {
			printf(stderr, "diffotter: rerun failed (HTTP %d): %v\n", runStatus, runErr)
			return 3
		}
		var created api.Run
		if err := json.Unmarshal(runBody, &created); err != nil {
			printf(stderr, "diffotter: decode created run: %v\n", err)
			return 3
		}
		runID = created.ID
	} else if rev.LatestRun != nil {
		runID = rev.LatestRun.ID
	}
	if runID == "" {
		write(stderr, "diffotter: no run exists for this pull request snapshot (pass --rerun to create one)")
		return 3
	}

	exportURL := func(fmtName string) string {
		qs := url.Values{"format": {fmtName}}
		if ws := strings.TrimSpace(opts.Workspace); ws != "" {
			qs.Set("workspace", ws)
		}
		return fmt.Sprintf("/v1/runs/%s/export?%s", url.PathEscape(runID), qs.Encode())
	}

	// Fetch JSON result to evaluate state and --fail-on exit code accurately.
	jsonBody, jsonStatus, err := doReq(http.MethodGet, exportURL("json"))
	if err != nil || jsonStatus != http.StatusOK {
		printf(stderr, "diffotter: export run %s failed (HTTP %d): %v\n", runID, jsonStatus, err)
		return 3
	}
	var result review.Result
	if err := json.Unmarshal(jsonBody, &result); err != nil {
		printf(stderr, "diffotter: decode review result: %v\n", err)
		return 3
	}
	if !opts.Quiet {
		printf(stderr, "diffotter: PR %s/%s#%d snapshot=%s run=%s (via API; no local egress)\n",
			target.Owner, target.Repo, target.Number, rev.SnapshotID, runID)
	}

	var writeErr error
	switch opts.Format {
	case "text", "json", "markdown", "sarif":
		writeErr = writeReviewOutput(stdout, opts.Format, result)
	case "prompt":
		promptBody, promptStatus, promptErr := doReq(http.MethodGet, exportURL("prompt"))
		if promptErr != nil || promptStatus != http.StatusOK {
			printf(stderr, "diffotter: export prompt failed (HTTP %d): %v\n", promptStatus, promptErr)
			return 3
		}
		_, writeErr = stdout.Write(promptBody)
	}
	if writeErr != nil {
		printf(stderr, "diffotter: write review: %v\n", writeErr)
		return 3
	}
	return reviewExitCode(result, opts.FailOn)
}
