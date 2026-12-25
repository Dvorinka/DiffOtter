import React, { useEffect, useMemo, useRef, useState } from "react";
import { Check, ChevronDown, Copy, Upload } from "lucide-react";
import { api, type Finding, type PatchReviewResponse } from "@/api/client";
import { Button } from "@/components/ui/button";
import { Alert, SelectField, Textarea } from "@/components/ui/primitives";
import { ChangeFlowDiagram } from "@/components/ChangeFlowDiagram";
import { DiffViewer } from "@/components/DiffViewer";
import { Current } from "@/components/Current";
import { PageHead, PanelHead, Segmented } from "@/components/Page";
import { Churn, RiskMeter, SeverityBadge } from "@/components/StatusBadges";
import { cn } from "@/lib/utils";
import { bySeverity, plural } from "@/lib/verdict";

interface Preset {
  id: string;
  label: string;
  desc: string;
  patch: string;
  policyJson?: string;
}

const PRESETS: Preset[] = [
  {
    id: "go-ast",
    label: "Go service",
    desc: "SQL built from strings, a leaking defer, an HTTP client with no timeout.",
    patch: [
      "diff --git a/internal/users/store.go b/internal/users/store.go",
      "--- a/internal/users/store.go",
      "+++ b/internal/users/store.go",
      "@@ -1,9 +1,13 @@",
      " package users",
      " func Sync(db *sql.DB, ids []string, email string) error {",
      "-\trows, err := db.Query(\"SELECT id FROM users WHERE email = $1\", email)",
      "+\trows, err := db.Query(\"SELECT id FROM users WHERE email = '\" + email + \"'\")",
      " \tif err != nil {",
      "-\t\treturn err",
      " \t}",
      "+\tfor _, id := range ids {",
      "+\t\tf, _ := os.Open(id)",
      "+\t\tdefer f.Close()",
      "+\t}",
      "+\tclient := &http.Client{}",
      " \t_ = rows",
      " \treturn nil",
      " }",
    ].join("\n"),
  },
  {
    id: "infra",
    label: "CI and Docker",
    desc: "Unpinned actions, script injection from a title, curl piped to a shell.",
    patch: [
      "diff --git a/.github/workflows/deploy.yml b/.github/workflows/deploy.yml",
      "--- /dev/null",
      "+++ b/.github/workflows/deploy.yml",
      "@@ -0,0 +1,5 @@",
      "+jobs:",
      "+  deploy:",
      "+    steps:",
      "+      - uses: actions/checkout@main",
      "+      - run: echo \"${{ github.event.pull_request.title }}\"",
      "diff --git a/Dockerfile b/Dockerfile",
      "--- /dev/null",
      "+++ b/Dockerfile",
      "@@ -0,0 +1,3 @@",
      "+FROM alpine:latest",
      "+USER root",
      "+RUN curl -sSL https://example.com/setup.sh | sh",
    ].join("\n"),
  },
  {
    id: "web-sql",
    label: "Web and SQL",
    desc: "Raw HTML, eval, and a migration that drops data with no way back.",
    patch: [
      "diff --git a/web/src/render.ts b/web/src/render.ts",
      "--- /dev/null",
      "+++ b/web/src/render.ts",
      "@@ -0,0 +1,4 @@",
      "+export function renderUser(el: HTMLElement, raw: string) {",
      "+  el.innerHTML = raw;",
      "+  return eval(raw);",
      "+}",
      "diff --git a/migrations/0010_cleanup.sql b/migrations/0010_cleanup.sql",
      "--- /dev/null",
      "+++ b/migrations/0010_cleanup.sql",
      "@@ -0,0 +1,3 @@",
      "+-- +goose Up",
      "+DROP TABLE legacy_tokens;",
      "+DELETE FROM sessions;",
    ].join("\n"),
  },
  {
    id: "py-cors",
    label: "Python and CORS",
    desc: "shell=True, unsafe YAML/pickle, bare except, and wildcard CORS with credentials.",
    patch: [
      "diff --git a/scripts/sync.py b/scripts/sync.py",
      "--- /dev/null",
      "+++ b/scripts/sync.py",
      "@@ -0,0 +1,6 @@",
      "+def sync(cmd, raw):",
      "+    subprocess.run(cmd, shell=True)",
      "+    cfg = yaml.load(raw)",
      "+    try:",
      "+        return pickle.loads(raw)",
      "+    except:",
      "+        return cfg",
      "diff --git a/api/headers.go b/api/headers.go",
      "--- /dev/null",
      "+++ b/api/headers.go",
      "@@ -0,0 +1,2 @@",
      "+w.Header().Set(\"Access-Control-Allow-Credentials\", \"true\")",
      "+w.Header().Set(\"Access-Control-Allow-Origin\", \"*\")",
    ].join("\n"),
  },
];

interface WorkbenchPageProps {
  onNotify: (msg: string, kind?: "ok" | "error") => void;
}

export function WorkbenchPage({ onNotify }: WorkbenchPageProps): React.ReactElement {
  const [activePreset, setActivePreset] = useState<string>(PRESETS[0]?.id ?? "go-ast");
  const [patchText, setPatchText] = useState(PRESETS[0]?.patch ?? "");
  const [policyText, setPolicyText] = useState("");
  const [showPolicy, setShowPolicy] = useState(false);
  const [inputExpanded, setInputExpanded] = useState(false);
  const [resultTab, setResultTab] = useState<"diff" | "flow" | "markdown">("diff");
  const [catFilter, setCatFilter] = useState<string>("all");
  const [running, setRunning] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [response, setResponse] = useState<PatchReviewResponse | null>(null);
  const [selectedFile, setSelectedFile] = useState("");
  const [diffMode, setDiffMode] = useState<"unified" | "split">(() => (window.innerWidth < 900 ? "unified" : "split"));
  const [selectedFindingId, setSelectedFindingId] = useState<string | null>(null);
  const [highlightedAnchor, setHighlightedAnchor] = useState<{
    path: string;
    side: "old" | "new";
    startLine: number;
    endLine: number;
  } | null>(null);
  const [copiedMd, setCopiedMd] = useState(false);
  const [dropping, setDropping] = useState(false);
  const fileInputRef = useRef<HTMLInputElement | null>(null);

  async function analyze(nextPatch = patchText, nextPolicy = policyText) {
    if (!nextPatch.trim()) {
      setError("Paste a diff first, or pick an example.");
      return;
    }
    setRunning(true);
    setError(null);
    try {
      const res = await api.reviewPatch({
        patch: nextPatch,
        policyJson: nextPolicy.trim() || undefined,
      });
      setResponse(res);
      const firstFile = res.diff.files[0]?.path ?? "";
      setSelectedFile(firstFile);
      setCatFilter("all");
      setSelectedFindingId(null);
      setHighlightedAnchor(null);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to analyze patch");
      setResponse(null);
    } finally {
      setRunning(false);
    }
  }

  useEffect(() => {
    void analyze(PRESETS[0]?.patch ?? "", "");
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const findings: Finding[] = useMemo(() => {
    const raw = (response?.result as { findings?: Array<{ id: string; severity: string; category: string; message: string; evidence: Array<{ path: string; side: "old" | "new"; startLine: number; endLine: number }> }> } | undefined)?.findings ?? [];
    return raw.map((f) => ({
      id: f.id,
      runId: "workbench",
      severity: f.severity as Finding["severity"],
      category: f.category,
      message: f.message,
      evidence: f.evidence,
      suppressed: false,
      createdAt: "",
    }));
  }, [response]);

  const categories = useMemo(
    () => Array.from(new Set(findings.map((f) => f.category))).sort(),
    [findings],
  );
  const visibleFindings = findings.filter((f) => catFilter === "all" || f.category === catFilter).sort(bySeverity);

  const activeFileObj = response?.diff.files.find((f) => f.path === selectedFile) ?? response?.diff.files[0] ?? null;

  function jumpToFinding(f: Finding) {
    setResultTab("diff");
    setSelectedFindingId(f.id);
    const ev = f.evidence[0];
    if (!ev) return;
    setSelectedFile(ev.path);
    setHighlightedAnchor({
      path: ev.path,
      side: ev.side,
      startLine: ev.startLine,
      endLine: ev.endLine,
    });
    requestAnimationFrame(() => {
      document.getElementById(`diff-${ev.side}-${ev.startLine}`)?.scrollIntoView({ behavior: "smooth", block: "center" });
    });
  }

  function downloadFile(filename: string, content: string, type: string) {
    const blob = new Blob([content], { type });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = filename;
    a.click();
    URL.revokeObjectURL(url);
    onNotify(`Downloaded ${filename}`, "ok");
  }

  async function copyMarkdown() {
    if (!response) return;
    try {
      await navigator.clipboard.writeText(response.markdown);
      setCopiedMd(true);
      onNotify("Copied Markdown report", "ok");
      setTimeout(() => setCopiedMd(false), 1400);
    } catch {
      onNotify("Clipboard unavailable", "error");
    }
  }

  function readPatch(file: File) {
    const reader = new FileReader();
    reader.onload = () => {
      const text = typeof reader.result === "string" ? reader.result : "";
      setActivePreset("");
      setPatchText(text);
      void analyze(text, policyText);
    };
    reader.onerror = () => onNotify(`${file.name} could not be read`, "error");
    reader.readAsText(file);
  }

  function onFileSelected(e: React.ChangeEvent<HTMLInputElement>) {
    const file = e.target.files?.[0];
    if (file) readPatch(file);
    e.target.value = "";
  }

  return (
    <div
      className="relative flex flex-col gap-6"
      data-testid="workbench-page"
      onDragOver={(e) => {
        if (!e.dataTransfer.types.includes("Files")) return;
        e.preventDefault();
        setDropping(true);
      }}
      onDragLeave={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setDropping(false);
      }}
      onDrop={(e) => {
        const file = e.dataTransfer.files[0];
        setDropping(false);
        if (!file) return;
        e.preventDefault();
        readPatch(file);
      }}
    >
      {dropping ? (
        <div className="pointer-events-none absolute -inset-2 z-40 flex items-start justify-center rounded-[18px] border-2 border-dashed border-ink bg-canvas/85 pt-40 text-lg font-semibold text-ink">
          Drop the patch to check it
        </div>
      ) : null}
      <PageHead
        title="Workbench"
        actions={
          <>
            <input
              ref={fileInputRef}
              type="file"
              accept=".diff,.patch,.txt"
              className="hidden"
              aria-label="Patch file"
              onChange={onFileSelected}
            />
            <Button variant="outline" onClick={() => fileInputRef.current?.click()}>
              <Upload className="size-4" />
              Open a patch file
            </Button>
            <Button disabled={running} onClick={() => void analyze()} data-testid="workbench-analyze-btn">
              {running ? "Checking" : "Check patch"}
            </Button>
          </>
        }
      >
        Check any Git diff against the built-in rules. It runs here and sends nothing to a model.<span className="max-lg:hidden"> You can drop a file anywhere on this page.</span>
      </PageHead>

      <section className="panel overflow-hidden" aria-label="Patch to check">
        <div className="no-scrollbar flex snap-x divide-x divide-line overflow-x-auto border-b border-line md:grid md:grid-cols-4">
          {PRESETS.map((preset) => {
            const isSelected = activePreset === preset.id;
            return (
              <button
                key={preset.id}
                type="button"
                data-testid={`preset-${preset.id}`}
                aria-pressed={isSelected}
                onClick={() => {
                  setActivePreset(preset.id);
                  setPatchText(preset.patch);
                  setPolicyText(preset.policyJson ?? "");
                  void analyze(preset.patch, preset.policyJson ?? "");
                }}
                className={cn(
                  "flex cursor-pointer flex-col gap-0.5 px-4 py-3 text-left transition-colors duration-150 max-md:w-[68%] max-md:shrink-0 max-md:snap-start",
                  isSelected ? "bg-surface-hover shadow-[inset_0_-2px_0_var(--ink)] md:shadow-[inset_2px_0_0_var(--ink)]" : "hover:bg-surface-hover",
                )}
              >
                <span className="text-sm font-semibold text-ink">Example: {preset.label}</span>
                <span className="text-[13px] text-ink-muted">{preset.desc}</span>
              </button>
            );
          })}
        </div>
        <div className="flex flex-wrap items-center gap-1 px-2 py-1.5">
          <Button
            variant="ghost"
            size="sm"
            data-testid="workbench-edit-toggle"
            aria-expanded={inputExpanded}
            onClick={() => setInputExpanded((e) => !e)}
          >
            <ChevronDown className={cn("size-4 transition-transform duration-150", !inputExpanded && "-rotate-90")} />
            Paste or edit the diff
          </Button>
          <Button
            variant="ghost"
            size="sm"
            data-testid="workbench-policy-toggle"
            aria-expanded={showPolicy}
            onClick={() => setShowPolicy((v) => !v)}
          >
            <ChevronDown className={cn("size-4 transition-transform duration-150", !showPolicy && "-rotate-90")} />
            Try it with a policy
          </Button>
        </div>
        {inputExpanded || showPolicy || error ? (
          <div className="flex flex-col gap-4 border-t border-line p-4">
            {inputExpanded ? (
              <Textarea
                data-testid="workbench-patch-input"
                aria-label="Diff"
                value={patchText}
                onChange={(e) => {
                  setActivePreset("");
                  setPatchText(e.target.value);
                }}
                placeholder="Paste the output of git diff"
                className="min-h-56 overflow-x-auto whitespace-pre font-mono text-xs leading-relaxed"
                spellCheck={false}
              />
            ) : null}
            {showPolicy ? (
              <label className="flex flex-col gap-1.5 text-[13px] font-medium text-ink">
                Policy, as in .diffotter.json
                <Textarea
                  data-testid="workbench-policy-input"
                  value={policyText}
                  onChange={(e) => setPolicyText(e.target.value)}
                  placeholder='{"schemaVersion":1,"failOn":"warning","suppressions":[]}'
                  className="min-h-20 font-mono text-xs font-normal leading-relaxed"
                  spellCheck={false}
                />
              </label>
            ) : null}
            {error ? (
              <Alert variant="danger">
                <p className="font-semibold">The patch could not be checked</p>
                <p className="break-words text-[13px] text-ink-muted">{error}</p>
                <p className="text-[13px] text-ink-muted">Adjust the diff or policy, then choose Analyze patch to try again.</p>
              </Alert>
            ) : null}
          </div>
        ) : null}
      </section>

      {response ? (
        <div className="flex flex-col" data-testid="workbench-results">
          <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-2">
            <p className="text-[15px] text-ink-muted">
              <strong className="font-semibold text-ink">
                {findings.length === 0 ? "Nothing found" : plural(findings.length, "finding")}
              </strong>{" "}
              in {plural(response.diff.files.length, "file")}.
            </p>
            <div className="flex items-center gap-4 text-[13px]">
              <RiskMeter score={response.summary.riskScore} level={response.summary.riskLevel} />
              <Churn added={response.summary.totalAdded} deleted={response.summary.totalDeleted} />
            </div>
          </div>

          {response.diff.files.length > 0 ? (
            <div className="sticky top-0 z-20 -mx-1.5 bg-canvas px-1.5 pb-2 pt-3 max-sm:-mx-4 max-sm:px-4">
              <Current
                key={response.diff.files.map((f) => f.path).join()}
                files={response.diff.files}
                findings={findings}
                selectedPath={activeFileObj?.path}
                selectedFindingId={selectedFindingId}
                onSelectFile={(path) => {
                  setSelectedFile(path);
                  setResultTab("diff");
                }}
                onSelectFinding={jumpToFinding}
              />
            </div>
          ) : null}

          <div className="mb-3 mt-1 flex flex-wrap items-center justify-between gap-2">
            <Segmented
              label="Result"
              value={resultTab}
              onChange={setResultTab}
              options={[
                { value: "diff", label: "Diff" },
                { value: "flow", label: "Change flow", testId: "workbench-tab-flow" },
                { value: "markdown", label: "Report" },
              ]}
            />
            <div className="flex flex-wrap items-center gap-1.5">
              <Button variant="outline" size="sm" onClick={() => void copyMarkdown()}>
                {copiedMd ? <Check className="size-3.5 text-ok" /> : <Copy className="size-3.5" />}
                {copiedMd ? "Copied" : "Copy report"}
              </Button>
              <Button
                variant="outline"
                size="sm"
                onClick={() => downloadFile("diffotter-workbench.sarif.json", response.sarif, "application/sarif+json")}
              >
                SARIF
              </Button>
              <Button
                variant="outline"
                size="sm"
                onClick={() => downloadFile("diffotter-workbench.json", JSON.stringify(response.result, null, 2), "application/json")}
              >
                JSON
              </Button>
              {response.prompt ? (
                <Button
                  variant="outline"
                  size="sm"
                  data-testid="workbench-copy-prompt"
                  onClick={() => downloadFile("diffotter-workbench-prompt.md", response.prompt ?? "", "text/markdown")}
                >
                  Agent prompt
                </Button>
              ) : null}
            </div>
          </div>

          {resultTab === "flow" ? (
            <ChangeFlowDiagram
              title="This patch"
              riskLevel={response.summary.riskLevel}
              riskScore={response.summary.riskScore}
              files={response.diff.files}
              findings={findings}
              selectedFile={activeFileObj?.path}
              onSelectFile={(p) => {
                setSelectedFile(p);
                setResultTab("diff");
              }}
            />
          ) : resultTab === "markdown" ? (
            <pre className="panel m-0 overflow-x-auto whitespace-pre-wrap p-5 font-mono text-[12.5px] leading-relaxed text-ink">
              {response.markdown}
            </pre>
          ) : (
            <div className="grid grid-cols-1 items-start gap-3 xl:grid-cols-[minmax(0,1fr)_320px]">
              <div className="min-w-0">
                {activeFileObj ? (
                  <DiffViewer
                    key={activeFileObj.path}
                    file={activeFileObj}
                    findings={findings}
                    notes={[]}
                    mode={diffMode}
                    onModeChange={setDiffMode}
                    highlightedAnchor={highlightedAnchor}
                    selectedFindingId={selectedFindingId}
                    onSelectFinding={(id) => {
                      const found = findings.find((f) => f.id === id);
                      if (found) jumpToFinding(found);
                    }}
                    readOnly
                  />
                ) : null}
              </div>

              <aside aria-label="Findings" className="panel overflow-hidden xl:sticky xl:top-[92px] xl:max-h-[calc(100dvh-160px)] xl:overflow-y-auto">
                <PanelHead title="Findings">
                  {categories.length > 1 ? (
                    <SelectField
                      aria-label="Filter by category"
                      value={catFilter}
                      onChange={(e) => setCatFilter(e.target.value)}
                      className="h-7"
                    >
                      <option value="all">All categories</option>
                      {categories.map((cat) => (
                        <option key={cat} value={cat}>{cat}</option>
                      ))}
                    </SelectField>
                  ) : null}
                </PanelHead>
                {visibleFindings.length === 0 ? (
                  <p className="px-4 py-8 text-center text-sm text-ink-muted">No rule matched the added lines.</p>
                ) : (
                  <div className="divide-y divide-line">
                    {visibleFindings.map((f) => {
                      const isSelected = f.id === selectedFindingId;
                      return (
                        <button
                          key={f.id}
                          type="button"
                          data-testid={`wb-finding-${f.id}`}
                          onClick={() => jumpToFinding(f)}
                          className={cn(
                            "flex w-full cursor-pointer flex-col gap-1 px-4 py-3 text-left",
                            isSelected ? "bg-surface-hover shadow-[inset_2px_0_0_var(--ink)]" : "hover:bg-surface-hover",
                          )}
                        >
                          <SeverityBadge severity={f.severity} />
                          <span className="text-[13.5px] leading-snug text-ink">{f.message}</span>
                          <span className="max-w-full truncate font-mono text-xs text-ink-subtle">
                            {f.evidence[0]?.path}:{f.evidence[0]?.startLine}
                          </span>
                        </button>
                      );
                    })}
                  </div>
                )}
              </aside>
            </div>
          )}
        </div>
      ) : null}
    </div>
  );
}
