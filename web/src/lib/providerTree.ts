export const PRIMARY_ROUTE_ID = "primary";
export const FREE_ONLY_ENDPOINT = "https://openrouter.ai/api/v1/chat/completions";
export const MAX_PROVIDER_ROUTES = 256;
const PROVIDER_ROUTE_ID_PATTERN = /^[a-z0-9][a-z0-9_-]{0,63}$/;
const MODEL_ID_MAX = 256;
const ENDPOINT_MAX = 2048;
// Ordered by what this deployment has verified: the first two answer with zero
// cost under the data-collection deny policy. The rest are live :free models on
// OpenRouter today; they fail fast when upstream is rate-limited or the account
// privacy policy blocks them, so traversal falls through to the next route.
export const FREE_ONLY_MODELS = [
  "recursive/flint-v1.1:free",
  "~recursive/flint-latest:free",
  "google/gemma-4-31b-it:free",
  "google/gemma-4-26b-a4b-it:free",
  "z-ai/glm-5.3:free",
  "~z-ai/glm-latest:free",
  "nvidia/nemotron-3-ultra-550b-a55b:free",
  "nvidia/nemotron-3.5-lightning:free",
  "prime-intellect/intellect-4:free",
  "particle-ai/particle-1:free",
  "nvidia/nemotron-3.5-super-vl:free",
  "liquid/lfm-3-1.7b:free",
  "nvidia/nemotron-3-nano-omni-30b-a3b-reasoning:free",
] as const;

const FREE_ROUTE_IDS = [
  "free-flint-latest",
  "free-gemma",
  "free-gemma-lite",
  "free-glm",
  "free-glm-latest",
  "free-nemotron",
  "free-nemotron-fast",
  "free-intellect",
  "free-particle",
  "free-nemotron-vl",
  "free-lfm",
  "free-nemotron-omni",
] as const;

const FREE_ROUTE_PARENTS = [
  PRIMARY_ROUTE_ID,
  PRIMARY_ROUTE_ID,
  "free-gemma",
  PRIMARY_ROUTE_ID,
  "free-glm",
  PRIMARY_ROUTE_ID,
  "free-nemotron",
  PRIMARY_ROUTE_ID,
  "free-intellect",
  PRIMARY_ROUTE_ID,
  PRIMARY_ROUTE_ID,
  PRIMARY_ROUTE_ID,
] as const;

export type ProviderRouteCredential = "primary" | "fallback" | "none";

export interface ProviderRoute {
  id: string;
  parentId: string;
  model: string;
  endpoint?: string;
  credential?: ProviderRouteCredential;
}

export interface ProviderSetupFields {
  providerUrl: string;
  providerModel: string;
  providerAllowPrivateHttp: boolean;
  providerFreeOnly: boolean;
  providerRoutes: ProviderRoute[];
  fallbackProviderUrl: string;
}

export interface ProviderTreeSource {
  providerUrl: string;
  providerModel: string;
  fallbackProviderUrl?: string;
  providerRoutes?: ProviderRoute[];
}

export interface ResolvedProviderNode {
  id: string;
  parentId: string | null;
  model: string;
  explicitEndpoint: string;
  explicitCredential?: ProviderRouteCredential;
  endpoint: string;
  inheritedEndpoint: boolean;
  endpointOrigin: string | null;
  credential: ProviderRouteCredential;
  credentialOrigin: string | null;
  inheritedCredential: boolean;
  droppedCredential: boolean;
  depth: number;
  order: number;
  children: ResolvedProviderNode[];
}

export interface ProviderTreeResolution {
  root: ResolvedProviderNode;
  nodes: ResolvedProviderNode[];
  orphanIds: string[];
  cycleIds: string[];
  duplicateIds: string[];
  invalidIdIds: string[];
}

export interface RouteFieldErrors {
  model?: string;
  endpoint?: string;
  credential?: string;
}

export interface ProviderValidation {
  valid: boolean;
  all: string[];
  global: string[];
  root: { url?: string; model?: string };
  routes: Record<string, RouteFieldErrors>;
  fallbackUrl?: string;
}

export function isProviderRouteCredential(value: unknown): value is ProviderRouteCredential {
  return value === "primary" || value === "fallback" || value === "none";
}

export function isFreeModelId(model: string): boolean {
  const value = model.trim();
  return value.length > ":free".length && value.endsWith(":free") && !/\s/.test(value);
}

function hasUnprintableModelChar(model: string): boolean {
  for (let index = 0; index < model.length; index += 1) {
    const code = model.charCodeAt(index);
    if (code <= 0x20 || code === 0x7f) return true;
  }
  return false;
}

function invalidModelText(model: string): boolean {
  return model.length > MODEL_ID_MAX || hasUnprintableModelChar(model);
}

function modelFieldError(model: string, freeOnly: boolean): string | undefined {
  if (!model.trim()) return freeOnly ? "Enter a :free model id." : "Enter a model id.";
  if (invalidModelText(model)) return "Use a model id without spaces or control characters (256 characters max).";
  if (freeOnly && !isFreeModelId(model)) return "Free-only lock accepts :free model ids only.";
  return undefined;
}

export function parseProviderEndpoint(raw: string): URL | null {
  const value = raw.trim();
  if (!value || /\s/.test(value)) return null;
  try {
    const url = new URL(value);
    if (url.protocol !== "https:" && url.protocol !== "http:") return null;
    if (!url.hostname || url.username || url.password || url.search || url.hash) return null;
    return url;
  } catch {
    return null;
  }
}

export function providerEndpointOrigin(raw: string): string | null {
  const value = raw.trim();
  if (!parseProviderEndpoint(value)) return null;
  // Mirror the backend's scheme://host key so an explicit default port stays distinct.
  const authority = /^[a-zA-Z][a-zA-Z0-9+.-]*:\/\/([^/?#]+)/.exec(value)?.[1];
  const scheme = /^([a-zA-Z][a-zA-Z0-9+.-]*):\/\//.exec(value)?.[1];
  return authority && scheme ? `${scheme.toLowerCase()}://${authority.toLowerCase()}` : null;
}

export function credentialKeyOrigin(
  credential: ProviderRouteCredential,
  providerUrl: string,
  fallbackProviderUrl: string,
): string | null {
  if (credential === "none") return null;
  if (credential === "primary") return providerEndpointOrigin(providerUrl);
  const fallback = fallbackProviderUrl.trim();
  return fallback ? providerEndpointOrigin(fallback) : providerEndpointOrigin(providerUrl);
}

export function credentialLabel(credential: ProviderRouteCredential): string {
  if (credential === "primary") return "Primary key";
  if (credential === "fallback") return "Fallback key";
  return "No key";
}

/**
 * Resolves the implicit primary root and every reachable route in DFS pre-order.
 * Sibling order follows the providerRoutes array. Endpoints inherit when blank;
 * credentials inherit only when the resolved origin matches the parent's.
 */
export function resolveProviderTree(source: ProviderTreeSource): ProviderTreeResolution {
  const providerUrl = typeof source.providerUrl === "string" ? source.providerUrl : "";
  const providerModel = typeof source.providerModel === "string" ? source.providerModel : "";
  const fallbackProviderUrl = typeof source.fallbackProviderUrl === "string" ? source.fallbackProviderUrl : "";
  const rawRoutes = Array.isArray(source.providerRoutes) ? source.providerRoutes : [];

  const routeById = new Map<string, ProviderRoute>();
  const childrenByParent = new Map<string, ProviderRoute[]>();
  const duplicateIds: string[] = [];
  const invalidIdIds: string[] = [];
  for (const raw of rawRoutes) {
    const id = typeof raw.id === "string" ? raw.id.trim() : "";
    if (!id || id === PRIMARY_ROUTE_ID || routeById.has(id)) {
      duplicateIds.push(id || "(blank)");
      continue;
    }
    if (!PROVIDER_ROUTE_ID_PATTERN.test(id)) invalidIdIds.push(id);
    const route: ProviderRoute = {
      id,
      parentId: typeof raw.parentId === "string" ? raw.parentId.trim() : "",
      model: typeof raw.model === "string" ? raw.model : "",
      ...(typeof raw.endpoint === "string" ? { endpoint: raw.endpoint } : {}),
      ...(isProviderRouteCredential(raw.credential) ? { credential: raw.credential } : {}),
    };
    routeById.set(id, route);
    const siblings = childrenByParent.get(route.parentId);
    if (siblings) siblings.push(route);
    else childrenByParent.set(route.parentId, [route]);
  }

  const rootEndpoint = providerUrl.trim();
  const root: ResolvedProviderNode = {
    id: PRIMARY_ROUTE_ID,
    parentId: null,
    model: providerModel,
    explicitEndpoint: rootEndpoint,
    endpoint: rootEndpoint,
    inheritedEndpoint: false,
    endpointOrigin: providerEndpointOrigin(rootEndpoint),
    credential: "primary",
    credentialOrigin: providerEndpointOrigin(rootEndpoint),
    inheritedCredential: false,
    droppedCredential: false,
    depth: 0,
    order: 1,
    children: [],
  };
  const nodes: ResolvedProviderNode[] = [root];
  const visited = new Set<string>([PRIMARY_ROUTE_ID]);

  const visit = (parent: ResolvedProviderNode) => {
    for (const route of childrenByParent.get(parent.id) ?? []) {
      if (visited.has(route.id)) continue;
      visited.add(route.id);
      const explicitEndpoint = (route.endpoint ?? "").trim();
      const endpoint = explicitEndpoint || parent.endpoint;
      const endpointOrigin = providerEndpointOrigin(endpoint);
      const explicitCredential = isProviderRouteCredential(route.credential) ? route.credential : undefined;
      let credential: ProviderRouteCredential;
      let credentialOrigin: string | null;
      let inheritedCredential = false;
      let droppedCredential = false;

      if (explicitCredential) {
        credential = explicitCredential;
        credentialOrigin = credentialKeyOrigin(explicitCredential, providerUrl, fallbackProviderUrl);
      } else if (
        parent.credential !== "none" &&
        endpointOrigin !== null &&
        parent.endpointOrigin !== null &&
        endpointOrigin === parent.endpointOrigin
      ) {
        credential = parent.credential;
        credentialOrigin = parent.credentialOrigin;
        inheritedCredential = true;
      } else {
        credential = "none";
        credentialOrigin = null;
        inheritedCredential = true;
        droppedCredential = parent.credential !== "none";
      }

      const node: ResolvedProviderNode = {
        id: route.id,
        parentId: parent.id,
        model: route.model,
        explicitEndpoint,
        ...(explicitCredential ? { explicitCredential } : {}),
        endpoint,
        inheritedEndpoint: explicitEndpoint === "",
        endpointOrigin,
        credential,
        credentialOrigin,
        inheritedCredential,
        droppedCredential,
        depth: parent.depth + 1,
        order: nodes.length + 1,
        children: [],
      };
      nodes.push(node);
      parent.children.push(node);
      visit(node);
    }
  };
  visit(root);

  const orphanIds: string[] = [];
  const cycleIds: string[] = [];
  for (const route of routeById.values()) {
    if (visited.has(route.id)) continue;
    const chain = new Set<string>();
    let current: ProviderRoute | undefined = route;
    let cyclic = false;
    while (current && !visited.has(current.id)) {
      if (chain.has(current.id)) {
        cyclic = true;
        break;
      }
      chain.add(current.id);
      if (current.parentId === PRIMARY_ROUTE_ID) break;
      current = routeById.get(current.parentId);
    }
    if (cyclic) cycleIds.push(route.id);
    else orphanIds.push(route.id);
  }

  return { root, nodes, orphanIds, cycleIds, duplicateIds, invalidIdIds };
}

function buildChildrenIndex(routes: ProviderRoute[]): {
  children: Map<string, ProviderRoute[]>;
  unique: ProviderRoute[];
} {
  const children = new Map<string, ProviderRoute[]>();
  const seen = new Set<string>([PRIMARY_ROUTE_ID]);
  const unique: ProviderRoute[] = [];
  for (const route of routes) {
    const id = (route.id ?? "").trim();
    if (!id || seen.has(id)) continue;
    seen.add(id);
    const clean: ProviderRoute = {
      ...route,
      id,
      parentId: (route.parentId ?? "").trim(),
      model: route.model ?? "",
    };
    unique.push(clean);
    const siblings = children.get(clean.parentId);
    if (siblings) siblings.push(clean);
    else children.set(clean.parentId, [clean]);
  }
  return { children, unique };
}

function flattenChildren(children: Map<string, ProviderRoute[]>): ProviderRoute[] {
  const ordered: ProviderRoute[] = [];
  const seen = new Set<string>();
  const walk = (parentId: string) => {
    for (const route of children.get(parentId) ?? []) {
      if (seen.has(route.id)) continue;
      seen.add(route.id);
      ordered.push(route);
      walk(route.id);
    }
  };
  walk(PRIMARY_ROUTE_ID);
  return ordered;
}

/** Pre-order DFS array with orphaned tail records preserved for repair. */
export function canonicalizeRoutes(routes: ProviderRoute[]): ProviderRoute[] {
  const { children, unique } = buildChildrenIndex(routes);
  const ordered = flattenChildren(children);
  const reached = new Set(ordered.map((route) => route.id));
  return [...ordered, ...unique.filter((route) => !reached.has(route.id))];
}

export function nextRouteId(routes: ProviderRoute[]): string {
  const used = new Set(routes.map((route) => route.id.trim()));
  used.add(PRIMARY_ROUTE_ID);
  let index = 1;
  while (used.has(`route-${index}`)) index += 1;
  return `route-${index}`;
}

export function addChildRoute(routes: ProviderRoute[], parentId: string, newRoute: ProviderRoute): ProviderRoute[] {
  return canonicalizeRoutes([...routes, { ...newRoute, parentId }]);
}

export function routeSubtreeIds(routes: ProviderRoute[], id: string): string[] {
  if (id === PRIMARY_ROUTE_ID) return [PRIMARY_ROUTE_ID];
  const { children } = buildChildrenIndex(routes);
  const ids: string[] = [];
  const seen = new Set<string>();
  const walk = (current: string) => {
    if (seen.has(current)) return;
    seen.add(current);
    ids.push(current);
    for (const child of children.get(current) ?? []) walk(child.id);
  };
  walk(id);
  return ids;
}

export function removeRouteBranch(routes: ProviderRoute[], id: string): ProviderRoute[] {
  if (id === PRIMARY_ROUTE_ID) return canonicalizeRoutes(routes);
  const drop = new Set(routeSubtreeIds(routes, id));
  return canonicalizeRoutes(routes.filter((route) => !drop.has(route.id)));
}

export function reparentRoute(routes: ProviderRoute[], id: string, newParentId: string): ProviderRoute[] {
  if (id === PRIMARY_ROUTE_ID) return canonicalizeRoutes(routes);
  const canonical = canonicalizeRoutes(routes);
  const movingIds = new Set(routeSubtreeIds(canonical, id));
  if (movingIds.size === 0 || newParentId === id || movingIds.has(newParentId)) return canonical;
  if (newParentId !== PRIMARY_ROUTE_ID && !canonical.some((route) => route.id === newParentId)) return canonical;
  const moving = canonical.filter((route) => movingIds.has(route.id));
  if (moving.length === 0 || moving[0]?.id !== id) return canonical;
  const rest = canonical.filter((route) => !movingIds.has(route.id));
  const block = moving.map((route, index) => (index === 0 ? { ...route, parentId: newParentId } : route));
  return canonicalizeRoutes([...rest, ...block]);
}

export function siblingState(
  routes: ProviderRoute[],
  id: string,
): { index: number; count: number; canMoveUp: boolean; canMoveDown: boolean } {
  const canonical = canonicalizeRoutes(routes);
  const { children } = buildChildrenIndex(canonical);
  for (const siblings of children.values()) {
    const index = siblings.findIndex((route) => route.id === id);
    if (index >= 0) {
      return {
        index,
        count: siblings.length,
        canMoveUp: index > 0,
        canMoveDown: index < siblings.length - 1,
      };
    }
  }
  return { index: -1, count: 0, canMoveUp: false, canMoveDown: false };
}

/** Moves a route one slot among its own siblings only; nested subtrees travel with it. */
export function reorderSiblingRoute(routes: ProviderRoute[], id: string, delta: -1 | 1): ProviderRoute[] {
  const canonical = canonicalizeRoutes(routes);
  if (id === PRIMARY_ROUTE_ID) return canonical;
  const { children } = buildChildrenIndex(canonical);
  for (const [parentId, siblings] of children) {
    const index = siblings.findIndex((route) => route.id === id);
    if (index < 0) continue;
    const target = index + delta;
    if (target < 0 || target >= siblings.length) return canonical;
    const reordered = [...siblings];
    const [moved] = reordered.splice(index, 1);
    if (!moved) return canonical;
    reordered.splice(target, 0, moved);
    children.set(parentId, reordered);
    return flattenChildren(children);
  }
  return canonical;
}

export function routesFromLegacyFallbacks(cfg: {
  fallbackModels?: string[];
  fallbackProviderUrl?: string;
  fallbackProviderApiKeySet?: boolean;
}): ProviderRoute[] {
  const endpoint = (cfg.fallbackProviderUrl ?? "").trim();
  const models = (cfg.fallbackModels ?? []).map((model) => model.trim()).filter(Boolean);
  return models.map((model, index) => {
    const route: ProviderRoute = { id: `fallback-${index + 1}`, parentId: PRIMARY_ROUTE_ID, model };
    if (endpoint) route.endpoint = endpoint;
    if (cfg.fallbackProviderApiKeySet) route.credential = "fallback";
    return route;
  });
}

/**
 * Preset tree: primary is the first free model; the rest attach under primary
 * as shallow branches so DFS visits them in FREE_ONLY_MODELS order without a
 * deep indentation ladder.
 */
export function freePresetRoutes(): ProviderRoute[] {
  return FREE_ONLY_MODELS.slice(1).map((model, index) => ({
    id: FREE_ROUTE_IDS[index] ?? `free-${index + 1}`,
    parentId: FREE_ROUTE_PARENTS[index] ?? PRIMARY_ROUTE_ID,
    model,
  }));
}

export function normalizeLoadedRoutes(routes: ProviderRoute[]): ProviderRoute[] {
  return routes.map((rawRoute) => {
    const route: ProviderRoute = {
      id: typeof rawRoute.id === "string" ? rawRoute.id.trim() : "",
      parentId: typeof rawRoute.parentId === "string" ? rawRoute.parentId.trim() : "",
      model: typeof rawRoute.model === "string" ? rawRoute.model : "",
    };
    if (typeof rawRoute.endpoint === "string" && rawRoute.endpoint.trim()) route.endpoint = rawRoute.endpoint;
    if (isProviderRouteCredential(rawRoute.credential)) route.credential = rawRoute.credential;
    return route;
  });
}

export function prepareRoutesForWire(routes: ProviderRoute[]): ProviderRoute[] {
  return canonicalizeRoutes(routes).map((route) => {
    const wire: ProviderRoute = {
      id: route.id.trim(),
      parentId: route.parentId.trim(),
      model: route.model.trim(),
    };
    const endpoint = (route.endpoint ?? "").trim();
    if (endpoint) wire.endpoint = endpoint;
    if (isProviderRouteCredential(route.credential)) wire.credential = route.credential;
    return wire;
  });
}

export function validateProviderSetup(source: ProviderTreeSource & { providerFreeOnly?: boolean }): ProviderValidation {
  const resolution = resolveProviderTree(source);
  const freeOnly = Boolean(source.providerFreeOnly);
  const routes = Array.isArray(source.providerRoutes) ? source.providerRoutes : [];
  const rootUrl = (source.providerUrl ?? "").trim();
  const rootModel = (source.providerModel ?? "").trim();
  const fallbackUrl = (source.fallbackProviderUrl ?? "").trim();
  const errors: ProviderValidation = {
    valid: true,
    all: [],
    global: [],
    root: {},
    routes: {},
  };

  const addAll = (message: string) => errors.all.push(message);
  const routeError = (id: string, field: keyof RouteFieldErrors, message: string) => {
    const current = (errors.routes[id] ??= {});
    if (current[field]) return;
    current[field] = message;
    addAll(message);
  };

  const hasProviderShape = Boolean(rootUrl || rootModel || freeOnly || routes.length > 0);
  if (hasProviderShape) {
    if (!rootUrl) {
      errors.root.url = freeOnly
        ? `Free-only lock requires ${FREE_ONLY_ENDPOINT} exactly.`
        : "Primary endpoint is required.";
    } else if (freeOnly && rootUrl !== FREE_ONLY_ENDPOINT) {
      errors.root.url = `Free-only lock requires ${FREE_ONLY_ENDPOINT} exactly.`;
    } else if (rootUrl.length > ENDPOINT_MAX) {
      errors.root.url = `Endpoint is too long (${ENDPOINT_MAX} characters max).`;
    } else if (!parseProviderEndpoint(rootUrl)) {
      errors.root.url = "Enter a full http(s) URL without query, fragment, or credentials.";
    }
    if (errors.root.url) addAll(errors.root.url);

    const rootModelError = modelFieldError(source.providerModel ?? "", freeOnly);
    if (rootModelError) {
      errors.root.model = !(source.providerModel ?? "").trim()
        ? freeOnly
          ? "Enter a :free model id for the primary route."
          : "Primary model is required."
        : rootModelError;
      addAll(errors.root.model);
    }
  }

  if (fallbackUrl) {
    if (freeOnly && fallbackUrl !== FREE_ONLY_ENDPOINT) {
      errors.fallbackUrl = `Free-only lock requires ${FREE_ONLY_ENDPOINT} or a blank fallback URL.`;
    } else if (fallbackUrl.length > ENDPOINT_MAX) {
      errors.fallbackUrl = `Endpoint is too long (${ENDPOINT_MAX} characters max).`;
    } else if (!parseProviderEndpoint(fallbackUrl)) {
      errors.fallbackUrl = "Enter a full http(s) URL, or leave blank to reuse the primary endpoint.";
    }
    if (errors.fallbackUrl) addAll(errors.fallbackUrl);
  }

  if (routes.length > MAX_PROVIDER_ROUTES) {
    errors.global.push(`Provider routes are limited to ${MAX_PROVIDER_ROUTES} entries (currently ${routes.length}).`);
  }
  if (resolution.duplicateIds.length > 0) {
    errors.global.push(
      `Route ids must be unique and cannot use "primary" or be blank (duplicate or reserved: ${resolution.duplicateIds.join(", ")}).`,
    );
  }
  if (resolution.invalidIdIds.length > 0) {
    errors.global.push(
      `Route ids must match ^[a-z0-9][a-z0-9_-]{0,63}$ (invalid: ${resolution.invalidIdIds.join(", ")}).`,
    );
  }
  if (resolution.orphanIds.length > 0) {
    errors.global.push(
      `Unreachable route${resolution.orphanIds.length === 1 ? "" : "s"} with a missing parent: ${resolution.orphanIds.join(", ")}. Reattach or remove before saving.`,
    );
  }
  if (resolution.cycleIds.length > 0) {
    errors.global.push(
      `Route cycle detected: ${resolution.cycleIds.join(", ")}. Every route must lead back to primary.`,
    );
  }
  for (const message of errors.global) addAll(message);

  for (const node of resolution.nodes.slice(1)) {
    const modelProblem = modelFieldError(node.model, freeOnly);
    if (modelProblem) routeError(node.id, "model", modelProblem);

    if (node.explicitEndpoint) {
      if (freeOnly && node.explicitEndpoint !== FREE_ONLY_ENDPOINT) {
        routeError(
          node.id,
          "endpoint",
          `Free-only lock requires ${FREE_ONLY_ENDPOINT} exactly, or leave blank to inherit it.`,
        );
      } else if (node.explicitEndpoint.length > ENDPOINT_MAX) {
        routeError(node.id, "endpoint", `Endpoint is too long (${ENDPOINT_MAX} characters max).`);
      } else if (!parseProviderEndpoint(node.explicitEndpoint)) {
        routeError(node.id, "endpoint", "Enter a full http(s) URL, or leave blank to inherit the parent endpoint.");
      }
    }

    const explicit = node.explicitCredential;
    if (explicit && explicit !== "none" && node.endpointOrigin) {
      const keyOrigin = credentialKeyOrigin(explicit, rootUrl, fallbackUrl);
      if (!keyOrigin) {
        routeError(
          node.id,
          "credential",
          `The ${explicit} key has no valid origin. Fix its endpoint or choose No key.`,
        );
      } else if (keyOrigin !== node.endpointOrigin) {
        routeError(
          node.id,
          "credential",
          `The ${explicit} key belongs to ${keyOrigin}; choose No key or an endpoint on that origin.`,
        );
      }
    }
  }

  errors.valid = errors.all.length === 0;
  return errors;
}
