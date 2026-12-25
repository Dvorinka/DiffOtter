// Package outbox implements the opt-in signed outbound webhook outbox.
// When an operator explicitly configures bounded destinations (at most four,
// each with an SSRF-safe HTTPS URL, an event subset and a secret), completed
// runs enqueue durable deliveries whose payloads are deterministic bounded
// JSON built from stored run/snapshot/finding facts. Every delivery is
// signed with HMAC-SHA256 over the exact payload bytes and sent with
// explicit event, delivery and timestamp headers. Retries follow a bounded
// backoff up to five attempts and then dead-letter; definite 4xx refusals
// dead-letter immediately. Unset configuration means zero enqueues and zero
// network calls. Secrets are never logged, echoed or included in errors, and
// this package never touches the publishing gates: it posts nothing to any
// forge.
package outbox

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/Dvorinka/DiffOtter/internal/configstore"
	"github.com/Dvorinka/DiffOtter/internal/review"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

const (
	// MaxPayloadBytes bounds one enqueued payload (256 KiB).
	MaxPayloadBytes = store.MaxOutboxPayloadBytes
	// MaxFindingsPerPayload bounds finding records in one payload.
	MaxFindingsPerPayload = 200
	// MaxEvidencePerFinding bounds evidence records per finding.
	MaxEvidencePerFinding = 8
	// MaxMessageBytes bounds a finding message in a payload.
	MaxMessageBytes = 2000
	// MaxReasonsPerPayload bounds incomplete reasons in one payload.
	MaxReasonsPerPayload = 20
	// MaxUnanchoredPerPayload bounds unanchored records in one payload.
	MaxUnanchoredPerPayload = 100
	// MaxItemsPerDrain bounds one drain pass.
	MaxItemsPerDrain = 20
	// MaxAttempts bounds delivery attempts before dead-letter.
	MaxAttempts = 5
	// RequestTimeout bounds one delivery HTTP request.
	RequestTimeout = 15 * time.Second
	// ClaimStaleAfter is the outbox claim lease; a crashed drainer's claim
	// becomes reclaimable after this delay.
	ClaimStaleAfter = 2 * time.Minute
)

// Delivery headers sent with every signed webhook request.
const (
	HeaderSignature = "X-DiffOtter-Signature"
	HeaderEvent     = "X-DiffOtter-Event"
	HeaderDelivery  = "X-DiffOtter-Delivery"
	HeaderTimestamp = "X-DiffOtter-Timestamp"
)

// LoadDestinations resolves and validates the configured destinations from
// the effective operator configuration (env already merged by
// configstore.ResolveEnv). Malformed configuration is an explicit error;
// empty means the outbox is disabled.
func LoadDestinations(cfg configstore.Config) ([]configstore.OutboxDestination, error) {
	if cfg.OutboxDestinationsErr != "" {
		return nil, fmt.Errorf("DIFFOTTER_OUTBOX_DESTINATIONS: %s", cfg.OutboxDestinationsErr)
	}
	if err := configstore.ValidateOutboxDestinations(cfg.OutboxDestinations); err != nil {
		return nil, err
	}
	return cfg.OutboxDestinations, nil
}

// RetryDelay spaces redeliveries: one minute after the first failure, five
// minutes after the second, fifteen after the third and thirty after the
// fourth; the fifth failure dead-letters.
func RetryDelay(attempt int) time.Duration {
	switch attempt {
	case 1:
		return time.Minute
	case 2:
		return 5 * time.Minute
	case 3:
		return 15 * time.Minute
	default:
		return 30 * time.Minute
	}
}

// Sign computes the HMAC-SHA256 signature header value over the exact
// payload bytes.
func Sign(secret string, payload []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(payload)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// VerifySignature reports whether the header value matches the payload under
// the secret, comparing in constant time.
func VerifySignature(secret string, payload []byte, header string) bool {
	expected := Sign(secret, payload)
	return hmac.Equal([]byte(expected), []byte(strings.TrimSpace(header)))
}

// PayloadSHA256 returns the hex digest pinned on the enqueued item.
func PayloadSHA256(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

// Facts carries the stored run/snapshot/finding facts a payload is built
// from. Every field is bounded deterministic data derived from the completed
// run; no secrets, tokens or raw source ever enter a payload.
type Facts struct {
	RunID             string
	SnapshotID        string
	Repository        string
	BaseSHA           string
	HeadSHA           string
	State             string
	Verdict           string
	PolicyRevision    string
	FilesSeen         int
	FilesAnalyzed     int
	FilesSkipped      int
	IncompleteReasons []string
	Findings          []review.Finding
	SuppressedCount   int
	Unanchored        []review.UnanchoredFinding
	SARIFTools        []string
	SARIFDigest       string
	MergeRiskLevel    int
	MergeRiskName     string
	MergeRiskScore    int
}

// payloadEnvelope is the deterministic payload shape. Field order is fixed
// by the struct definitions so identical facts produce identical bytes.
type payloadEnvelope struct {
	SchemaVersion int             `json:"schemaVersion"`
	Event         string          `json:"event"`
	Run           runIdentity     `json:"run"`
	Summary       *summarySection `json:"summary,omitempty"`
	Findings      []findingRecord `json:"findings,omitempty"`
	SARIF         *sarifSection   `json:"sarif,omitempty"`
	Handoff       *handoffSection `json:"handoff,omitempty"`
}

type runIdentity struct {
	RunID          string `json:"runId"`
	SnapshotID     string `json:"snapshotId"`
	Repository     string `json:"repository"`
	BaseSHA        string `json:"baseSha"`
	HeadSHA        string `json:"headSha"`
	State          string `json:"state"`
	Verdict        string `json:"verdict"`
	PolicyRevision string `json:"policyRevision"`
}

type summarySection struct {
	FilesSeen         int      `json:"filesSeen"`
	FilesAnalyzed     int      `json:"filesAnalyzed"`
	FilesSkipped      int      `json:"filesSkipped"`
	SeverityError     int      `json:"severityError"`
	SeverityWarning   int      `json:"severityWarning"`
	SeverityInfo      int      `json:"severityInfo"`
	SuppressedCount   int      `json:"suppressedCount"`
	UnanchoredCount   int      `json:"unanchoredCount"`
	IncompleteReasons []string `json:"incompleteReasons,omitempty"`
	MergeRiskLevel    int      `json:"mergeRiskLevel,omitempty"`
	MergeRiskName     string   `json:"mergeRiskName,omitempty"`
	MergeRiskScore    int      `json:"mergeRiskScore,omitempty"`
}

type findingRecord struct {
	ID       string           `json:"id"`
	Severity string           `json:"severity"`
	Category string           `json:"category"`
	Message  string           `json:"message"`
	Evidence []evidenceRecord `json:"evidence,omitempty"`
}

type evidenceRecord struct {
	Path      string `json:"path"`
	Side      string `json:"side"`
	StartLine int    `json:"startLine"`
	EndLine   int    `json:"endLine"`
}

type sarifSection struct {
	Tools           []string           `json:"tools,omitempty"`
	InputSHA256     string             `json:"inputSha256,omitempty"`
	FindingCount    int                `json:"findingCount"`
	Unanchored      []unanchoredRecord `json:"unanchored,omitempty"`
	UnanchoredCount int                `json:"unanchoredCount"`
}

type unanchoredRecord struct {
	Tool      string `json:"tool"`
	RuleID    string `json:"ruleId,omitempty"`
	Severity  string `json:"severity"`
	Message   string `json:"message"`
	Path      string `json:"path,omitempty"`
	StartLine int    `json:"startLine,omitempty"`
	EndLine   int    `json:"endLine,omitempty"`
	Reason    string `json:"reason"`
}

type handoffSection struct {
	Note     string          `json:"note"`
	Findings []findingRecord `json:"findings,omitempty"`
}

// BuildPayload builds the deterministic bounded payload for one event from
// the stored facts. An over-limit payload is an explicit error, never a
// silent truncation.
func BuildPayload(event string, f Facts) ([]byte, error) {
	switch event {
	case configstore.OutboxEventReviewSummary, configstore.OutboxEventFindings,
		configstore.OutboxEventSARIF, configstore.OutboxEventHandoff:
	default:
		return nil, fmt.Errorf("unsupported outbox event %q", event)
	}
	env := payloadEnvelope{
		SchemaVersion: 1,
		Event:         event,
		Run: runIdentity{
			RunID:          f.RunID,
			SnapshotID:     f.SnapshotID,
			Repository:     f.Repository,
			BaseSHA:        f.BaseSHA,
			HeadSHA:        f.HeadSHA,
			State:          f.State,
			Verdict:        f.Verdict,
			PolicyRevision: f.PolicyRevision,
		},
	}
	severityCounts := map[string]int{}
	for _, finding := range f.Findings {
		severityCounts[string(finding.Severity)]++
	}
	switch event {
	case configstore.OutboxEventReviewSummary:
		reasons := append([]string(nil), f.IncompleteReasons...)
		if len(reasons) > MaxReasonsPerPayload {
			reasons = reasons[:MaxReasonsPerPayload]
		}
		env.Summary = &summarySection{
			FilesSeen:         f.FilesSeen,
			FilesAnalyzed:     f.FilesAnalyzed,
			FilesSkipped:      f.FilesSkipped,
			SeverityError:     severityCounts[string(review.SeverityError)],
			SeverityWarning:   severityCounts[string(review.SeverityWarning)],
			SeverityInfo:      severityCounts[string(review.SeverityInfo)],
			SuppressedCount:   f.SuppressedCount,
			UnanchoredCount:   len(f.Unanchored),
			IncompleteReasons: reasons,
			MergeRiskLevel:    f.MergeRiskLevel,
			MergeRiskName:     f.MergeRiskName,
			MergeRiskScore:    f.MergeRiskScore,
		}
	case configstore.OutboxEventFindings:
		env.Findings = buildFindingRecords(f.Findings)
	case configstore.OutboxEventSARIF:
		tools := append([]string(nil), f.SARIFTools...)
		sort.Strings(tools)
		unanchored := f.Unanchored
		if len(unanchored) > MaxUnanchoredPerPayload {
			unanchored = unanchored[:MaxUnanchoredPerPayload]
		}
		records := make([]unanchoredRecord, 0, len(unanchored))
		for _, u := range unanchored {
			records = append(records, unanchoredRecord{
				Tool: u.Tool, RuleID: u.RuleID, Severity: string(u.Severity),
				Message: truncateText(u.Message, MaxMessageBytes), Path: u.Path,
				StartLine: u.StartLine, EndLine: u.EndLine, Reason: u.Reason,
			})
		}
		sarifFindings := 0
		for _, finding := range f.Findings {
			if strings.HasPrefix(finding.Category, "sarif:") {
				sarifFindings++
			}
		}
		env.SARIF = &sarifSection{
			Tools: tools, InputSHA256: f.SARIFDigest, FindingCount: sarifFindings,
			Unanchored: records, UnanchoredCount: len(f.Unanchored),
		}
	case configstore.OutboxEventHandoff:
		env.Handoff = &handoffSection{
			Note:     "human review required; DiffOtter never applies, commits or pushes",
			Findings: buildFindingRecords(f.Findings),
		}
	}
	out, err := json.Marshal(env)
	if err != nil {
		return nil, fmt.Errorf("marshal outbox payload: %w", err)
	}
	if len(out) > MaxPayloadBytes {
		return nil, fmt.Errorf("outbox payload is %d bytes (limit %d); narrow the event data", len(out), MaxPayloadBytes)
	}
	return out, nil
}

func buildFindingRecords(findings []review.Finding) []findingRecord {
	bounded := findings
	if len(bounded) > MaxFindingsPerPayload {
		bounded = bounded[:MaxFindingsPerPayload]
	}
	records := make([]findingRecord, 0, len(bounded))
	for _, finding := range bounded {
		evidence := finding.Evidence
		if len(evidence) > MaxEvidencePerFinding {
			evidence = evidence[:MaxEvidencePerFinding]
		}
		records = append(records, findingRecord{
			ID:       finding.ID,
			Severity: string(finding.Severity),
			Category: finding.Category,
			Message:  truncateText(finding.Message, MaxMessageBytes),
			Evidence: func() []evidenceRecord {
				out := make([]evidenceRecord, 0, len(evidence))
				for _, ev := range evidence {
					out = append(out, evidenceRecord{
						Path: ev.Path, Side: string(ev.Side),
						StartLine: ev.StartLine, EndLine: ev.EndLine,
					})
				}
				return out
			}(),
		})
	}
	return records
}

// EnqueueRunEvents enqueues one durable item per destination subscribed to
// each event for the completed run. Enqueue is idempotent on the
// run+destination+event dedupe key, so a retried worker pass never
// duplicates a delivery. It returns the number of newly enqueued items and
// the first error encountered (remaining destinations are still attempted).
func EnqueueRunEvents(ctx context.Context, st store.OutboxStore, dests []configstore.OutboxDestination, f Facts) (int, error) {
	if len(dests) == 0 {
		return 0, nil
	}
	if err := configstore.ValidateOutboxDestinations(dests); err != nil {
		return 0, err
	}
	payloads := map[string][]byte{}
	enqueued := 0
	var firstErr error
	for _, dest := range dests {
		for _, event := range dest.Events {
			payload, ok := payloads[event]
			if !ok {
				built, err := BuildPayload(event, f)
				if err != nil {
					if firstErr == nil {
						firstErr = err
					}
					payloads[event] = nil
					continue
				}
				payload = built
				payloads[event] = built
			}
			if payload == nil {
				continue
			}
			id := store.NewID("ob")
			item := &store.OutboxItem{
				ID:             id,
				DestinationID:  dest.ID,
				DestinationURL: dest.URL,
				EventType:      event,
				Payload:        payload,
				PayloadSHA256:  PayloadSHA256(payload),
				DedupeKey:      store.OutboxDedupeKey(f.RunID, dest.ID, event),
				State:          store.OutboxStatePending,
				CreatedAt:      time.Now().UTC(),
			}
			stored, err := st.EnqueueOutbox(ctx, item)
			if err != nil {
				if firstErr == nil {
					firstErr = fmt.Errorf("enqueue %s for destination %s: %w", event, dest.ID, err)
				}
				continue
			}
			if stored.ID == id {
				enqueued++
			}
		}
	}
	return enqueued, firstErr
}

// DrainOptions bounds one drain pass.
type DrainOptions struct {
	// Limit bounds claimed items per pass (default MaxItemsPerDrain).
	Limit int
	// Client optionally overrides the HTTP client (loopback tests). The
	// default refuses redirects and bounds the request timeout.
	Client *http.Client
}

// DrainResult summarizes one drain pass.
type DrainResult struct {
	Claimed   int `json:"claimed"`
	Delivered int `json:"delivered"`
	Retried   int `json:"retried"`
	Dead      int `json:"dead"`
	Failed    int `json:"failed"`
}

// Drain claims due outbox items and delivers each to its configured
// destination with the HMAC signature over the exact stored payload bytes.
// 2xx delivers; 4xx is a definite refusal and dead-letters immediately;
// 5xx, redirects, timeouts and connection failures retry with bounded
// backoff up to MaxAttempts and then dead-letter. Items whose destination is
// no longer configured or whose URL fails the SSRF policy dead-letter with
// an explicit reason. Errors never echo secrets or response bodies.
func Drain(ctx context.Context, st store.OutboxStore, dests []configstore.OutboxDestination, opts DrainOptions) (DrainResult, error) {
	var result DrainResult
	if err := configstore.ValidateOutboxDestinations(dests); err != nil {
		return result, err
	}
	if len(dests) == 0 {
		return result, errors.New("no outbox destinations configured")
	}
	limit := opts.Limit
	if limit <= 0 || limit > MaxItemsPerDrain {
		limit = MaxItemsPerDrain
	}
	client := opts.Client
	if client == nil {
		client = &http.Client{
			Timeout: RequestTimeout,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	byID := make(map[string]configstore.OutboxDestination, len(dests))
	for _, d := range dests {
		byID[d.ID] = d
	}
	claimed, err := st.ClaimOutbox(ctx, limit, MaxAttempts, ClaimStaleAfter)
	if err != nil {
		return result, fmt.Errorf("claim outbox items: %w", err)
	}
	result.Claimed = len(claimed)
	for _, item := range claimed {
		dest, ok := byID[item.DestinationID]
		if !ok {
			result.Dead++
			if err := st.FinishOutboxFailed(ctx, item.ID, item.Attempts, "destination no longer configured", item.Attempts, 0); err != nil && !errors.Is(err, store.ErrClaimLost) {
				return result, fmt.Errorf("dead-letter outbox item %s: %w", item.ID, err)
			}
			continue
		}
		if err := configstore.ValidateEndpointURL("outbox destination url", item.DestinationURL, false); err != nil {
			result.Dead++
			if err := st.FinishOutboxFailed(ctx, item.ID, item.Attempts, "destination URL refused by egress policy", item.Attempts, 0); err != nil && !errors.Is(err, store.ErrClaimLost) {
				return result, fmt.Errorf("dead-letter outbox item %s: %w", item.ID, err)
			}
			continue
		}
		if PayloadSHA256(item.Payload) != item.PayloadSHA256 {
			result.Dead++
			if err := st.FinishOutboxFailed(ctx, item.ID, item.Attempts, "payload digest mismatch", item.Attempts, 0); err != nil && !errors.Is(err, store.ErrClaimLost) {
				return result, fmt.Errorf("dead-letter outbox item %s: %w", item.ID, err)
			}
			continue
		}
		delivered, definite, cause := deliver(ctx, client, dest, item)
		switch {
		case delivered:
			if err := st.FinishOutboxDelivered(ctx, item.ID, item.Attempts); err != nil {
				if errors.Is(err, store.ErrClaimLost) {
					result.Failed++
					continue
				}
				return result, fmt.Errorf("finish outbox item %s: %w", item.ID, err)
			}
			result.Delivered++
		case definite:
			if err := st.FinishOutboxFailed(ctx, item.ID, item.Attempts, cause, item.Attempts, 0); err != nil {
				if errors.Is(err, store.ErrClaimLost) {
					result.Failed++
					continue
				}
				return result, fmt.Errorf("dead-letter outbox item %s: %w", item.ID, err)
			}
			result.Dead++
		default:
			if err := st.FinishOutboxFailed(ctx, item.ID, item.Attempts, cause, MaxAttempts, RetryDelay(item.Attempts)); err != nil {
				if errors.Is(err, store.ErrClaimLost) {
					result.Failed++
					continue
				}
				return result, fmt.Errorf("retry outbox item %s: %w", item.ID, err)
			}
			if item.Attempts >= MaxAttempts {
				result.Dead++
			} else {
				result.Retried++
			}
		}
	}
	return result, nil
}

// deliver performs one signed POST. It returns delivered=true on 2xx,
// definite=true for 4xx refusals, and otherwise a redacted categorical cause
// for retry. The request body is the exact stored payload bytes; the
// signature covers those bytes.
func deliver(ctx context.Context, client *http.Client, dest configstore.OutboxDestination, item *store.OutboxItem) (delivered, definite bool, cause string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, item.DestinationURL, bytes.NewReader(item.Payload))
	if err != nil {
		return false, true, "delivery request could not be built"
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(HeaderSignature, Sign(dest.Secret, item.Payload))
	req.Header.Set(HeaderEvent, item.EventType)
	req.Header.Set(HeaderDelivery, string(item.ID))
	req.Header.Set(HeaderTimestamp, fmt.Sprintf("%d", time.Now().UTC().Unix()))
	resp, err := client.Do(req)
	if err != nil {
		return false, false, "delivery failed: " + redactTransportError(err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return true, false, ""
	case resp.StatusCode >= 400 && resp.StatusCode < 500:
		return false, true, fmt.Sprintf("destination refused with status %d (definite)", resp.StatusCode)
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		return false, false, fmt.Sprintf("destination returned redirect status %d (redirects are refused)", resp.StatusCode)
	default:
		return false, false, fmt.Sprintf("destination returned status %d", resp.StatusCode)
	}
}

// redactTransportError reduces a transport failure to a stable category
// without echoing URLs, headers, secrets or addresses.
func redactTransportError(err error) string {
	var netErr interface{ Timeout() bool }
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "timeout"
	}
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	return "connection failed"
}

func truncateText(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	if maxBytes <= 3 {
		return s[:maxBytes]
	}
	cut := s[:maxBytes-3]
	for len(cut) > 0 && !utf8ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut + "..."
}

func utf8ValidString(s string) bool {
	return strings.ToValidUTF8(s, "") == s
}
