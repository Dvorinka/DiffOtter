package cli

import (
	"bytes"
	"encoding/json"
	"net/url"

	"github.com/Dvorinka/DiffOtter/internal/review"
)

// SARIF 2.1.0 output for CI code-scanning uploads. One run per review result;
// findings keep their validated anchors, and a non-completed result is marked
// unsuccessful with the reasons as tool notifications.
const sarifSchemaURL = "https://json.schemastore.org/sarif-2.1.0.json"

type sarifLog struct {
	Version string     `json:"version"`
	Schema  string     `json:"$schema"`
	Runs    []sarifRun `json:"runs"`
}

type sarifRun struct {
	Tool        sarifTool         `json:"tool"`
	Invocations []sarifInvocation `json:"invocations"`
	Results     []sarifResult     `json:"results"`
}

type sarifTool struct {
	Driver sarifDriver `json:"driver"`
}

type sarifDriver struct {
	Name           string      `json:"name"`
	Version        string      `json:"version,omitempty"`
	InformationURI string      `json:"informationUri,omitempty"`
	Rules          []sarifRule `json:"rules"`
}

type sarifRule struct {
	ID                   string        `json:"id"`
	ShortDescription     sarifText     `json:"shortDescription"`
	DefaultConfiguration sarifRuleConf `json:"defaultConfiguration"`
}

type sarifRuleConf struct {
	Level string `json:"level"`
}

type sarifInvocation struct {
	ExecutionSuccessful        bool                `json:"executionSuccessful"`
	ToolExecutionNotifications []sarifNotification `json:"toolExecutionNotifications,omitempty"`
}

type sarifNotification struct {
	Level   string    `json:"level"`
	Message sarifText `json:"message"`
}

type sarifResult struct {
	RuleID              string             `json:"ruleId"`
	Level               string             `json:"level"`
	Message             sarifText          `json:"message"`
	Locations           []sarifLocation    `json:"locations"`
	PartialFingerprints map[string]string  `json:"partialFingerprints,omitempty"`
	Suppressions        []sarifSuppression `json:"suppressions,omitempty"`
}

type sarifSuppression struct {
	Kind          string `json:"kind"`
	Justification string `json:"justification,omitempty"`
}

type sarifLocation struct {
	PhysicalLocation sarifPhysicalLocation `json:"physicalLocation"`
}

type sarifPhysicalLocation struct {
	ArtifactLocation sarifArtifactLocation `json:"artifactLocation"`
	Region           sarifRegion           `json:"region"`
	Properties       map[string]string     `json:"properties,omitempty"`
}

type sarifArtifactLocation struct {
	URI string `json:"uri"`
}

type sarifRegion struct {
	StartLine int `json:"startLine"`
	EndLine   int `json:"endLine"`
}

type sarifText struct {
	Text string `json:"text"`
}

func sarifLevel(severity review.Severity) string {
	switch severity {
	case review.SeverityError:
		return "error"
	case review.SeverityWarning:
		return "warning"
	default:
		return "note"
	}
}

func sarifURI(path string) string {
	escaped := url.URL{Path: path}
	return escaped.String()
}

// renderSARIF builds the SARIF log for one result. Rules are emitted once per
// category in first-finding order so every result ruleId resolves.
func renderSARIF(r review.Result) ([]byte, error) {
	results := make([]sarifResult, 0, len(r.Findings)+len(r.Suppressed))
	categories := make([]string, 0, len(r.Findings))
	worst := make(map[string]review.Severity, len(r.Findings))
	buildResult := func(finding review.Finding) sarifResult {
		current, seen := worst[finding.Category]
		if !seen {
			categories = append(categories, finding.Category)
			worst[finding.Category] = finding.Severity
		} else if severityOrder(string(finding.Severity)) > severityOrder(string(current)) {
			worst[finding.Category] = finding.Severity
		}
		locations := make([]sarifLocation, 0, len(finding.Evidence))
		for _, anchor := range finding.Evidence {
			locations = append(locations, sarifLocation{
				PhysicalLocation: sarifPhysicalLocation{
					ArtifactLocation: sarifArtifactLocation{URI: sarifURI(anchor.Path)},
					Region:           sarifRegion{StartLine: anchor.StartLine, EndLine: anchor.EndLine},
					Properties:       map[string]string{"diffotterSide": string(anchor.Side)},
				},
			})
		}
		return sarifResult{
			RuleID:              finding.Category,
			Level:               sarifLevel(finding.Severity),
			Message:             sarifText{Text: finding.Message},
			Locations:           locations,
			PartialFingerprints: map[string]string{"diffotterFinding/v1": finding.ID},
		}
	}
	for _, finding := range r.Findings {
		results = append(results, buildResult(finding))
	}
	for _, suppressed := range r.Suppressed {
		result := buildResult(suppressed.Finding)
		result.Suppressions = []sarifSuppression{{
			Kind:          "external",
			Justification: suppressed.Reason,
		}}
		results = append(results, result)
	}

	rules := make([]sarifRule, 0, len(categories))
	for _, category := range categories {
		rules = append(rules, sarifRule{
			ID:                   category,
			ShortDescription:     sarifText{Text: category},
			DefaultConfiguration: sarifRuleConf{Level: sarifLevel(worst[category])},
		})
	}

	invocation := sarifInvocation{ExecutionSuccessful: r.State == review.StateCompleted}
	for _, reason := range r.IncompleteReasons {
		invocation.ToolExecutionNotifications = append(invocation.ToolExecutionNotifications, sarifNotification{
			Level:   "error",
			Message: sarifText{Text: reason},
		})
	}

	log := sarifLog{
		Version: "2.1.0",
		Schema:  sarifSchemaURL,
		Runs: []sarifRun{{
			Tool: sarifTool{Driver: sarifDriver{
				Name:           "DiffOtter",
				Version:        Version,
				InformationURI: "https://github.com/Dvorinka/DiffOtter",
				Rules:          rules,
			}},
			Invocations: []sarifInvocation{invocation},
			Results:     results,
		}},
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(log); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
