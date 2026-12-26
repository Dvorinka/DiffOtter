package mcpcore

// ToolInfo is one exported catalog entry for generated docs and tests.
type ToolInfo struct {
	Name        string         `json:"name"`
	Title       string         `json:"title"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	ReadOnly    bool           `json:"readOnlyHint"`
	Destructive bool           `json:"destructiveHint"`
	Idempotent  bool           `json:"idempotentHint"`
}

// PromptInfo describes one MCP workflow prompt.
type PromptInfo struct {
	Name        string   `json:"name"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Arguments   []string `json:"arguments"`
}

// CatalogSummary returns the full tool metadata for the default server (the
// legacy propose tool is optional and excluded unless requested).
func CatalogSummary(allowWriteProposals bool) []ToolInfo {
	cfg := Config{AllowWriteProposals: allowWriteProposals}
	defs := buildTools(cfg)
	out := make([]ToolInfo, 0, len(defs))
	for _, d := range defs {
		out = append(out, ToolInfo{
			Name: d.name, Title: d.title, Description: d.description, InputSchema: d.inputSchema,
			ReadOnly: d.readOnly, Destructive: d.destructive, Idempotent: d.idempotent,
		})
	}
	return out
}

// PromptCatalog returns the workflow prompts exposed by prompts/list.
func PromptCatalog() []PromptInfo {
	return []PromptInfo{
		{Name: "triage_review", Title: "Triage a review", Description: "Find what needs attention in a review, read findings, triage one with an explicit disposition and export the result.", Arguments: []string{"runId"}},
		{Name: "explain_finding", Title: "Explain a finding", Description: "Explain why a finding was raised from stored evidence and cite the exact location.", Arguments: []string{"findingId"}},
		{Name: "local_review_export", Title: "Review a local diff and export", Description: "Review a unified diff, triage one finding and export SARIF or handoff.", Arguments: []string{"repository"}},
	}
}

// ResourceTemplateCatalog returns the resource URI templates exposed by
// resources/templates/list.
func ResourceTemplateCatalog() []string {
	return []string{"diffotter://reviews/{id}/{kind}", "diffotter://docs/{topic}"}
}
