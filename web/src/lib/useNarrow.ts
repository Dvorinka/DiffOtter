import { useSyncExternalStore } from "react";

const query = window.matchMedia("(width < 40rem)");

function subscribe(onChange: () => void) {
  query.addEventListener("change", onChange);
  return () => query.removeEventListener("change", onChange);
}

/** True on phone-width screens, for the few choices CSS cannot make. */
export function useNarrow(): boolean {
  return useSyncExternalStore(subscribe, () => query.matches);
}
