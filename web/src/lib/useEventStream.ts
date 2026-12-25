import { useEffect, useRef, useState } from "react";
import { getStoredToken } from "@/api/client";

export interface LiveEvent {
  type: string;
  workspaceId?: string;
  repositoryId?: string;
  snapshotId?: string;
  runId?: string;
  findingId?: string;
}

interface UseEventStreamOptions {
  workspace?: string;
  /** Subscribe only while there is something to watch (pending run or local auto-refresh). */
  active: boolean;
  /** Local mode: ask the server to watch checkout changes and emit local.checkout.changed. */
  watch?: boolean;
  onEvent: (event: LiveEvent) => void;
  /** Called by the exponential backoff fallback while SSE is disconnected or the tab is hidden. */
  onFallback?: () => void;
  fallbackBaseMs?: number;
  fallbackMaxMs?: number;
}

/**
 * Workspace-scoped SSE subscription with reconnect and exponential backoff
 * fallback. EventSource cannot send an Authorization header, so when a bearer
 * token is stored the hook uses the backoff fallback directly instead of
 * looping on 401 responses.
 */
export function useEventStream({
  workspace,
  active,
  watch = false,
  onEvent,
  onFallback,
  fallbackBaseMs = 4000,
  fallbackMaxMs = 30000,
}: UseEventStreamOptions): boolean {
  const onEventRef = useRef(onEvent);
  const onFallbackRef = useRef(onFallback);
  onEventRef.current = onEvent;
  onFallbackRef.current = onFallback;
  const [connected, setConnected] = useState(false);

  useEffect(() => {
    if (!active) {
      setConnected(false);
      return;
    }
    let closed = false;
    let source: EventSource | null = null;
    let reconnectTimer: number | null = null;
    let fallbackTimer: number | null = null;
    let reconnectDelay = 1000;
    let fallbackDelay = fallbackBaseMs;

    const clearReconnect = () => {
      if (reconnectTimer !== null) {
        window.clearTimeout(reconnectTimer);
        reconnectTimer = null;
      }
    };
    const clearFallback = () => {
      if (fallbackTimer !== null) {
        window.clearTimeout(fallbackTimer);
        fallbackTimer = null;
      }
    };
    const stopSource = () => {
      if (source) {
        source.onopen = null;
        source.onmessage = null;
        source.onerror = null;
        source.close();
        source = null;
      }
      setConnected(false);
    };
    const tickFallback = () => {
      fallbackTimer = null;
      if (closed) return;
      onFallbackRef.current?.();
      fallbackTimer = window.setTimeout(tickFallback, fallbackDelay);
      fallbackDelay = Math.min(fallbackDelay * 2, fallbackMaxMs);
    };
    const startFallback = (immediate: boolean) => {
      if (closed || fallbackTimer !== null) return;
      if (immediate) {
        tickFallback();
      } else {
        fallbackTimer = window.setTimeout(tickFallback, fallbackDelay);
      }
    };
    const scheduleReconnect = () => {
      if (closed || reconnectTimer !== null) return;
      const delay = reconnectDelay;
      reconnectDelay = Math.min(reconnectDelay * 2, 20000);
      reconnectTimer = window.setTimeout(() => {
        reconnectTimer = null;
        if (closed) return;
        if (document.visibilityState === "hidden") return;
        connect();
      }, delay);
    };
    const connect = () => {
      if (closed || source || document.visibilityState === "hidden") return;
      if (getStoredToken()) {
        // EventSource cannot attach a bearer header; use API client fallback.
        startFallback(true);
        return;
      }
      const params = new URLSearchParams();
      if (workspace) params.set("workspace", workspace);
      if (watch) params.set("watch", "1");
      const url = `/v1/events/stream${params.toString() ? `?${params.toString()}` : ""}`;
      try {
        source = new EventSource(url);
      } catch {
        startFallback(true);
        scheduleReconnect();
        return;
      }
      source.onopen = () => {
        if (closed) return;
        reconnectDelay = 1000;
        fallbackDelay = fallbackBaseMs;
        clearFallback();
        setConnected(true);
      };
      source.onmessage = (msg) => {
        try {
          const event = JSON.parse(msg.data) as LiveEvent;
          if (event && typeof event.type === "string") onEventRef.current(event);
        } catch {
          // Ignore malformed frames; the next event or fallback reconciles.
        }
      };
      source.onerror = () => {
        if (closed) return;
        stopSource();
        clearReconnect();
        startFallback(true);
        scheduleReconnect();
      };
    };
    const onVisibility = () => {
      if (closed) return;
      if (document.visibilityState === "hidden") {
        stopSource();
        clearReconnect();
        startFallback(false);
      } else {
        clearFallback();
        fallbackDelay = fallbackBaseMs;
        onFallbackRef.current?.();
        connect();
      }
    };

    document.addEventListener("visibilitychange", onVisibility);
    connect();
    if (getStoredToken()) {
      // Keep retrying as a no-op while token auth remains; fallback owns updates.
      scheduleReconnect();
    }
    return () => {
      closed = true;
      document.removeEventListener("visibilitychange", onVisibility);
      clearReconnect();
      clearFallback();
      stopSource();
    };
  }, [workspace, active, watch, fallbackBaseMs, fallbackMaxMs]);

  return connected;
}
