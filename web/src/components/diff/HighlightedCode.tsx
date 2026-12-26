import React, { useMemo } from "react";
import type { IntralineSpan } from "@/lib/intraline";
import { tokenizeLine, type SyntaxLang } from "@/lib/syntax";
import { cn } from "@/lib/utils";

export const HighlightedCode = React.memo(function HighlightedCode({
  text,
  lang,
  span,
  kind,
}: {
  text: string;
  lang: SyntaxLang;
  span?: IntralineSpan | null;
  kind?: "add" | "delete" | "context";
}): React.ReactElement {
  const tokens = useMemo(() => tokenizeLine(text, lang), [text, lang]);
  const emphClass =
    kind === "add" ? "diff-emph-add" : kind === "delete" ? "diff-emph-del" : "";

  if (!span || !emphClass) {
    return (
      <>
        {tokens.map((tok, i) =>
          tok.kind === "plain" ? (
            <React.Fragment key={i}>{tok.text}</React.Fragment>
          ) : (
            <span key={i} className={`tok-${tok.kind}`}>{tok.text}</span>
          ),
        )}
      </>
    );
  }

  // Layer intraline character emphasis directly over syntax tokens.
  const pieces: React.ReactNode[] = [];
  let pos = 0;
  for (let i = 0; i < tokens.length; i++) {
    const tok = tokens[i];
    if (!tok) continue;
    const tStart = pos;
    const tEnd = pos + tok.text.length;
    const tokClass = tok.kind === "plain" ? undefined : `tok-${tok.kind}`;

    if (tEnd <= span.start || tStart >= span.end) {
      pieces.push(
        tokClass ? (
          <span key={`${i}-a`} className={tokClass}>{tok.text}</span>
        ) : (
          <React.Fragment key={`${i}-a`}>{tok.text}</React.Fragment>
        ),
      );
    } else {
      const preEnd = Math.max(tStart, span.start) - tStart;
      const midEnd = Math.min(tEnd, span.end) - tStart;
      const before = tok.text.slice(0, preEnd);
      const mid = tok.text.slice(preEnd, midEnd);
      const after = tok.text.slice(midEnd);
      if (before) {
        pieces.push(
          tokClass ? (
            <span key={`${i}-b`} className={tokClass}>{before}</span>
          ) : (
            <React.Fragment key={`${i}-b`}>{before}</React.Fragment>
          ),
        );
      }
      if (mid) {
        pieces.push(
          <mark key={`${i}-m`} className={cn(tokClass, emphClass, "text-inherit")}>
            {mid}
          </mark>,
        );
      }
      if (after) {
        pieces.push(
          tokClass ? (
            <span key={`${i}-c`} className={tokClass}>{after}</span>
          ) : (
            <React.Fragment key={`${i}-c`}>{after}</React.Fragment>
          ),
        );
      }
    }
    pos = tEnd;
  }
  return <>{pieces}</>;
});
