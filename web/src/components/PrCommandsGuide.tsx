import React from "react";
import { Terminal } from "lucide-react";
import { PanelHead } from "@/components/Page";
import { cn } from "@/lib/utils";

const COMMANDS: Array<{ syntax: string; alternate?: string; detail: string }> = [
  {
    syntax: "/diffotter review",
    alternate: "/diffotter rerun",
    detail: "Run a fresh review of the current pull request head using the configured provider and analyzers.",
  },
  {
    syntax: "/diffotter summarize",
    detail: "Summarize the stored review for the exact current head, including risk, coverage, checks and findings.",
  },
  {
    syntax: "/diffotter explain <finding-id>",
    detail: "Show the stored evidence for one finding. Finding IDs appear in the review summary and the Review Desk.",
  },
  {
    syntax: "/diffotter why <finding-id>",
    detail: "Explain why DiffOtter raised one finding under the recorded policy and analyzer.",
  },
  {
    syntax: "/diffotter help",
    detail: "Reply with this command list from the pull request thread.",
  },
];

export function PrCommandsGuide({
  publishGloballyEnabled = false,
}: {
  publishGloballyEnabled?: boolean;
}): React.ReactElement {
  return (
    <section className="panel overflow-hidden" data-testid="pr-commands-guide" aria-labelledby="pr-commands-title">
      <PanelHead
        title="Talking to DiffOtter in pull requests"
        hint="GitHub commands are deterministic and bounded; DiffOtter is not a free-form chat bot in PR threads."
      >
        <Terminal className="size-4 shrink-0 text-ink-subtle" aria-hidden />
      </PanelHead>
      <div className="grid gap-4 p-4 lg:grid-cols-[minmax(0,1.25fr)_minmax(0,1fr)]">
        <ul className="m-0 flex list-none flex-col gap-2 p-0 text-[13px]" aria-label="Pull request commands">
          {COMMANDS.map((row) => (
            <li key={row.syntax} className="flex min-w-0 flex-col gap-1">
              <div className="flex flex-wrap items-baseline gap-x-2 gap-y-1">
                <code className="break-words rounded border border-line bg-surface-inset px-1.5 py-0.5 font-mono text-[12px] text-ink">
                  {row.syntax}
                </code>
                {row.alternate ? (
                  <>
                    <span className="text-[12px] text-ink-subtle">or</span>
                    <code className="break-words rounded border border-line bg-surface-inset px-1.5 py-0.5 font-mono text-[12px] text-ink">
                      {row.alternate}
                    </code>
                  </>
                ) : null}
              </div>
              <p className="m-0 text-[12.5px] leading-relaxed text-ink-muted">{row.detail}</p>
            </li>
          ))}
        </ul>

        <div className="flex min-w-0 flex-col gap-2 rounded-[10px] border border-line bg-surface-inset p-3 text-[12px] leading-relaxed text-ink-muted">
          <p className="m-0">
            <strong className="font-semibold text-ink">Mention form:</strong>{" "}
            <code className="break-words font-mono text-[11.5px]">@diffotter</code> works in place of{" "}
            <code className="break-words font-mono text-[11.5px]">/diffotter</code>. Start the command on a plain-text line
            outside code fences.
          </p>
          <p className="m-0">
            <strong className="font-semibold text-ink">Who can ask:</strong> repository owners, members and collaborators on
            open pull requests. Bots and edited comments are ignored.
          </p>
          <p
            className={cn(
              "m-0",
              publishGloballyEnabled ? "text-ink-muted" : "text-amber-ink",
            )}
            data-testid="pr-commands-publish-state"
          >
            <strong className="font-semibold text-ink">
              {publishGloballyEnabled ? "Publishing is enabled globally." : "Publishing is off globally (shadow mode)."}
            </strong>{" "}
            {publishGloballyEnabled
              ? "Each repository still needs Publish opt-in, and the GitHub App needs Issues or Pull requests write, before replies post to GitHub."
              : "Commands are recorded as local previews and no reply is posted. Use Ask in the Review Desk for grounded Q&A about the stored review."}
          </p>
          <p className="m-0">
            Use <strong className="font-semibold text-ink">Review Desk → Ask</strong> for dashboard Q&amp;A grounded to the exact
            reviewed head with citations and explicit refusals. DiffOtter is advisory and never approves, merges or blocks a
            pull request.
          </p>
        </div>
      </div>
    </section>
  );
}
