import React from "react";
import { Label } from "@/components/ui/primitives";

export function SecretLabel({
  htmlFor,
  label,
  isSet,
  clearing,
  onToggleClear,
}: {
  htmlFor: string;
  label: string;
  isSet: boolean;
  clearing: boolean;
  onToggleClear: () => void;
}): React.ReactElement {
  return (
    <div className="flex flex-wrap items-center gap-2">
      <Label htmlFor={htmlFor}>{label}</Label>
      {isSet && !clearing ? (
        <span className="rounded border border-seg-done/40 bg-seg-done/10 px-1.5 py-0.5 text-[11px] font-medium text-seg-done">
          Stored safely
        </span>
      ) : null}
      {clearing ? (
        <span className="rounded border border-danger/40 bg-danger/10 px-1.5 py-0.5 text-[11px] font-medium text-danger">
          Will clear on save
        </span>
      ) : null}
      {isSet ? (
        <button
          type="button"
          onClick={onToggleClear}
          className="cursor-pointer text-[11px] font-medium text-ink-subtle underline-offset-2 hover:text-ink hover:underline"
        >
          {clearing ? "Undo clear" : "Clear"}
        </button>
      ) : null}
    </div>
  );
}
