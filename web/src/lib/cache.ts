// Lightweight in-memory SWR cache invalidated on SSE workspace events (R50-16).

interface CacheEntry<T> {
  value: T;
  updatedAt: number;
}

const cache = new Map<string, CacheEntry<unknown>>();
const DEFAULT_TTL_MS = 30_000;

export function getCached<T>(key: string, maxAgeMs = DEFAULT_TTL_MS): T | undefined {
  const entry = cache.get(key);
  if (!entry) return undefined;
  if (Date.now() - entry.updatedAt > maxAgeMs) return undefined;
  return entry.value as T;
}

export function setCached<T>(key: string, value: T): T {
  cache.set(key, { value, updatedAt: Date.now() });
  return value;
}

export function invalidateCache(prefix?: string): void {
  if (!prefix) {
    cache.clear();
    return;
  }
  for (const key of cache.keys()) {
    if (key.startsWith(prefix)) cache.delete(key);
  }
}
