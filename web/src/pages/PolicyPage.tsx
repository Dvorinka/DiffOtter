import React, { useEffect, useState } from "react";
import { Search } from "lucide-react";
import {
  api,
  ApiProblemError,
  type AnalyzerInfo,
  type LearnedRule,
  type PolicyExplainResponse,
  type PolicySuggestionsResponse,
  type PolicyValidateResponse,
} from "@/api/client";
import { PageHead, PanelHead, Segmented } from "@/components/Page";
import { Button } from "@/components/ui/button";
import { Alert, Input, Textarea } from "@/components/ui/primitives";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { SeverityBadge } from "@/components/StatusBadges";
import { plural } from "@/lib/verdict";

interface PolicyPageProps {
  workspace: string;
  onNotify: (msg: string, kind?: "ok" | "error") => void;
  canOperate?: boolean;
}

const DEFAULT_POLICY_SAMPLE = JSON.stringify(
  {
    schemaVersion: 1,
    profile: "chill",
    failOn: "warning",
    suppressions: [
      {
        category: "secret",
        path: "docs/fixtures/*.md",
        reason: "synthetic documentation fixture",
      },
      {
        category: "debug-leftover",
        path: "scripts/*.ts",
        reason: "local diagnostic script",
      },
    ],
  },
  null,
  2,
);

const DEFAULT_ORG_LAYER = JSON.stringify(
  {
    schemaVersion: 1,
    profile: "quiet",
    failOn: "error",
    suppressions: [
      { category: "secret", path: "docs/fixtures/*.md", reason: "org fixture baseline" },
      { category: "database", path: "internal/store/migrations/*.sql", reason: "reviewed via DBA gate" },
    ],
  },
  null,
  2,
);

function threshold(failOn: string | undefined): string {
  if (failOn === "error") return "Only errors make a run need attention.";
  if (failOn === "warning") return "Warnings and errors make a run need attention.";
  if (failOn === "info") return "Any finding makes a run need attention.";
  if (failOn === "none") return "Findings never make a run need attention.";
  return `Threshold: ${failOn ?? "not set"}.`;
}

export function PolicyPage({ workspace, onNotify, canOperate = true }: PolicyPageProps): React.ReactElement {
  const [analyzers, setAnalyzers] = useState<AnalyzerInfo[]>([]);
  const [scopeFilter, setScopeFilter] = useState<string>("all");
  const [analyzerQuery, setAnalyzerQuery] = useState<string>("");
  const [policyText, setPolicyText] = useState(DEFAULT_POLICY_SAMPLE);
  const [testCategory, setTestCategory] = useState("secret");
  const [testPath, setTestPath] = useState("docs/fixtures/sample-token.md");
  const [validation, setValidation] = useState<PolicyValidateResponse | null>(null);
  const [validating, setValidating] = useState(false);

  const [orgPolicyText, setOrgPolicyText] = useState(DEFAULT_ORG_LAYER);
  const [explanation, setExplanation] = useState<PolicyExplainResponse | null>(null);
  const [explaining, setExplaining] = useState(false);

  const [rules, setRules] = useState<LearnedRule[]>([]);
  const [updatingRule, setUpdatingRule] = useState<string | null>(null);

  const [suggestions, setSuggestions] = useState<PolicySuggestionsResponse | null>(null);
  const [suggestionsError, setSuggestionsError] = useState<string>("");
  const [suggestionsLoading, setSuggestionsLoading] = useState(true);
  const [applyConfirmed, setApplyConfirmed] = useState(false);
  const [applying, setApplying] = useState(false);

  useEffect(() => {
    void api.listAnalyzers().then((res) => setAnalyzers(res.analyzers)).catch(() => setAnalyzers([]));
  }, []);

  async function loadRules() {
    try {
      const res = await api.listLearnedRules(workspace);
      setRules(res.rules);
    } catch {
      setRules([]);
    }
  }

  useEffect(() => {
    void loadRules();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [workspace]);

  async function runValidation() {
    setValidating(true);
    try {
      const res = await api.validatePolicy({
        policyJson: policyText,
        testCategory,
        testPath,
      });
      setValidation(res);
    } finally {
      setValidating(false);
    }
  }

  async function runExplain() {
    setExplaining(true);
    try {
      const res = await api.explainPolicy([
        { scope: "operator", source: "org-baseline.json", policyJson: orgPolicyText },
        { scope: "repository", source: ".diffotter.json", policyJson: policyText },
      ]);
      setExplanation(res);
    } finally {
      setExplaining(false);
    }
  }

  async function setRuleStatus(ruleId: string, status: "approved" | "revoked") {
    if (!canOperate) return;
    setUpdatingRule(ruleId);
    try {
      const updated = await api.updateLearnedRule(ruleId, { status, reviewedBy: "lead-reviewer" }, workspace);
      setRules((prev) => prev.map((r) => (r.id === updated.id ? updated : r)));
      onNotify(updated.status === "approved" ? "Rule approved" : "Rule revoked", "ok");
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to update learned rule", "error");
    } finally {
      setUpdatingRule(null);
    }
  }

  async function loadSuggestions() {
    setSuggestionsLoading(true);
    setSuggestionsError("");
    try {
      const res = await api.getPolicySuggestions();
      setSuggestions(res);
    } catch (err) {
      setSuggestions(null);
      setSuggestionsError(
        err instanceof ApiProblemError
          ? err.detail
          : err instanceof Error
            ? err.message
            : "Suggestion preview is unavailable.",
      );
    } finally {
      setSuggestionsLoading(false);
    }
  }

  async function runApplySuggestions() {
    if (!canOperate || !applyConfirmed) return;
    setApplying(true);
    try {
      const res = await api.applyPolicySuggestions(true);
      onNotify(`Applied .diffotter.json (${res.policyRevision ?? "written"})`, "ok");
      setApplyConfirmed(false);
      await loadSuggestions();
    } catch (err) {
      onNotify(err instanceof Error ? err.message : "Failed to apply suggestions", "error");
    } finally {
      setApplying(false);
    }
  }

  useEffect(() => {
    void runValidation();
    void runExplain();
    void loadSuggestions();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const scopes = Array.from(new Set(analyzers.map((a) => a.scope || "line")));
  const q = analyzerQuery.trim().toLowerCase();
  const visibleAnalyzers = analyzers.filter((a) => {
    if (scopeFilter !== "all" && (a.scope || "line") !== scopeFilter) return false;
    if (q && !`${a.title} ${a.description} ${a.id} ${a.category}`.toLowerCase().includes(q)) return false;
    return true;
  });

  const waiting = rules.filter((r) => r.status === "proposed").length;

  return (
    <div className="flex flex-col gap-6" data-testid="policy-page">
      <PageHead title="Policy">
        What DiffOtter checks, what it may stay quiet about, and who said so.{" "}
        {waiting > 0 ? (
          <strong className="font-semibold text-ink">{plural(waiting, "suggested rule")} waiting for you.</strong>
        ) : null}
      </PageHead>

      <div className="grid grid-cols-1 items-start gap-4 xl:grid-cols-[minmax(0,7fr)_minmax(0,5fr)]">
        <section className="panel overflow-hidden">
          <Tabs defaultValue="validate">
            <div className="border-b border-line p-3">
              <TabsList className="max-sm:grid max-sm:grid-cols-4">
                <TabsTrigger value="validate">Check<span className="max-sm:hidden">a policy</span></TabsTrigger>
                <TabsTrigger value="hierarchy" data-testid="policy-tab-hierarchy"><span className="max-sm:hidden">Which layer wins</span><span className="sm:hidden">Layers</span></TabsTrigger>
                <TabsTrigger value="suggestions" data-testid="policy-tab-suggestions">
                  Suggest<span className="max-sm:hidden">ions</span>
                </TabsTrigger>
                <TabsTrigger value="learnings" data-testid="policy-tab-learnings">
                  Learned<span className="max-sm:hidden">rules</span> ({rules.length})
                </TabsTrigger>
              </TabsList>
            </div>

            <TabsContent value="validate" className="flex flex-col gap-4 p-4 sm:p-5">
              <label className="flex flex-col gap-1.5 text-[13px] font-medium text-ink">
                <span className="flex items-baseline justify-between gap-3">
                  .diffotter.json
                  <button
                    type="button"
                    className="cursor-pointer font-normal text-ink-subtle underline-offset-2 hover:text-ink hover:underline"
                    onClick={() => setPolicyText(DEFAULT_POLICY_SAMPLE)}
                  >
                    Reset to example
                  </button>
                </span>
                <Textarea
                  data-testid="policy-json-input"
                  aria-label="Policy JSON"
                  value={policyText}
                  onChange={(e) => setPolicyText(e.target.value)}
                  className="min-h-72 font-mono text-[12.5px] font-normal leading-relaxed"
                  spellCheck={false}
                />
              </label>

              <fieldset className="flex flex-col gap-2">
                <legend className="pb-1.5 text-[13px] font-medium text-ink">Would it hide a finding like this?</legend>
                <div className="grid gap-2 sm:grid-cols-[minmax(0,1fr)_minmax(0,2fr)_auto]">
                  <Input
                    aria-label="Category"
                    data-testid="policy-test-category"
                    value={testCategory}
                    onChange={(e) => setTestCategory(e.target.value)}
                    className="font-mono text-[12.5px]"
                  />
                  <Input
                    aria-label="File path"
                    data-testid="policy-test-path"
                    value={testPath}
                    onChange={(e) => setTestPath(e.target.value)}
                    className="font-mono text-[12.5px]"
                  />
                  <Button data-testid="policy-validate-btn" disabled={validating} onClick={() => void runValidation()}>
                    {validating ? "Checking" : "Check policy"}
                  </Button>
                </div>
              </fieldset>

              {validation ? (
                <div className="flex flex-col gap-2" data-testid="policy-validation-result" aria-live="polite">
                  {validation.valid ? (
                    <Alert variant="ok">
                      <p>
                        <span className="font-semibold">This policy is valid.</span> {threshold(validation.failOn)}
                      </p>
                      <p data-testid="policy-profile-line" className="text-[13px] text-ink-muted">
                        Profile: <span className="font-mono">{validation.profile || "none"}</span> (source:{" "}
                        {validation.profileSource || "built-in"}) | minSeverity:{" "}
                        <span className="font-mono">{validation.minSeverity || "info"}</span> (source:{" "}
                        {validation.minSeveritySource || "built-in"}) | failOn source:{" "}
                        {validation.failOnSource || "built-in"}
                      </p>
                      <p className="break-all font-mono text-xs text-ink-subtle">{validation.policyRevision}</p>
                    </Alert>
                  ) : (
                    <Alert variant="danger">
                      <p className="font-semibold">This policy would be rejected</p>
                      {validation.errors.map((err) => (
                        <p key={err} className="break-words font-mono text-xs">{err}</p>
                      ))}
                    </Alert>
                  )}
                  {validation.match ? (
                    <Alert data-testid="policy-match-result">
                      <p>
                        A <span className="font-mono text-[12.5px]">{validation.match.category}</span> finding in{" "}
                        <span className="break-all font-mono text-[12.5px]">{validation.match.path || "any file"}</span>{" "}
                        <span className="font-semibold">{validation.match.matched ? "would be hidden." : "would be shown."}</span>
                      </p>
                      {validation.match.matched ? (
                        <p className="text-[13px] text-ink-muted">Reason on file: {validation.match.reason}</p>
                      ) : null}
                    </Alert>
                  ) : null}
                </div>
              ) : null}
            </TabsContent>

            <TabsContent value="hierarchy" className="flex flex-col gap-5 p-4 sm:p-5">
              <p className="max-w-[68ch] text-sm text-ink-muted">
                The operator sets a baseline. The repository file sits on top and wins where both speak.
              </p>
              <ol className="flex flex-col">
                <li className="rounded-t-[10px] border border-line-strong bg-surface px-4 py-3 text-sm">
                  <span className="font-semibold text-ink">Repository</span>{" "}
                  <span className="font-mono text-[12.5px] text-ink-muted">.diffotter.json</span>
                  <span className="block text-[13px] text-ink-subtle">On top. Its threshold is the one that counts.</span>
                </li>
                <li className="mx-3 rounded-b-[10px] border border-t-0 border-line bg-surface-inset px-4 py-3 text-sm">
                  <span className="font-semibold text-ink">Operator</span>{" "}
                  <span className="font-mono text-[12.5px] text-ink-muted">org-baseline.json</span>
                  <span className="block text-[13px] text-ink-subtle">Underneath. Fills in what the repository leaves out.</span>
                </li>
              </ol>

              <label className="flex flex-col gap-1.5 text-[13px] font-medium text-ink">
                Operator layer
                <Textarea
                  value={orgPolicyText}
                  onChange={(e) => setOrgPolicyText(e.target.value)}
                  className="min-h-44 font-mono text-[12.5px] font-normal leading-relaxed"
                  spellCheck={false}
                />
              </label>
              <Button className="self-start" disabled={explaining} onClick={() => void runExplain()} data-testid="policy-explain-btn">
                {explaining ? "Combining" : "Combine layers"}
              </Button>

              {explanation ? (
                <div data-testid="policy-explain-result" aria-live="polite">
                  {!explanation.valid ? (
                    <Alert variant="danger">
                      <p className="font-semibold">These layers cannot be combined</p>
                      {explanation.errors.map((e) => (
                        <p key={e} className="break-words font-mono text-xs">{e}</p>
                      ))}
                    </Alert>
                  ) : (
                    <div className="flex flex-col gap-1">
                      <h3 className="text-sm font-semibold text-ink">What applies in the end</h3>
                      <p className="text-sm text-ink-muted">
                        {threshold(explanation.failOn)} Set by the {explanation.failOnSource?.split(":")[0]} layer.
                      </p>
                      <p data-testid="policy-profile-result" className="text-sm text-ink-muted">
                        Profile: <span className="font-mono">{explanation.profile || "none"}</span> (source:{" "}
                        {explanation.profileSource?.split(":")[0]} layer) | minSeverity:{" "}
                        <span className="font-mono">{explanation.minSeverity || "info"}</span> (source:{" "}
                        {explanation.minSeveritySource?.split(":")[0]} layer) | failOn source:{" "}
                        {explanation.failOnSource?.split(":")[0]} layer
                      </p>
                      <ul className="divide-y divide-line">
                        {explanation.effectiveSuppressions.map((sr, i) => (
                          <li key={i} className="flex flex-wrap items-baseline justify-between gap-x-6 gap-y-0.5 py-2.5 text-[13px]">
                            <span className="min-w-0">
                              <span className="break-all font-mono text-[12.5px] text-ink">
                                {sr.category} in {sr.path || "any file"}
                              </span>
                              <span className="block text-ink-muted">Hidden: {sr.reason}</span>
                            </span>
                            <span className="text-ink-subtle">from {sr.scope}</span>
                          </li>
                        ))}
                      </ul>
                    </div>
                  )}
                </div>
              ) : null}
            </TabsContent>

            <TabsContent value="suggestions" className="flex flex-col gap-4 p-4 sm:p-5">
              <p className="max-w-[68ch] text-sm text-ink-muted">
                DiffOtter inspects this checkout read-only and suggests a profile, path instructions, and
                settings from the observed layout. Nothing is written until you confirm apply; existing
                explicit settings always win.
              </p>

              {suggestionsError ? (
                <Alert variant="danger" data-testid="policy-suggestions-unavailable">
                  <p className="font-semibold">Suggestion preview is unavailable</p>
                  <p className="text-[13px]">{suggestionsError}</p>
                </Alert>
              ) : null}
              {suggestionsLoading && !suggestionsError ? (
                <p className="text-sm text-ink-muted" aria-live="polite">Inspecting repository...</p>
              ) : null}

              {suggestions && !suggestionsError ? (
                <div className="flex flex-col gap-4" data-testid="policy-suggestions-result" aria-live="polite">
                  <div>
                    <h3 className="text-sm font-semibold text-ink">Observed layout</h3>
                    <p className="text-[13px] text-ink-muted" data-testid="policy-suggestions-observed">
                      Languages:{" "}
                      {suggestions.languages.length > 0
                        ? suggestions.languages.map((l) => `${l.language} (${l.files})`).join(", ")
                        : "none detected"}
                      {" | "}Tests: {suggestions.hasTests ? `yes (${suggestions.testFrameworks.join(", ") || "detected"})` : "no"}
                      {" | "}CI: {suggestions.hasCI ? `yes (${suggestions.ciSystems.join(", ")})` : "no"}
                      {suggestions.scanTruncated ? " | scan truncated at the entry cap" : ""}
                    </p>
                  </div>

                  <div>
                    <h3 className="text-sm font-semibold text-ink">
                      Suggested profile: <span className="font-mono" data-testid="policy-suggestions-profile">{suggestions.suggestedProfile}</span>
                    </h3>
                    <p className="text-[13px] text-ink-muted">{suggestions.profileReason}</p>
                  </div>

                  {suggestions.settings.length > 0 ? (
                    <ul className="divide-y divide-line" data-testid="policy-suggestions-settings">
                      {suggestions.settings.map((s) => (
                        <li key={s.setting} className="flex flex-col gap-0.5 py-2.5">
                          <p className="break-all font-mono text-[12.5px] text-ink">
                            {s.setting} = {s.value}{" "}
                            <span className="font-sans text-[12px] text-ink-subtle">
                              [{s.status === "kept-existing" ? "kept: existing value wins" : s.status === "already-present" ? "already present" : "would be added"}]
                            </span>
                          </p>
                          {s.existingValue ? (
                            <p className="text-[13px] text-ink-muted">Existing value kept: {s.existingValue}</p>
                          ) : null}
                          <p className="text-[13px] text-ink-muted">Source: {s.source}</p>
                          <p className="text-[13px] text-ink-subtle">{s.explanation}</p>
                        </li>
                      ))}
                    </ul>
                  ) : null}

                  {suggestions.guidelineFiles.length > 0 ? (
                    <div>
                      <h3 className="text-sm font-semibold text-ink">Guideline files</h3>
                      <ul className="divide-y divide-line" data-testid="policy-suggestions-guidelines">
                        {suggestions.guidelineFiles.map((gf) => (
                          <li key={gf.path} className="flex flex-wrap items-baseline justify-between gap-x-4 py-2 text-[13px]">
                            <span className="break-all font-mono text-[12.5px] text-ink">{gf.path}</span>
                            <span className={gf.status === "ok" ? "text-ink-muted" : "text-ink-subtle"}>
                              {gf.status === "ok"
                                ? `ok, ${gf.bytes} bytes, digest ${gf.digest}`
                                : gf.reason ?? "refused"}
                            </span>
                          </li>
                        ))}
                      </ul>
                      {suggestions.guidelineFilesSkipped > 0 ? (
                        <p className="pt-1 text-[13px] text-ink-subtle">
                          {suggestions.guidelineFilesSkipped} more not read (guideline file cap)
                        </p>
                      ) : null}
                    </div>
                  ) : null}

                  {suggestions.existingPolicyError ? (
                    <Alert variant="danger">
                      <p className="font-semibold">Existing policy is invalid</p>
                      <p className="break-words font-mono text-xs">{suggestions.existingPolicyError}</p>
                      <p className="text-[13px]">Fix .diffotter.json before applying suggestions.</p>
                    </Alert>
                  ) : null}

                  <div>
                    <h3 className="text-sm font-semibold text-ink">Merged policy preview (not written)</h3>
                    <pre
                      data-testid="policy-suggestions-merged"
                      className="max-h-64 overflow-auto rounded-[10px] border border-line bg-surface-inset p-3 font-mono text-xs text-ink"
                    >{suggestions.mergedPolicyJson}</pre>
                    <p className="pt-1 text-[13px] text-ink-muted" data-testid="policy-suggestions-effective">
                      Effective now: profile {suggestions.effectiveProfile || "none"} (source {suggestions.effectiveProfileSource}),
                      failOn {suggestions.effectiveFailOn} (source {suggestions.effectiveFailOnSource}),
                      minSeverity {suggestions.effectiveMinSeverity} (source {suggestions.effectiveMinSeveritySource})
                    </p>
                  </div>

                  {suggestions.noOp ? (
                    <p className="text-sm text-ink-muted" data-testid="policy-suggestions-noop">
                      Policy already matches the suggestions; nothing to apply.
                    </p>
                  ) : canOperate && !suggestions.existingPolicyError ? (
                    <div className="flex flex-col gap-2 rounded-[10px] border border-line p-3">
                      <label className="flex cursor-pointer items-start gap-2 text-[13px] text-ink">
                        <input
                          type="checkbox"
                          data-testid="policy-apply-confirm"
                          checked={applyConfirmed}
                          onChange={(e) => setApplyConfirmed(e.target.checked)}
                          className="mt-0.5 size-4 accent-ink"
                        />
                        <span>
                          I understand this writes <span className="font-mono">.diffotter.json</span> in the
                          local checkout. Existing explicit settings are kept.
                        </span>
                      </label>
                      <Button
                        className="self-start"
                        data-testid="policy-apply-btn"
                        disabled={!applyConfirmed || applying}
                        onClick={() => void runApplySuggestions()}
                      >
                        {applying ? "Applying" : "Apply suggestions"}
                      </Button>
                    </div>
                  ) : (
                    <p className="text-xs text-ink-subtle">Read-only</p>
                  )}
                </div>
              ) : null}
            </TabsContent>

            <TabsContent value="learnings" className="flex flex-col gap-3 p-4 sm:p-5">
              <p className="max-w-[68ch] text-sm text-ink-muted">
                Dismissing a finding can suggest a rule. Nothing takes effect until someone approves it here.
              </p>
              {rules.length === 0 ? (
                <p className="py-8 text-center text-sm text-ink-muted">
                  No rules suggested yet. Dismiss a finding and choose Suggest a rule.
                </p>
              ) : (
                <ul className="divide-y divide-line" data-testid="learned-rules-list">
                  {rules.map((rule) => (
                    <li key={rule.id} data-testid={`learned-rule-${rule.id}`} className="flex flex-wrap items-start justify-between gap-x-6 gap-y-3 py-4 first:pt-1">
                      <div className="flex min-w-0 max-w-[60ch] flex-col gap-0.5">
                        <p className="text-sm text-ink">{rule.reason}</p>
                        <p className="break-all font-mono text-[12.5px] text-ink-muted">
                          {rule.category}
                          {rule.pathPattern ? ` in ${rule.pathPattern}` : ""}
                        </p>
                        <p className="text-[13px] text-ink-subtle">
                          Suggested by {rule.proposedBy}
                          {!rule.verified ? " (unverified)" : ""}
                          {rule.reviewedBy ? `, ${rule.status} by ${rule.reviewedBy}${!rule.verified ? " (unverified)" : ""}` : ", waiting for approval"}
                        </p>
                      </div>
                      <div className="flex items-center gap-2">
                        {canOperate && rule.status !== "approved" ? (
                          <Button
                            size="sm"
                            disabled={updatingRule === rule.id}
                            data-testid={`approve-rule-${rule.id}`}
                            onClick={() => void setRuleStatus(rule.id, "approved")}
                          >
                            Approve
                          </Button>
                        ) : null}
                        {canOperate && rule.status !== "revoked" ? (
                          <Button
                            size="sm"
                            variant="outline"
                            disabled={updatingRule === rule.id}
                            onClick={() => void setRuleStatus(rule.id, "revoked")}
                          >
                            Revoke
                          </Button>
                        ) : null}
                        {!canOperate ? <span className="text-xs text-ink-subtle">Read-only</span> : null}
                      </div>
                    </li>
                  ))}
                </ul>
              )}
            </TabsContent>
          </Tabs>
        </section>

        <section className="panel overflow-hidden xl:sticky xl:top-5">
          <PanelHead
            title={`Built-in checks (${analyzers.length})`}
            hint="They run on your machine. No network, no model, no cost."
          />
          <div className="flex flex-col gap-2.5 border-b border-line p-3">
            <div className="relative">
              <Search className="absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-ink-subtle" />
              <Input
                value={analyzerQuery}
                onChange={(e) => setAnalyzerQuery(e.target.value)}
                placeholder="Search checks"
                aria-label="Search checks"
                className="h-8 pl-8 text-[13px]"
              />
            </div>
            <Segmented
              label="Kind of check"
              value={scopeFilter}
              onChange={setScopeFilter}
              options={[
                { value: "all", label: "All", testId: "analyzer-scope-all" },
                ...scopes.map((sc) => ({ value: sc, label: sc, testId: `analyzer-scope-${sc}` })),
              ]}
            />
          </div>
          <ul
            tabIndex={0}
            aria-label="Built-in checks"
            className="max-h-[calc(100dvh-280px)] min-h-64 divide-y divide-line overflow-y-auto focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-ink"
          >
            {visibleAnalyzers.length === 0 ? (
              <li className="px-4 py-8 text-center text-sm text-ink-muted">No check matches.</li>
            ) : null}
            {visibleAnalyzers.map((a) => (
              <li key={a.id} className="flex flex-col gap-0.5 px-4 py-3">
                <div className="flex items-baseline justify-between gap-3">
                  <h3 className="text-sm font-semibold text-ink">{a.title}</h3>
                  <SeverityBadge severity={a.severity} />
                </div>
                <p className="text-[13px] text-ink-muted">{a.description}</p>
                <p className="break-all font-mono text-xs text-ink-subtle">{a.id}</p>
              </li>
            ))}
          </ul>
        </section>
      </div>
    </div>
  );
}
