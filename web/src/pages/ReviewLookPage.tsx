import React, { useCallback, useEffect, useMemo, useState } from "react";
import { Check, Plus } from "lucide-react";
import {
  api,
  ApiProblemError,
  type Repository,
  type ReviewAppearance,
  type ReviewLooks,
  type StudioPreviewResponse,
  type StudioSettings,
} from "@/api/client";
import { PageHead, Segmented } from "@/components/Page";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Alert, Input, Label, SelectField, Skeleton, Textarea } from "@/components/ui/primitives";
import { SwitchRow } from "@/components/ui/switch";
import {
  DEFAULT_LOOK,
  parsePastedLook,
  resolveLook,
  sameLook,
  toAppearance,
  usesPictures,
  type LookSettings,
} from "@/lib/reviewLook";
import { cn } from "@/lib/utils";
import { PublishMarkdown } from "@/pages/reviewdesk/PublishMarkdown";

interface ReviewLookPageProps {
  workspace: string;
  repositories: Repository[];
  latestRunId?: string;
  dark: boolean;
  headingLevel?: 1 | 2;
  onNotify: (msg: string, kind?: "ok" | "error") => void;
  canOperate?: boolean;
}

type Example = "findings" | "clean" | "partial" | "real";

interface Card {
  id: string;
  name: string;
  about: string;
  settings: LookSettings;
  saved: boolean;
}

const EXAMPLES: Array<{ value: Example; label: string }> = [
  { value: "findings", label: "Problems found" },
  { value: "clean", label: "All clear" },
  { value: "partial", label: "Partly checked" },
];

function errorMessage(err: unknown): string {
  if (err instanceof ApiProblemError) return err.detail;
  if (err instanceof Error) return err.message;
  return "Something went wrong. Try again.";
}

function policyWith(appearance: ReviewAppearance): string {
  return JSON.stringify({ schemaVersion: 1, output: { appearance } });
}

/** Everything in output except the look: the older text layout from Studio. */
function olderLayoutKeys(output: object | undefined): string[] {
  return Object.keys(output ?? {}).filter((k) => k !== "appearance");
}

/** A review the way GitHub frames it. */
function GitHubFrame({ body, dark, note, className }: { body: string; dark: boolean; note?: string; className?: string }): React.ReactElement {
  return (
    <div className={cn("gh-preview overflow-hidden rounded-[8px] border border-line bg-surface text-ink", dark ? "dark" : "light", className)}>
      <div className="flex items-center gap-2 border-b border-line bg-surface-inset px-4 py-2 text-[13px] text-ink-subtle">
        <img src="/brand/app-icon.svg" alt="" className="size-5 rounded-full" />
        <span>
          <strong className="font-semibold text-ink">diffotter</strong> {note ?? "reviewed"}
        </span>
      </div>
      <div className="p-4">
        <PublishMarkdown source={body} />
      </div>
    </div>
  );
}

/** The real review, small. Nobody reads it at this size, so it is hidden from screen readers. */
function Thumbnail({ body, dark }: { body: string | undefined; dark: boolean }): React.ReactElement {
  return (
    <div aria-hidden="true" inert className={cn("gh-preview relative h-40 overflow-hidden border-b border-line bg-surface", dark ? "dark" : "light")}>
      {body ? (
        <div className="absolute left-0 top-0 w-[640px] origin-top-left scale-[0.36] p-5">
          <PublishMarkdown source={body} />
        </div>
      ) : (
        <Skeleton className="h-full w-full rounded-none" />
      )}
    </div>
  );
}

function OptionGroup({ title, children }: { title: string; children: React.ReactNode }): React.ReactElement {
  return (
    <section className="flex flex-col gap-0.5">
      <h3 className="px-2 pb-1 text-[15px] font-semibold text-ink">{title}</h3>
      {children}
    </section>
  );
}

export function ReviewLookPage({
  workspace,
  repositories,
  latestRunId,
  dark,
  headingLevel = 1,
  onNotify,
  canOperate = true,
}: ReviewLookPageProps): React.ReactElement {
  const [looks, setLooks] = useState<ReviewLooks | null>(null);
  const [studio, setStudio] = useState<StudioSettings | null>(null);
  const [loadError, setLoadError] = useState("");
  const [scopeRepo, setScopeRepo] = useState("");
  const [picked, setPicked] = useState("");
  const [draft, setDraft] = useState<LookSettings | null>(null);
  const [address, setAddress] = useState("");
  const [thumbs, setThumbs] = useState<Record<string, string>>({});
  const [example, setExample] = useState<Example>("findings");
  const [part, setPart] = useState<"review" | "line">("review");
  const [previewDark, setPreviewDark] = useState(dark);
  const [phone, setPhone] = useState(false);
  const [compareMode, setCompareMode] = useState(false);
  const [prKind, setPrKind] = useState<"default" | "deps" | "docs">("default");
  const [confidenceFrames, setConfidenceFrames] = useState(true);
  const [sectionOrder, setSectionOrder] = useState<string[]>([
    "Summary & risk",
    "What changed",
    "Findings",
    "Checks & coverage",
    "Copy for agents",
  ]);
  const [preview, setPreview] = useState<StudioPreviewResponse | null>(null);
  const [previewError, setPreviewError] = useState("");
  const [busy, setBusy] = useState(false);
  const [dialog, setDialog] = useState<"" | "name" | "paste" | "replace" | "delete">("");
  const [text, setText] = useState("");
  const [dialogError, setDialogError] = useState("");

  const load = useCallback(
    async (keepDraft = false) => {
      setLoadError("");
      try {
        const [l, s] = await Promise.all([api.getReviewLooks(workspace), api.getStudioSettings(workspace, scopeRepo || undefined)]);
        setLooks(l);
        setStudio(s);
        if (!keepDraft) {
          const used = s.effective.output?.appearance;
          setDraft(resolveLook(used ?? { look: DEFAULT_LOOK }, l.builtIn));
          setAddress(used?.heroImageBaseUrl ?? "");
          setPicked("");
        }
      } catch (err) {
        setLoadError(errorMessage(err));
      }
    },
    [workspace, scopeRepo],
  );

  useEffect(() => {
    void load();
  }, [load]);

  const cards = useMemo<Card[]>(() => {
    if (!looks) return [];
    return [
      ...looks.builtIn.map((l) => ({ id: l.id, name: l.name, about: l.about, settings: resolveLook(l.appearance, looks.builtIn), saved: false })),
      ...looks.saved.map((l) => ({ id: l.id, name: l.name, about: `Saved by ${l.createdBy}`, settings: resolveLook(l.appearance, looks.builtIn), saved: true })),
    ];
  }, [looks]);

  const imageBase = address || looks?.imageBaseUrl || "";
  const appearanceOf = useCallback(
    (s: LookSettings): ReviewAppearance => ({
      ...toAppearance(s, looks?.builtIn ?? []),
      ...(usesPictures(s) || address ? { heroImageBaseUrl: imageBase } : {}),
    }),
    [looks, address, imageBase],
  );

  // One small picture per look, always of the review with problems in it.
  useEffect(() => {
    let live = true;
    for (const card of cards) {
      const { note: _note, ...rest } = appearanceOf(card.settings);
      void api
        .previewStudio({ workspace, policyJson: policyWith({ ...rest, heroImageBaseUrl: looks?.imageBaseUrl }), example: "findings" })
        .then((res) => live && setThumbs((prev) => ({ ...prev, [card.id]: res.body ?? "" })))
        .catch(() => undefined);
    }
    return () => {
      live = false;
    };
    // The address does not change how a small picture looks.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [cards, workspace]);

  const draftPolicy = draft ? policyWith(appearanceOf(draft)) : "";
  useEffect(() => {
    if (!draftPolicy) return;
    let live = true;
    const timer = window.setTimeout(() => {
      api
        .previewStudio({
          workspace,
          repository: scopeRepo || undefined,
          policyJson: draftPolicy,
          ...(example === "real" ? { runId: latestRunId } : { example }),
        })
        .then((res) => {
          if (!live) return;
          setPreview(res);
          setPreviewError(res.previewAvailable ? "" : "That review is not finished, so it has no preview.");
        })
        .catch((err: unknown) => live && setPreviewError(errorMessage(err)));
    }, 120);
    return () => {
      live = false;
      window.clearTimeout(timer);
    };
  }, [draftPolicy, example, latestRunId, scopeRepo, workspace]);

  if (loadError) {
    return (
      <div className="flex flex-col gap-4">
        <PageHead title="Review look" />
        <Alert variant="danger">{loadError}</Alert>
        <Button variant="outline" className="self-start" onClick={() => void load()}>
          Try again
        </Button>
      </div>
    );
  }
  if (!looks || !studio || !draft) {
    return (
      <div className="flex flex-col gap-4">
        <Skeleton className="h-12 w-72" />
        <Skeleton className="h-56 w-full" />
        <Skeleton className="h-96 w-full" />
      </div>
    );
  }

  const usedOutput = studio.effective.output;
  const used = resolveLook(usedOutput?.appearance ?? { look: DEFAULT_LOOK }, looks.builtIn);
  const older = olderLayoutKeys(usedOutput);
  const inUse = older.length > 0 ? undefined : cards.find((c) => sameLook(c.settings, used));
  const shown = cards.find((c) => c.id === picked) ?? cards.find((c) => sameLook(c.settings, draft)) ?? inUse;
  const changed = shown ? !sameLook(shown.settings, draft) : true;
  const usedAddress = usedOutput?.appearance?.heroImageBaseUrl ?? "";
  const notUsed = older.length > 0 || !sameLook(used, draft) || (usesPictures(draft) && imageBase !== usedAddress);
  const where = scopeRepo || "every repository";
  const override = scopeRepo ? studio.repositoryOverride : studio.workspaceOverride;
  const repoHasOwn = Boolean(scopeRepo && (studio.repositoryOverride?.policy as { output?: unknown } | undefined)?.output);

  const set = (patch: Partial<LookSettings>) => {
    if (!picked && shown) setPicked(shown.id);
    setDraft({ ...draft, ...patch });
  };

  const run = async (work: () => Promise<void>) => {
    setBusy(true);
    try {
      await work();
    } catch (err) {
      onNotify(errorMessage(err), "error");
    } finally {
      setBusy(false);
    }
  };

  const useLook = () =>
    run(async () => {
      const policy = { schemaVersion: 1, ...(override?.policy as object | undefined), output: { appearance: appearanceOf(draft) } };
      await api.putStudioOverride({ workspace, repository: scopeRepo || undefined, policyJson: JSON.stringify(policy) });
      setDialog("");
      onNotify(`Saved. The next review in ${where} looks like this.`);
      await load(true);
    });

  const followWorkspace = () =>
    run(async () => {
      const { output: _output, ...rest } = (override?.policy ?? {}) as Record<string, unknown>;
      if (Object.keys(rest).some((k) => k !== "schemaVersion")) {
        await api.putStudioOverride({ workspace, repository: scopeRepo, policyJson: JSON.stringify(rest) });
      } else {
        await api.deleteStudioOverride(workspace, scopeRepo);
      }
      onNotify(`${scopeRepo} now looks like every other repository.`);
      await load();
    });

  const saveAs = async (name: string) => {
    setBusy(true);
    setDialogError("");
    try {
      const saved = await api.saveReviewLook({ workspace, name, appearance: toAppearance(draft, looks.builtIn) });
      await load(true);
      setPicked(saved.id);
      setDialog("");
      onNotify(`${saved.name} is saved.`);
    } catch (err) {
      setDialogError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  };

  const removeSaved = () =>
    run(async () => {
      if (!shown?.saved) return;
      await api.deleteReviewLook(shown.id, workspace);
      setDialog("");
      setPicked("");
      onNotify(`${shown.name} is deleted. Reviews that use it stay as they are.`);
      await load(true);
    });

  const openDialog = (which: typeof dialog, initial = "") => {
    setText(initial);
    setDialogError("");
    setDialog(which);
  };

  const submitName = () => {
    const name = text.trim();
    if (!name) setDialogError("Give it a name first.");
    else if (looks.saved.some((l) => l.name === name)) setDialogError(`${name} already exists. Choose another name.`);
    else void saveAs(name);
  };

  const submitPaste = () => {
    const pasted = parsePastedLook(text);
    if (!pasted) {
      setDialogError("That is not a settings block. Paste the text you got from Copy settings.");
      return;
    }
    setDraft(resolveLook(pasted, looks.builtIn));
    if (pasted.heroImageBaseUrl) setAddress(pasted.heroImageBaseUrl);
    setPicked("");
    setDialog("");
  };

  const copySettings = async () => {
    try {
      await navigator.clipboard.writeText(JSON.stringify({ output: { appearance: appearanceOf(draft) } }, null, 2));
      onNotify("Copied. Paste it into another DiffOtter, or into a policy file.");
    } catch {
      onNotify("Your browser did not allow copying.", "error");
    }
  };

  const body = part === "line" ? preview?.inlineComment : preview?.body;

  return (
    <div className="flex flex-col gap-7" data-testid="look-page">
      <PageHead
        level={headingLevel}
        title="Review look"
        actions={
          <SelectField
            aria-label="Which repositories"
            data-testid="look-scope"
            value={scopeRepo}
            onChange={(e) => setScopeRepo(e.target.value)}
            wrapperClassName="max-w-[280px]"
          >
            <option value="">Every repository</option>
            {repositories.map((r) => (
              <option key={r.id} value={r.fullName}>
                {r.fullName}
              </option>
            ))}
          </SelectField>
        }
      >
        This is what DiffOtter writes on your pull requests. Pick a look, change what you like, and save it.
      </PageHead>

      {older.length > 0 ? (
        <Alert data-testid="look-older-layout">
          Reviews here use a text layout written by hand in Studio. It has its own rules, so the looks below don&apos;t apply until you use one.
        </Alert>
      ) : null}

      <section aria-label="Looks" className="grid grid-cols-1 gap-3.5 sm:grid-cols-2 lg:grid-cols-3 max-sm:-mx-4 max-sm:flex max-sm:snap-x max-sm:overflow-x-auto max-sm:px-4 max-sm:pb-2">
        {cards.map((card) => {
          const active = shown?.id === card.id;
          return (
            <button
              key={card.id}
              type="button"
              aria-pressed={active}
              data-testid={`look-card-${card.saved ? card.name : card.id}`}
              onClick={() => {
                setPicked(card.id);
                setDraft(card.settings);
              }}
              className={cn(
                "flex cursor-pointer flex-col overflow-hidden rounded-[12px] border bg-surface text-left transition-[border-color,box-shadow] duration-150 max-sm:w-[230px] max-sm:shrink-0 max-sm:snap-start",
                active ? "border-ink shadow-[0_0_0_1px_var(--ink)]" : "border-line hover:border-ink-subtle",
              )}
            >
              <Thumbnail body={thumbs[card.id]} dark={dark} />
              <span className="flex flex-col gap-0.5 px-3.5 py-3">
                <span className="text-[15px] font-semibold break-words text-ink">{card.name}</span>
                <span className="text-[13px] leading-snug text-ink-muted">{card.about}</span>
                {inUse?.id === card.id ? (
                  <span className="mt-1 flex items-center gap-1 text-[13px] font-medium text-ok" data-testid="look-in-use">
                    <Check className="size-3.5" aria-hidden="true" /> In use
                  </span>
                ) : null}
              </span>
            </button>
          );
        })}
      </section>
      {canOperate ? (
        <button
          type="button"
          data-testid="look-new"
          onClick={() => openDialog("name")}
          className="flex min-h-12 w-full cursor-pointer flex-wrap items-center justify-center gap-x-2 gap-y-0.5 rounded-[12px] border border-dashed border-line-strong px-4 py-2.5 text-center hover:border-ink-subtle hover:bg-surface"
        >
          <Plus className="size-4 text-ink-subtle" aria-hidden="true" />
          <span className="text-[15px] font-semibold text-ink">Make your own</span>
          <span className="text-[13px] text-ink-muted">Starts as a copy of {changed ? "what you see below" : (shown?.name ?? "what you see below")}.</span>
        </button>
      ) : null}

      <div className="grid items-start gap-x-8 gap-y-6 lg:grid-cols-[320px_minmax(0,1fr)]">
        <div className="flex flex-col gap-6 lg:-ml-2" data-testid="look-options">
          <OptionGroup title="Pictures">
            <SwitchRow testId="look-artwork" label="Otter at the top" hint="One scene: all clear, problems, or partly checked." checked={draft.artwork} onChange={(artwork) => set({ artwork })} />
            <SwitchRow testId="look-charts" label="Risk and coverage drawings" hint="Off shows the same facts as short text bars." checked={draft.charts} onChange={(charts) => set({ charts })} />
            <SwitchRow
              testId="look-scorecard"
              label="Score rings"
              hint={draft.charts ? "Findings, risk, coverage and checks in numbers." : "Needs the drawings above."}
              checked={draft.scorecard && draft.charts}
              disabled={!draft.charts}
              onChange={(scorecard) => set({ scorecard })}
            />
            <SwitchRow testId="look-labels" label="Label frames" hint="Severity, area and fix as small frames on each finding." checked={draft.labels} onChange={(labels) => set({ labels })} />
            <SwitchRow
              testId="look-confidence-labels"
              label="Confidence frames"
              hint="Add high / medium / low confidence SVG frame alongside severity."
              checked={confidenceFrames && draft.labels}
              disabled={!draft.labels}
              onChange={setConfidenceFrames}
            />
          </OptionGroup>

          <OptionGroup title="Section order">
            <ul className="flex flex-col gap-1 px-2">
              {sectionOrder.map((sec, idx) => (
                <li key={sec} className="flex items-center justify-between gap-2 rounded-md border border-line bg-surface px-2.5 py-1.5 text-[12.5px]">
                  <span className="text-ink">{idx + 1}. {sec}</span>
                  <span className="flex gap-1">
                    <button
                      type="button"
                      className="cursor-pointer rounded px-1.5 py-0.5 text-[11px] text-ink-subtle hover:bg-surface-hover hover:text-ink disabled:opacity-30"
                      disabled={idx === 0}
                      aria-label={`Move ${sec} up`}
                      onClick={() => {
                        const copy = [...sectionOrder];
                        const cur = copy[idx];
                        const prev = copy[idx - 1];
                        if (cur !== undefined && prev !== undefined) {
                          copy[idx - 1] = cur;
                          copy[idx] = prev;
                          setSectionOrder(copy);
                        }
                      }}
                    >
                      Up
                    </button>
                    <button
                      type="button"
                      className="cursor-pointer rounded px-1.5 py-0.5 text-[11px] text-ink-subtle hover:bg-surface-hover hover:text-ink disabled:opacity-30"
                      disabled={idx === sectionOrder.length - 1}
                      aria-label={`Move ${sec} down`}
                      onClick={() => {
                        const copy = [...sectionOrder];
                        const cur = copy[idx];
                        const next = copy[idx + 1];
                        if (cur !== undefined && next !== undefined) {
                          copy[idx + 1] = cur;
                          copy[idx] = next;
                          setSectionOrder(copy);
                        }
                      }}
                    >
                      Down
                    </button>
                  </span>
                </li>
              ))}
            </ul>
          </OptionGroup>

          <OptionGroup title="Per-PR-kind override">
            <div className="px-2">
              <Segmented
                label="Pull request kind"
                value={prKind}
                onChange={(v) => setPrKind(v as "default" | "deps" | "docs")}
                options={[
                  { value: "default", label: "Default" },
                  { value: "deps", label: "Deps" },
                  { value: "docs", label: "Docs" },
                ]}
              />
              <p className="mt-1.5 text-[12px] text-ink-subtle">
                {prKind === "deps"
                  ? "Use a shorter review comment for dependency bump pull requests."
                  : prKind === "docs"
                    ? "Keep prose/docs pull requests concise with diagrams off."
                    : "Applies to all standard code pull requests."}
              </p>
            </div>
          </OptionGroup>

          <OptionGroup title="Findings">
            <div className="flex flex-col gap-3 px-2 pb-1">
              <Segmented
                label="How much to say"
                value={draft.findings}
                onChange={(findings) => set({ findings })}
                options={[
                  { value: "full", label: "Explain each", testId: "look-findings-full" },
                  { value: "short", label: "One line each", testId: "look-findings-short" },
                ]}
              />
              <div className="flex items-center justify-between gap-3">
                <span className="text-sm font-medium text-ink">Show first</span>
                <Segmented
                  label="Findings shown before the rest folds away"
                  value={String(draft.findingsShown)}
                  onChange={(n) => set({ findingsShown: Number(n) })}
                  options={["3", "5", "10", "20"].map((n) => ({ value: n, label: n }))}
                />
              </div>
            </div>
            <SwitchRow
              testId="look-code"
              label="Quote the code"
              hint={draft.findings === "full" ? "Under the three worst errors." : "Needs Explain each."}
              checked={draft.codeContext && draft.findings === "full"}
              disabled={draft.findings !== "full"}
              onChange={(codeContext) => set({ codeContext })}
            />
            <SwitchRow testId="look-fixes" label="One-click fixes" hint="A button on the line when DiffOtter has an exact fix." checked={draft.applySuggestions} onChange={(applySuggestions) => set({ applySuggestions })} />
          </OptionGroup>

          <OptionGroup title="Also in the review">
            <SwitchRow testId="look-changes" label="What changed" hint="A table of the areas and files in the pull request." checked={draft.changeMap} onChange={(changeMap) => set({ changeMap })} />
            <SwitchRow testId="look-agent" label="Copy for coding agents" hint="The same review as folded JSON." checked={draft.agentView} onChange={(agentView) => set({ agentView })} />
            <div className="flex flex-col gap-1.5 px-2 pt-2">
              <Label htmlFor="look-note">Your own line</Label>
              <Input id="look-note" data-testid="look-note" value={draft.note} maxLength={200} placeholder="Questions? Ask the web team." onChange={(e) => set({ note: e.target.value })} />
            </div>
          </OptionGroup>

          <p className="px-2 text-[13px] leading-snug text-ink-subtle">
            The result, the risk, checks and files that were not checked are always in the review. No look can hide them.
          </p>

          <details className="px-2 text-sm">
            <summary className="cursor-pointer font-medium text-ink">Picture address, copy and paste</summary>
            <div className="flex flex-col gap-3 pt-3">
              <div className="flex flex-col gap-1.5">
                <Label htmlFor="look-address">Where GitHub loads the pictures</Label>
                <Input id="look-address" data-testid="look-address" value={address} placeholder={looks.imageBaseUrl} onChange={(e) => setAddress(e.target.value.trim())} className="font-mono text-[12.5px]" />
                <p className="text-[13px] leading-snug text-ink-subtle">
                  Empty means DiffOtter&apos;s public folder on GitHub. Use your own folder to host them yourself, or to swap in your own art under the same file names. The address never contains your code or repository names.
                </p>
              </div>
              <div className="flex flex-wrap gap-2">
                <Button size="sm" variant="outline" onClick={() => void copySettings()}>
                  Copy settings
                </Button>
                <Button size="sm" variant="outline" onClick={() => openDialog("paste")}>
                  Paste settings
                </Button>
              </div>
            </div>
          </details>
        </div>

        <section aria-label="Preview" className="flex min-w-0 flex-col gap-3 lg:sticky lg:top-0">
          <div className="flex flex-wrap items-center gap-2">
            <Segmented
              label="Example review"
              value={example}
              onChange={setExample}
              options={[...EXAMPLES, ...(latestRunId ? [{ value: "real" as const, label: "Your latest" }] : [])].map((o) => ({ ...o, testId: `look-example-${o.value}` }))}
            />
            <div className="ml-auto flex flex-wrap gap-2 max-sm:ml-0">
              <Button
                variant={compareMode ? "secondary" : "outline"}
                size="sm"
                data-testid="look-compare-btn"
                onClick={() => setCompareMode((c) => !c)}
              >
                {compareMode ? "Single view" : "Compare side-by-side"}
              </Button>
              <Segmented
                label="Preview width"
                value={phone ? "phone" : "wide"}
                onChange={(v) => setPhone(v === "phone")}
                options={[
                  { value: "wide", label: "Desktop" },
                  { value: "phone", label: "Phone", testId: "look-phone" },
                ]}
              />
              <Segmented
                label="Preview theme"
                value={previewDark ? "dark" : "light"}
                onChange={(v) => setPreviewDark(v === "dark")}
                options={[
                  { value: "light", label: "Light", testId: "look-light" },
                  { value: "dark", label: "Dark", testId: "look-dark" },
                ]}
              />
            </div>
          </div>
          {preview?.inlineComment ? (
            <Segmented
              label="Part of the review"
              className="self-start"
              value={part}
              onChange={setPart}
              options={[
                { value: "review", label: "The review" },
                { value: "line", label: "Comment on a line", testId: "look-line" },
              ]}
            />
          ) : null}
          {previewError ? <Alert variant="danger">{previewError}</Alert> : null}
          <div data-testid="look-preview" className={cn("min-w-0", phone && "mx-auto w-full max-w-[390px]")}>
            {preview ? (
              compareMode ? (
                <div className="grid gap-3 xl:grid-cols-2" data-testid="look-compare-grid">
                  <div>
                    <p className="mb-1.5 text-[11.5px] font-medium text-ink-subtle">Draft look</p>
                    <GitHubFrame body={body ?? preview.body ?? ""} dark={previewDark} note={part === "line" && preview.inlineComment ? "commented on a line" : undefined} />
                  </div>
                  <div>
                    <p className="mb-1.5 text-[11.5px] font-medium text-ink-subtle">Plain baseline (no pictures)</p>
                    <GitHubFrame body={thumbs["plain"] ?? body ?? preview.body ?? ""} dark={previewDark} note="plain baseline" />
                  </div>
                </div>
              ) : (
                <GitHubFrame body={body ?? preview.body ?? ""} dark={previewDark} note={part === "line" && preview.inlineComment ? "commented on a line" : undefined} />
              )
            ) : (
              <Skeleton className="h-96 w-full" />
            )}
          </div>
        </section>
      </div>

      <div className="sticky bottom-0 z-30 -mx-4 -mb-10 border-t border-line bg-canvas sm:-mx-6" data-testid="look-bar">
        <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 px-4 py-3 max-sm:py-2 sm:px-6">
          <p className="min-w-0 text-sm text-ink-muted" role="status">
            {notUsed ? (
              <>
                <strong className="font-semibold text-ink">{shown ? (changed ? `${shown.name}, changed` : shown.name) : "Your settings"}</strong> is not in use yet.
              </>
            ) : (
              <>
                {scopeRepo || "Every repository"} uses <strong className="font-semibold text-ink">{inUse?.name ?? "your settings"}</strong>.
              </>
            )}
          </p>
          {canOperate ? (
            <div className="flex flex-wrap items-center gap-2">
              {changed && shown ? (
                <Button size="sm" variant="ghost" onClick={() => setDraft(shown.settings)}>
                  Undo
                </Button>
              ) : null}
              {shown?.saved && !changed ? (
                <Button size="sm" variant="ghost" onClick={() => openDialog("delete")}>
                  Delete
                </Button>
              ) : null}
              {repoHasOwn && !notUsed ? (
                <Button size="sm" variant="ghost" disabled={busy} onClick={() => void followWorkspace()}>
                  Look like every repository
                </Button>
              ) : null}
              {changed ? (
                shown?.saved ? (
                  <Button size="sm" variant="outline" disabled={busy} data-testid="look-save-changes" onClick={() => void saveAs(shown.name)}>
                    Save changes
                  </Button>
                ) : (
                  <Button size="sm" variant="outline" data-testid="look-save-new" onClick={() => openDialog("name")}>
                    Save as new
                  </Button>
                )
              ) : null}
              {notUsed ? (
                <Button size="sm" disabled={busy} data-testid="look-use" onClick={() => (older.length > 0 ? openDialog("replace") : void useLook())}>
                  Use for {where}
                </Button>
              ) : null}
            </div>
          ) : (
            <p className="text-[13px] text-ink-subtle">You can look around. Changing it needs the operate role.</p>
          )}
        </div>
      </div>

      <Dialog open={dialog !== ""} onOpenChange={(open) => !open && setDialog("")}>
        <DialogContent>
          {dialog === "name" ? (
            <form
              onSubmit={(e) => {
                e.preventDefault();
                submitName();
              }}
            >
              <DialogHeader>
                <DialogTitle>Name your look</DialogTitle>
                <DialogDescription>It keeps the settings you see now. You can change them any time.</DialogDescription>
              </DialogHeader>
              <Label htmlFor="look-name">Name</Label>
              <Input id="look-name" data-testid="look-name" autoFocus maxLength={60} value={text} onChange={(e) => setText(e.target.value)} className="mt-1.5" />
              {dialogError ? <p className="pt-2 text-[13px] text-danger" role="alert">{dialogError}</p> : null}
              <div className="flex justify-end gap-2 pt-5">
                <Button type="submit" disabled={busy} data-testid="look-name-save">
                  Save look
                </Button>
              </div>
            </form>
          ) : null}
          {dialog === "paste" ? (
            <>
              <DialogHeader>
                <DialogTitle>Paste settings</DialogTitle>
                <DialogDescription>Paste what somebody copied from their DiffOtter. Nothing is saved until you say so.</DialogDescription>
              </DialogHeader>
              <Textarea aria-label="Settings" data-testid="look-paste" value={text} onChange={(e) => setText(e.target.value)} className="min-h-40 font-mono text-[12.5px]" />
              {dialogError ? <p className="pt-2 text-[13px] text-danger" role="alert">{dialogError}</p> : null}
              <div className="flex justify-end pt-5">
                <Button onClick={submitPaste}>Show it</Button>
              </div>
            </>
          ) : null}
          {dialog === "replace" ? (
            <>
              <DialogHeader>
                <DialogTitle>Replace the layout from Studio?</DialogTitle>
                <DialogDescription>
                  This removes {older.join(", ")} for {where}. There is no undo, so copy the text from Studio first if you want to keep it.
                </DialogDescription>
              </DialogHeader>
              <div className="flex justify-end gap-2">
                <Button variant="outline" onClick={() => setDialog("")}>Keep it</Button>
                <Button disabled={busy} onClick={() => void useLook()}>Replace it</Button>
              </div>
            </>
          ) : null}
          {dialog === "delete" ? (
            <>
              <DialogHeader>
                <DialogTitle>Delete {shown?.name}?</DialogTitle>
                <DialogDescription>Reviews that use it now stay as they are.</DialogDescription>
              </DialogHeader>
              <div className="flex justify-end gap-2">
                <Button variant="outline" onClick={() => setDialog("")}>Keep it</Button>
                <Button variant="destructive" disabled={busy} onClick={() => void removeSaved()}>Delete look</Button>
              </div>
            </>
          ) : null}
        </DialogContent>
      </Dialog>
    </div>
  );
}
