export interface IntralineSpan {
  start: number;
  end: number;
}

export interface IntralinePair {
  oldSpan: IntralineSpan | null;
  newSpan: IntralineSpan | null;
}

const MAX_INTRALINE_LEN = 2000;

/**
 * Computes character-level changed ranges between a deleted line and its paired
 * added line using longest common prefix and suffix. Skips identical lines and
 * excessively long lines to stay instantaneous on large diffs.
 */
export function computeIntralineHighlight(oldText: string, newText: string): IntralinePair {
  if (
    oldText === newText ||
    oldText.length > MAX_INTRALINE_LEN ||
    newText.length > MAX_INTRALINE_LEN
  ) {
    return { oldSpan: null, newSpan: null };
  }
  const minLen = Math.min(oldText.length, newText.length);
  let prefix = 0;
  while (prefix < minLen && oldText.charCodeAt(prefix) === newText.charCodeAt(prefix)) {
    prefix++;
  }
  let suffix = 0;
  while (
    suffix < minLen - prefix &&
    oldText.charCodeAt(oldText.length - 1 - suffix) ===
      newText.charCodeAt(newText.length - 1 - suffix)
  ) {
    suffix++;
  }
  const oldEnd = oldText.length - suffix;
  const newEnd = newText.length - suffix;
  // Require at least some shared framing so completely unrelated lines do not light up solid.
  if (prefix + suffix < 3) {
    return { oldSpan: null, newSpan: null };
  }
  return {
    oldSpan: oldEnd > prefix ? { start: prefix, end: oldEnd } : null,
    newSpan: newEnd > prefix ? { start: prefix, end: newEnd } : null,
  };
}
