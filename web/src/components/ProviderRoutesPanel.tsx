import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  AlertCircle,
  ArrowDown,
  ArrowUp,
  GitBranch,
  Info,
  KeyRound,
  Lock,
  LockOpen,
  Play,
  Plus,
  RotateCcw,
  Square,
  Trash2,
} from "lucide-react";
import { PanelHead } from "@/components/Page";
import { SecretLabel } from "@/components/SecretLabel";
import { Button } from "@/components/ui/button";
import { Input, Label, SelectField } from "@/components/ui/primitives";
import {
  FREE_ONLY_ENDPOINT,
  FREE_ONLY_MODELS,
  PRIMARY_ROUTE_ID,
  addChildRoute,
  canonicalizeRoutes,
  credentialLabel,
  freePresetRoutes,
  isProviderRouteCredential,
  nextRouteId,
  removeRouteBranch,
  reorderSiblingRoute,
  reparentRoute,
  resolveProviderTree,
  routeSubtreeIds,
  siblingState,
  type ProviderRoute,
  type ProviderSetupFields,
  type ProviderValidation,
  type ResolvedProviderNode,
} from "@/lib/providerTree";
import { cn } from "@/lib/utils";

const QUICK_FILL_PRESETS = [
  {
    id: "ollama",
    label: "Ollama",
    url: "http://127.0.0.1:11434/v1/chat/completions",
    model: "qwen2.5-coder:32b",
  },
  {
    id: "vllm",
    label: "vLLM",
    url: "http://127.0.0.1:8000/v1/chat/completions",
    model: "Qwen/Qwen2.5-Coder-32B-Instruct",
  },
  {
    id: "openrouter",
    label: "OpenRouter",
    url: "https://openrouter.ai/api/v1/chat/completions",
    model: "openrouter/auto",
  },
] as const;

// Keep the whole walkthrough near five seconds whether the tree has four routes or thirteen.
function simulationStepMs(routeCount: number): number {
  const steps = Math.max(1, routeCount - 1);
  return Math.max(140, Math.min(850, Math.round(4800 / steps)));
}

type TraceState = "planned" | "queued" | "active" | "fellThrough" | "last";
type ProviderSecretField = "providerApiKey" | "fallbackProviderApiKey";

interface SimState {
  key: string;
  index: number | null;
  playing: boolean;
  complete: boolean;
}

const IDLE_SIM: SimState = { key: "", index: null, playing: false, complete: false };

interface ProviderRoutesPanelProps {
  fields: ProviderSetupFields;
  providerApiKeySet: boolean;
  fallbackProviderApiKeySet: boolean;
  providerApiKey: string;
  fallbackProviderApiKey: string;
  clearProviderApiKey: boolean;
  clearFallbackProviderApiKey: boolean;
  validation: ProviderValidation;
  legacyConverted: boolean;
  onFieldsChange: (patch: Partial<ProviderSetupFields>) => void;
  onSecretChange: (field: ProviderSecretField, value: string) => void;
  onToggleClear: (field: ProviderSecretField) => void;
}

function usePrefersReducedMotion(): boolean {
  const [reduced, setReduced] = useState(
    () => typeof window !== "undefined" && window.matchMedia("(prefers-reduced-motion: reduce)").matches,
  );
  useEffect(() => {
    const media = window.matchMedia("(prefers-reduced-motion: reduce)");
    const update = () => setReduced(media.matches);
    update();
    media.addEventListener("change", update);
    return () => media.removeEventListener("change", update);
  }, []);
  return reduced;
}

function routeTitle(node: ResolvedProviderNode): string {
  const model = node.model.trim();
  if (model) return model;
  return node.id === PRIMARY_ROUTE_ID ? "Primary route" : "Untitled route";
}

function traceStateLabel(state: TraceState): string {
  if (state === "planned") return "In order";
  if (state === "queued") return "Waiting";
  if (state === "active") return "Simulated attempt";
  if (state === "fellThrough") return "Fell through (simulated)";
  return "Last route";
}

function nodeTraceDetail(node: ResolvedProviderNode): string {
  const endpoint = node.endpointOrigin
    ? `${node.inheritedEndpoint ? "Inherits" : "Direct"} ${node.endpointOrigin}`
    : "Endpoint missing or invalid";
  let key: string;
  if (node.credential === "none") {
    key = node.droppedCredential ? "no key, parent key stays on its origin" : "no key";
  } else {
    key = `${credentialLabel(node.credential).toLowerCase()}${node.inheritedCredential ? " inherited" : ""}`;
  }
  return `${endpoint}; ${key}`;
}

export function ProviderRoutesPanel({
  fields,
  providerApiKeySet,
  fallbackProviderApiKeySet,
  providerApiKey,
  fallbackProviderApiKey,
  clearProviderApiKey,
  clearFallbackProviderApiKey,
  validation,
  legacyConverted,
  onFieldsChange,
  onSecretChange,
  onToggleClear,
}: ProviderRoutesPanelProps): React.ReactElement {
  const [sim, setSim] = useState<SimState>(IDLE_SIM);
  const [confirmRemoveId, setConfirmRemoveId] = useState<string | null>(null);
  const [addedId, setAddedId] = useState<string | null>(null);
  const [announcement, setAnnouncement] = useState("");
  const [focusRequest, setFocusRequest] = useState<{ id: string; action: string; nonce: number } | null>(null);
  const focusNonce = useRef(0);
  const reducedMotion = usePrefersReducedMotion();
  const announce = useCallback((message: string) => setAnnouncement(message), []);

  const routes = fields.providerRoutes;
  const freeOnly = fields.providerFreeOnly;

  const resolved = useMemo(
    () =>
      resolveProviderTree({
        providerUrl: fields.providerUrl,
        providerModel: fields.providerModel,
        fallbackProviderUrl: fields.fallbackProviderUrl,
        providerRoutes: routes,
      }),
    [fields.providerUrl, fields.providerModel, fields.fallbackProviderUrl, routes],
  );
  const order = resolved.nodes;
  const root = resolved.root;
  const orderIndex = useMemo(() => new Map(order.map((node, index) => [node.id, index])), [order]);
  const routeById = useMemo(() => {
    const map = new Map<string, ProviderRoute>();
    for (const route of routes) {
      const id = typeof route.id === "string" ? route.id.trim() : "";
      if (id && !map.has(id)) map.set(id, route);
    }
    return map;
  }, [routes]);

  const simKey = useMemo(
    () =>
      JSON.stringify({
        freeOnly,
        fallbackUrl: fields.fallbackProviderUrl,
        nodes: order.map((node) => [
          node.id,
          node.order,
          node.model,
          node.endpoint,
          node.credential,
          node.credentialOrigin,
        ]),
      }),
    [freeOnly, fields.fallbackProviderUrl, order],
  );
  const activeSim = sim.key === simKey ? sim : IDLE_SIM;

  useEffect(() => {
    setSim((previous) => (previous.key === simKey ? previous : IDLE_SIM));
  }, [simKey]);

  useEffect(() => {
    if (!reducedMotion) return;
    setSim((previous) => (previous.playing ? IDLE_SIM : previous));
  }, [reducedMotion]);

  useEffect(() => {
    if (!activeSim.playing || activeSim.index === null) return;
    if (activeSim.index >= order.length - 1) {
      setSim((previous) =>
        previous.key === simKey && previous.playing ? { ...previous, playing: false, complete: true } : previous,
      );
      return;
    }
    const timer = window.setTimeout(() => {
      setSim((previous) => {
        if (previous.key !== simKey || !previous.playing || previous.index === null) return previous;
        const nextIndex = Math.min(previous.index + 1, order.length - 1);
        const last = nextIndex >= order.length - 1;
        return { key: simKey, index: nextIndex, playing: !last, complete: last };
      });
    }, simulationStepMs(order.length));
    return () => window.clearTimeout(timer);
  }, [activeSim.playing, activeSim.index, simKey, order.length]);

  useEffect(() => {
    if (activeSim.key !== simKey || activeSim.index === null) return;
    const node = order[activeSim.index];
    if (!node) return;
    const label = routeTitle(node);
    if (activeSim.complete) {
      announce(`Offline simulation complete. Last route is ${label}. No requests were sent.`);
    } else if (activeSim.playing) {
      announce(`Offline simulation step ${activeSim.index + 1} of ${order.length}: ${label}.`);
    }
  }, [activeSim.key, activeSim.index, activeSim.playing, activeSim.complete, simKey, order, announce]);

  useEffect(() => {
    if (!focusRequest) return;
    const controls = Array.from(document.querySelectorAll<HTMLElement>("[data-route-focus]"));
    const exact = `${focusRequest.id}:${focusRequest.action}`;
    const enabled = (element: HTMLElement) => !element.hasAttribute("disabled");
    let target = controls.find((element) => element.dataset.routeFocus === exact && enabled(element));
    if (!target && (focusRequest.action === "up" || focusRequest.action === "down")) {
      const other = focusRequest.action === "up" ? "down" : "up";
      target = controls.find(
        (element) => element.dataset.routeFocus === `${focusRequest.id}:${other}` && enabled(element),
      );
    }
    target?.focus();
    setFocusRequest(null);
  }, [focusRequest, routes, confirmRemoveId]);

  const requestFocus = (id: string, action: string) => {
    focusNonce.current += 1;
    setFocusRequest({ id, action, nonce: focusNonce.current });
  };

  const modelCount = routes.length > 0 || fields.providerModel.trim() || fields.providerUrl.trim() ? order.length : 0;
  const fallbackCount = Math.max(0, order.length - 1);
  const deepestDepth = order.reduce((max, node) => Math.max(max, node.depth), 0);

  let simBlocker = "";
  if (!validation.valid) {
    simBlocker = "Fix the highlighted provider fields to run the simulation.";
  } else if (!root.endpoint.trim() || !root.model.trim()) {
    simBlocker = "Add a primary endpoint and model, or apply the free preset, to run the simulation.";
  }

  const traceState = (index: number): TraceState => {
    if (activeSim.index === null) return "planned";
    if (index < activeSim.index) return "fellThrough";
    if (index === activeSim.index) return activeSim.complete ? "last" : "active";
    return "queued";
  };

  const cardSimState = (id: string): "active" | "passed" | "pending" | undefined => {
    if (activeSim.index === null) return undefined;
    const index = orderIndex.get(id);
    if (index === undefined) return undefined;
    if (index < activeSim.index) return "passed";
    if (index === activeSim.index) return "active";
    return "pending";
  };

  const runSimulation = () => {
    if (activeSim.playing) {
      setSim(IDLE_SIM);
      announce("Offline simulation stopped.");
      return;
    }
    if (simBlocker || order.length === 0) return;
    setConfirmRemoveId(null);
    if (reducedMotion || order.length === 1) {
      setSim({ key: simKey, index: order.length - 1, playing: false, complete: true });
      return;
    }
    setSim({ key: simKey, index: 0, playing: true, complete: false });
  };

  const patchRoute = (id: string, patch: Partial<ProviderRoute>) => {
    onFieldsChange({
      providerRoutes: routes.map((route) => (route.id.trim() === id ? { ...route, ...patch } : route)),
    });
  };

  const addChild = (parent: ResolvedProviderNode) => {
    const id = nextRouteId(routes);
    const newRoute: ProviderRoute = { id, parentId: parent.id, model: "" };
    onFieldsChange({ providerRoutes: addChildRoute(routes, parent.id, newRoute) });
    setConfirmRemoveId(null);
    setAddedId(id);
    announce(
      `Added a child route under ${parent.id === PRIMARY_ROUTE_ID ? "the primary route" : routeTitle(parent)}. Enter a model id.`,
    );
    requestFocus(id, "model");
  };

  const moveSibling = (node: ResolvedProviderNode, delta: -1 | 1) => {
    if (node.id === PRIMARY_ROUTE_ID) return;
    const position = siblingState(routes, node.id);
    if (delta < 0 ? !position.canMoveUp : !position.canMoveDown) return;
    const title = routeTitle(node);
    onFieldsChange({ providerRoutes: reorderSiblingRoute(routes, node.id, delta) });
    setConfirmRemoveId(null);
    announce(`Moved ${title} ${delta < 0 ? "up" : "down"} among its siblings.`);
    requestFocus(node.id, delta < 0 ? "up" : "down");
  };

  const reparentBranch = (node: ResolvedProviderNode, newParentId: string) => {
    if (node.id === PRIMARY_ROUTE_ID || newParentId === (node.parentId ?? PRIMARY_ROUTE_ID)) return;
    const next = reparentRoute(routes, node.id, newParentId);
    const moved = next.find((route) => route.id.trim() === node.id);
    if (!moved || moved.parentId !== newParentId) return;
    const title = routeTitle(node);
    const parentName =
      newParentId === PRIMARY_ROUTE_ID
        ? "the primary route"
        : routeById.get(newParentId)?.model.trim() || "the selected route";
    onFieldsChange({ providerRoutes: next });
    setConfirmRemoveId(null);
    announce(`Moved ${title} under ${parentName}.`);
    requestFocus(node.id, "parent");
  };

  const removeNode = (node: ResolvedProviderNode) => {
    if (node.id === PRIMARY_ROUTE_ID) return;
    const title = routeTitle(node);
    const nestedCount = Math.max(0, routeSubtreeIds(routes, node.id).length - 1);
    const parentId = node.parentId ?? PRIMARY_ROUTE_ID;
    onFieldsChange({ providerRoutes: removeRouteBranch(routes, node.id) });
    setConfirmRemoveId(null);
    setAddedId((current) => (current === node.id ? null : current));
    announce(
      `Removed ${title}${nestedCount > 0 ? ` and ${nestedCount} nested route${nestedCount === 1 ? "" : "s"}` : ""}.`,
    );
    requestFocus(parentId, "add");
  };

  const requestRemove = (node: ResolvedProviderNode) => {
    if (node.id === PRIMARY_ROUTE_ID) return;
    const nestedCount = Math.max(0, routeSubtreeIds(routes, node.id).length - 1);
    if (nestedCount === 0) {
      removeNode(node);
      return;
    }
    setConfirmRemoveId(node.id);
    announce(`Confirm removing ${routeTitle(node)} and its nested routes.`);
    requestFocus(node.id, "confirm-remove");
  };

  const cancelRemove = (node: ResolvedProviderNode) => {
    setConfirmRemoveId(null);
    requestFocus(node.id, "remove");
  };

  const repairTree = () => {
    const reachable = new Set(order.map((node) => node.id));
    const seen = new Set<string>();
    const kept = routes.filter((route) => {
      const id = route.id.trim();
      if (!id || id === PRIMARY_ROUTE_ID || !reachable.has(id) || seen.has(id)) return false;
      seen.add(id);
      return true;
    });
    onFieldsChange({ providerRoutes: canonicalizeRoutes(kept) });
    setConfirmRemoveId(null);
    announce("Removed routes that were not attached to the primary tree.");
  };

  const applyProviderPreset = (preset: (typeof QUICK_FILL_PRESETS)[number]) => {
    onFieldsChange({ providerUrl: preset.url, providerModel: preset.model });
    setConfirmRemoveId(null);
    announce(`${preset.label} values filled in. Save to persist them.`);
  };

  const applyFreePreset = () => {
    onFieldsChange({
      providerUrl: FREE_ONLY_ENDPOINT,
      providerModel: FREE_ONLY_MODELS[0],
      providerFreeOnly: true,
      providerRoutes: freePresetRoutes(),
      fallbackProviderUrl: "",
    });
    setConfirmRemoveId(null);
    setAddedId(null);
    announce("Free-only OpenRouter preset applied to the draft. Save to persist it.");
  };

  const onFreeLockChange = (checked: boolean) => {
    onFieldsChange({ providerFreeOnly: checked });
    setConfirmRemoveId(null);
    announce(
      checked
        ? "Free-only lock on. Only the exact OpenRouter endpoint and :free model ids are allowed."
        : "Free-only lock off. Other endpoints and models are allowed.",
    );
  };

  const handleBranchKeys = (event: React.KeyboardEvent<HTMLElement>, node: ResolvedProviderNode) => {
    if (node.id === PRIMARY_ROUTE_ID || !event.altKey) return;
    if (event.key !== "ArrowUp" && event.key !== "ArrowDown") return;
    if (
      event.target instanceof HTMLInputElement ||
      event.target instanceof HTMLTextAreaElement ||
      event.target instanceof HTMLSelectElement
    ) {
      return;
    }
    event.preventDefault();
    moveSibling(node, event.key === "ArrowUp" ? -1 : 1);
  };

  const handlePanelKeyDown = (event: React.KeyboardEvent<HTMLElement>) => {
    if (event.key !== "Escape") return;
    if (activeSim.index !== null) {
      setSim(IDLE_SIM);
      announce("Offline simulation reset.");
    }
    if (confirmRemoveId) {
      const cancelledId = confirmRemoveId;
      setConfirmRemoveId(null);
      requestFocus(cancelledId, "remove");
    }
  };

  const parentOptions = (node: ResolvedProviderNode): ResolvedProviderNode[] => {
    const blocked = new Set(routeSubtreeIds(routes, node.id));
    return order.filter((candidate) => candidate.id === PRIMARY_ROUTE_ID || !blocked.has(candidate.id));
  };

  const parentOptionLabel = (candidate: ResolvedProviderNode) =>
    candidate.id === PRIMARY_ROUTE_ID ? "Primary route" : `#${candidate.order} ${routeTitle(candidate)}`;

  const renderCard = (node: ResolvedProviderNode): React.ReactElement => {
    const isRoot = node.id === PRIMARY_ROUTE_ID;
    const rawRoute = routeById.get(node.id);
    const child: ProviderRoute | null = isRoot
      ? null
      : (rawRoute ?? {
          id: node.id,
          parentId: node.parentId ?? PRIMARY_ROUTE_ID,
          model: node.model,
          endpoint: node.explicitEndpoint,
          ...(node.explicitCredential ? { credential: node.explicitCredential } : {}),
        });
    const childErrors = isRoot ? {} : (validation.routes[node.id] ?? {});
    const title = isRoot ? "Primary route" : routeTitle(node);
    const simState = cardSimState(node.id);
    const fieldBase = isRoot ? "setup" : `provider-route-${node.order}`;
    const siblings = isRoot
      ? { index: 0, count: 0, canMoveUp: false, canMoveDown: false }
      : siblingState(routes, node.id);
    const nestedCount = !isRoot && child ? Math.max(0, routeSubtreeIds(routes, node.id).length - 1) : 0;

    return (
      <article
        key={isRoot ? "primary" : node.id}
        className={cn(
          "provider-route",
          isRoot && "provider-route-root",
          !isRoot && addedId === node.id && "provider-route-enter",
        )}
        data-testid={isRoot ? "setup-route-primary" : `setup-route-${node.id}`}
        data-sim-state={simState}
        onKeyDown={(event) => handleBranchKeys(event, node)}
        onAnimationEnd={
          isRoot
            ? undefined
            : (event) => {
                if (event.target !== event.currentTarget) return;
                setAddedId((current) => (current === node.id ? null : current));
              }
        }
      >
        <header className="provider-route-head">
          <div className="flex min-w-0 items-start gap-2.5">
            <span className="provider-order" aria-hidden="true">
              {node.order}
            </span>
            <div className="min-w-0">
              <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                <h4 className="break-all text-[13.5px] font-semibold leading-snug text-ink">{title}</h4>
                {simState === "active" ? (
                  <span className="provider-sim-flag" data-testid={`setup-route-sim-${node.id}`}>
                    {activeSim.complete ? "Last route in simulation" : "Simulated step"}
                  </span>
                ) : null}
              </div>
              <p className="mt-0.5 text-[11.5px] leading-snug text-ink-subtle">
                {isRoot
                  ? "Tried first. Stored as providerUrl and providerModel; id primary."
                  : `${node.depth === 1 ? "Top-level fallback" : "Nested fallback"}. Blank fields inherit.`}
              </p>
            </div>
          </div>
          <div className="provider-actions">
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={() => addChild(node)}
              data-testid={isRoot ? "setup-route-add-primary" : `setup-route-add-${node.id}`}
              data-route-focus={`${node.id}:add`}
              aria-label={isRoot ? "Add fallback route under primary" : `Add child route under ${title}`}
            >
              <Plus className="size-3.5" aria-hidden />
              {isRoot ? "Add fallback" : "Add child"}
            </Button>
            {!isRoot ? (
              <>
                <Button
                  type="button"
                  variant="outline"
                  size="icon"
                  className="size-8 max-sm:size-10"
                  disabled={!siblings.canMoveUp}
                  onClick={() => moveSibling(node, -1)}
                  data-testid={`setup-route-up-${node.id}`}
                  data-route-focus={`${node.id}:up`}
                  aria-label={`Move ${title} up among its siblings`}
                  title="Move up among siblings"
                >
                  <ArrowUp className="size-3.5" aria-hidden />
                </Button>
                <Button
                  type="button"
                  variant="outline"
                  size="icon"
                  className="size-8 max-sm:size-10"
                  disabled={!siblings.canMoveDown}
                  onClick={() => moveSibling(node, 1)}
                  data-testid={`setup-route-down-${node.id}`}
                  data-route-focus={`${node.id}:down`}
                  aria-label={`Move ${title} down among its siblings`}
                  title="Move down among siblings"
                >
                  <ArrowDown className="size-3.5" aria-hidden />
                </Button>
                <Button
                  type="button"
                  variant="outline"
                  size="icon"
                  className="size-8 max-sm:size-10"
                  onClick={() => requestRemove(node)}
                  data-testid={`setup-route-remove-${node.id}`}
                  data-route-focus={`${node.id}:remove`}
                  aria-label={
                    nestedCount > 0
                      ? `Remove ${title} and ${nestedCount} nested route${nestedCount === 1 ? "" : "s"}`
                      : `Remove ${title}`
                  }
                  title="Remove route"
                >
                  <Trash2 className="size-3.5" aria-hidden />
                </Button>
              </>
            ) : null}
          </div>
        </header>

        {child ? (
          <>
            <div className="provider-fields">
              <div className="provider-field">
                <Label htmlFor={`${fieldBase}-model`}>Model</Label>
                <Input
                  id={`${fieldBase}-model`}
                  data-testid={`setup-route-model-${node.id}`}
                  data-route-focus={`${node.id}:model`}
                  value={child.model}
                  onChange={(event) => patchRoute(node.id, { model: event.target.value })}
                  placeholder={freeOnly ? "vendor/model:free" : "model id"}
                  autoComplete="off"
                  spellCheck={false}
                  className="font-mono text-[12.5px] max-sm:text-base"
                  aria-invalid={childErrors.model ? true : undefined}
                  aria-describedby={childErrors.model ? `${fieldBase}-model-error` : undefined}
                  data-provider-invalid={childErrors.model ? "true" : undefined}
                />
                {childErrors.model ? (
                  <p className="provider-error" id={`${fieldBase}-model-error`}>
                    <AlertCircle className="size-3.5" aria-hidden />
                    {childErrors.model}
                  </p>
                ) : null}
              </div>

              <div className="provider-field">
                <Label htmlFor={`${fieldBase}-endpoint`}>
                  Endpoint <span className="font-normal text-ink-subtle">(optional)</span>
                </Label>
                <Input
                  id={`${fieldBase}-endpoint`}
                  data-testid={`setup-route-endpoint-${node.id}`}
                  data-route-focus={`${node.id}:endpoint`}
                  value={child.endpoint ?? ""}
                  onChange={(event) => patchRoute(node.id, { endpoint: event.target.value })}
                  placeholder={
                    freeOnly ? "Blank inherits the free endpoint" : "Blank inherits the parent endpoint"
                  }
                  autoComplete="off"
                  spellCheck={false}
                  className="font-mono text-[12.5px] max-sm:text-base"
                  aria-invalid={childErrors.endpoint ? true : undefined}
                  aria-describedby={childErrors.endpoint ? `${fieldBase}-endpoint-error` : undefined}
                  data-provider-invalid={childErrors.endpoint ? "true" : undefined}
                />
                {childErrors.endpoint ? (
                  <p className="provider-error" id={`${fieldBase}-endpoint-error`}>
                    <AlertCircle className="size-3.5" aria-hidden />
                    {childErrors.endpoint}
                  </p>
                ) : null}
              </div>

              <div className="provider-field">
                <Label htmlFor={`${fieldBase}-credential`}>Credential</Label>
                <SelectField
                  id={`${fieldBase}-credential`}
                  data-testid={`setup-route-credential-${node.id}`}
                  data-route-focus={`${node.id}:credential`}
                  wrapperClassName="w-full"
                  className="h-9 w-full text-[13px] max-sm:h-11 max-sm:text-base"
                  value={child.credential ?? ""}
                  onChange={(event) => {
                    const value = event.target.value;
                    patchRoute(node.id, {
                      credential: value === "" ? undefined : isProviderRouteCredential(value) ? value : undefined,
                    });
                  }}
                  aria-invalid={childErrors.credential ? true : undefined}
                  aria-describedby={childErrors.credential ? `${fieldBase}-credential-error` : undefined}
                  data-provider-invalid={childErrors.credential ? "true" : undefined}
                >
                  <option value="">Inherit on same origin</option>
                  <option value="primary">Primary key</option>
                  <option value="fallback">Fallback key</option>
                  <option value="none">No key</option>
                </SelectField>
                {childErrors.credential ? (
                  <p className="provider-error" id={`${fieldBase}-credential-error`}>
                    <AlertCircle className="size-3.5" aria-hidden />
                    {childErrors.credential}
                  </p>
                ) : null}
              </div>

              <div className="provider-field">
                <Label htmlFor={`${fieldBase}-parent`}>Parent route</Label>
                <SelectField
                  id={`${fieldBase}-parent`}
                  data-testid={`setup-route-parent-${node.id}`}
                  data-route-focus={`${node.id}:parent`}
                  wrapperClassName="w-full"
                  className="h-9 w-full text-[13px] max-sm:h-11 max-sm:text-base"
                  value={child.parentId.trim()}
                  onChange={(event) => reparentBranch(node, event.target.value)}
                >
                  {parentOptions(node).map((candidate) => (
                    <option key={candidate.id} value={candidate.id}>
                      {parentOptionLabel(candidate)}
                    </option>
                  ))}
                </SelectField>
              </div>
            </div>

            <p className="provider-resolved" data-testid={`setup-route-resolved-${node.id}`}>
              <span className="min-w-0 break-words">
                Endpoint:{" "}
                <span className="break-all font-mono text-[11px] text-ink-muted">
                  {node.endpoint || "not set"}
                </span>
                {node.inheritedEndpoint ? " (inherited)" : ""}
              </span>
              <span className="min-w-0 break-words">
                Key: <span className="font-medium text-ink-muted">{credentialLabel(node.credential)}</span>
                {node.inheritedCredential && node.credential !== "none" ? " (inherited)" : ""}
                {node.droppedCredential ? " (parent key not inherited across origins)" : ""}
              </span>
            </p>

            {confirmRemoveId === node.id ? (
              <div className="provider-confirm" role="group" aria-label={`Confirm removing ${title}`}>
                <p className="min-w-0 flex-1">
                  Remove <span className="font-semibold text-ink">{title}</span>
                  {nestedCount > 0
                    ? ` and its ${nestedCount} nested route${nestedCount === 1 ? "" : "s"}`
                    : ""}{" "}
                  from the draft?
                </p>
                <div className="flex flex-wrap items-center gap-2">
                  <Button
                    type="button"
                    variant="destructive"
                    size="sm"
                    onClick={() => removeNode(node)}
                    data-testid={`setup-route-confirm-remove-${node.id}`}
                    data-route-focus={`${node.id}:confirm-remove`}
                  >
                    {nestedCount > 0 ? `Remove branch (${nestedCount + 1})` : "Remove route"}
                  </Button>
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={() => cancelRemove(node)}
                    data-testid={`setup-route-cancel-remove-${node.id}`}
                  >
                    Keep
                  </Button>
                </div>
              </div>
            ) : null}
          </>
        ) : (
          <>
            <div className="provider-fields">
              <div className="provider-field">
                <Label htmlFor="setup-provider-url">Provider URL</Label>
                <Input
                  id="setup-provider-url"
                  data-testid="setup-provider-url"
                  value={fields.providerUrl}
                  onChange={(event) => onFieldsChange({ providerUrl: event.target.value })}
                  placeholder={freeOnly ? FREE_ONLY_ENDPOINT : "http://127.0.0.1:11434/v1/chat/completions"}
                  autoComplete="off"
                  spellCheck={false}
                  className="font-mono text-[12.5px] max-sm:text-base"
                  aria-invalid={validation.root.url ? true : undefined}
                  aria-describedby={validation.root.url ? "setup-provider-url-error" : undefined}
                  data-provider-invalid={validation.root.url ? "true" : undefined}
                />
                {validation.root.url ? (
                  <p className="provider-error" id="setup-provider-url-error">
                    <AlertCircle className="size-3.5" aria-hidden />
                    {validation.root.url}
                  </p>
                ) : null}
              </div>

              <div className="provider-field">
                <Label htmlFor="setup-provider-model">Model</Label>
                <Input
                  id="setup-provider-model"
                  data-testid="setup-provider-model"
                  value={fields.providerModel}
                  onChange={(event) => onFieldsChange({ providerModel: event.target.value })}
                  placeholder={freeOnly ? FREE_ONLY_MODELS[0] : "qwen2.5-coder:32b"}
                  autoComplete="off"
                  spellCheck={false}
                  className="font-mono text-[12.5px] max-sm:text-base"
                  aria-invalid={validation.root.model ? true : undefined}
                  aria-describedby={validation.root.model ? "setup-provider-model-error" : undefined}
                  data-provider-invalid={validation.root.model ? "true" : undefined}
                />
                {validation.root.model ? (
                  <p className="provider-error" id="setup-provider-model-error">
                    <AlertCircle className="size-3.5" aria-hidden />
                    {validation.root.model}
                  </p>
                ) : null}
              </div>
            </div>

            <div className="provider-fields">
              <div className="provider-field">
                <SecretLabel
                  htmlFor="setup-provider-key"
                  label="API key (never printed)"
                  isSet={providerApiKeySet}
                  clearing={clearProviderApiKey}
                  onToggleClear={() => onToggleClear("providerApiKey")}
                />
                <Input
                  id="setup-provider-key"
                  data-testid="setup-provider-key"
                  type="password"
                  disabled={clearProviderApiKey}
                  value={providerApiKey}
                  onChange={(event) => onSecretChange("providerApiKey", event.target.value)}
                  placeholder={
                    providerApiKeySet
                      ? "Leave blank to keep existing"
                      : freeOnly
                        ? "OpenRouter API key (never shown)"
                        : "Optional for local servers"
                  }
                  autoComplete="off"
                />
              </div>
              <label className={cn("provider-check sm:mt-6", freeOnly && "opacity-60")}>
                <input
                  type="checkbox"
                  data-testid="setup-allow-private-http"
                  checked={freeOnly ? false : fields.providerAllowPrivateHttp}
                  disabled={freeOnly}
                  onChange={(event) => onFieldsChange({ providerAllowPrivateHttp: event.target.checked })}
                />
                <span>
                  Allow plain HTTP to private LAN IPs (operator-controlled endpoints only; link-local/metadata
                  still rejected)
                </span>
              </label>
            </div>

            <div className="provider-root-extra">
              <div className="flex items-start gap-2">
                <KeyRound className="mt-0.5 size-3.5 shrink-0 text-ink-subtle" aria-hidden />
                <div className="min-w-0">
                  <p className="text-[12px] font-medium text-ink-muted">Fallback credentials</p>
                  <p className="mt-0.5 text-[11.5px] leading-relaxed text-ink-subtle">
                    Available to routes that choose Fallback key. Blank fallback URL reuses the primary endpoint; a
                    separate origin needs its own key.
                  </p>
                </div>
              </div>
              <div className="provider-fields provider-fields-tight">
                <div className="provider-field">
                  <Label htmlFor="setup-fallback-url">Fallback URL</Label>
                  <Input
                    id="setup-fallback-url"
                    data-testid="setup-fallback-url"
                    value={fields.fallbackProviderUrl}
                    onChange={(event) => onFieldsChange({ fallbackProviderUrl: event.target.value })}
                    placeholder={
                      freeOnly ? "Blank reuses the primary endpoint" : "http://127.0.0.1:11434/v1/chat/completions"
                    }
                    autoComplete="off"
                    spellCheck={false}
                    className="font-mono text-[12.5px] max-sm:text-base"
                    aria-invalid={validation.fallbackUrl ? true : undefined}
                    aria-describedby={validation.fallbackUrl ? "setup-fallback-url-error" : undefined}
                    data-provider-invalid={validation.fallbackUrl ? "true" : undefined}
                  />
                  {validation.fallbackUrl ? (
                    <p className="provider-error" id="setup-fallback-url-error">
                      <AlertCircle className="size-3.5" aria-hidden />
                      {validation.fallbackUrl}
                    </p>
                  ) : null}
                </div>
                <div className="provider-field">
                  <SecretLabel
                    htmlFor="setup-fallback-key"
                    label="Fallback key"
                    isSet={fallbackProviderApiKeySet}
                    clearing={clearFallbackProviderApiKey}
                    onToggleClear={() => onToggleClear("fallbackProviderApiKey")}
                  />
                  <Input
                    id="setup-fallback-key"
                    data-testid="setup-fallback-key"
                    type="password"
                    disabled={clearFallbackProviderApiKey}
                    value={fallbackProviderApiKey}
                    onChange={(event) => onSecretChange("fallbackProviderApiKey", event.target.value)}
                    placeholder={
                      fallbackProviderApiKeySet ? "Leave blank to keep existing" : "Separate key if host differs"
                    }
                    autoComplete="off"
                  />
                </div>
              </div>
            </div>
          </>
        )}
      </article>
    );
  };

  const renderBranch = (node: ResolvedProviderNode): React.ReactElement => (
    <li key={node.id} className="provider-branch">
      {renderCard(node)}
      {node.children.length > 0 ? (
        <ol className="provider-children" aria-label={`Children of ${routeTitle(node)}`}>
          {node.children.map(renderBranch)}
        </ol>
      ) : null}
    </li>
  );

  return (
    <section
      className="panel flex min-w-0 flex-col"
      data-testid="setup-provider-panel"
      onKeyDown={handlePanelKeyDown}
    >
      <PanelHead
        title="AI provider"
        hint="Requests start at the primary route, then fall through its children depth-first when a route fails. Blank endpoints inherit from the parent; keys follow only on the same origin."
      >
        <GitBranch className="size-4 shrink-0 text-ink-subtle" aria-hidden />
      </PanelHead>

      <div className="flex min-w-0 flex-col gap-4 p-4">
        {freeOnly ? (
          <p className="text-[12px] leading-relaxed text-ink-subtle">
            Quick fill is paused while the free-only lock is on. Use the free preset or turn the lock off to
            choose another endpoint.
          </p>
        ) : (
          <div className="flex flex-wrap items-center gap-1.5" data-testid="setup-provider-presets">
            <span className="mr-1 text-[12px] font-medium text-ink-subtle">Quick fill</span>
            {QUICK_FILL_PRESETS.map((preset) => (
              <Button
                key={preset.id}
                type="button"
                variant="outline"
                size="sm"
                data-testid={`setup-provider-preset-${preset.id}`}
                onClick={() => applyProviderPreset(preset)}
              >
                {preset.label}
              </Button>
            ))}
          </div>
        )}

        <div className={cn("provider-lock", freeOnly && "provider-lock-on")} data-testid="setup-free-lock-bar">
          <div className="flex min-w-0 flex-1 items-start gap-3">
            <span className="provider-lock-icon" aria-hidden="true">
              {freeOnly ? <Lock className="size-4" /> : <LockOpen className="size-4" />}
            </span>
            <div className="min-w-0 flex-1">
              <div className="flex flex-wrap items-center gap-2">
                <p className="text-[13px] font-semibold text-ink">Free-only OpenRouter</p>
                <span
                  className={cn(
                    "provider-lock-state",
                    freeOnly ? "provider-lock-state-on" : "provider-lock-state-off",
                  )}
                  data-testid="setup-free-lock-state"
                >
                  {freeOnly ? "Locked" : "Off"}
                </span>
              </div>
              <p className="mt-0.5 max-w-[72ch] text-[12.5px] leading-relaxed text-ink-muted">
                {freeOnly ? (
                  <>
                    Locked to{" "}
                    <span className="break-all font-mono text-[11.5px]">{FREE_ONLY_ENDPOINT}</span>. Every route
                    model must end in <span className="font-mono text-[11.5px]">:free</span>, requests pin zero-price
                    routing, data collection follows your OpenRouter account privacy settings, and the supporting
                    decision model is disabled.
                  </>
                ) : (
                  "Optional lock for OpenRouter's free models only: exact chat completions endpoint, :free model ids and zero-price routing (data collection follows your OpenRouter privacy settings), with the optional supporting decision model disabled. The preset loads the current free model list."
                )}
              </p>
              {freeOnly ? (
                <>
                  <ul className="mt-2 flex flex-wrap gap-1.5" aria-label="Free preset models">
                    {FREE_ONLY_MODELS.map((model) => (
                      <li key={model} className="provider-free-chip">
                        {model}
                      </li>
                    ))}
                  </ul>
                  <p className="mt-1.5 text-[11.5px] leading-relaxed text-ink-subtle">
                    Free models are rate-limited upstream without warning; requests fall through the tree in
                    order, so keep the verified models first.
                  </p>
                </>
              ) : null}
            </div>
          </div>
          <div className="flex shrink-0 flex-wrap items-center gap-x-3 gap-y-2 max-xl:w-full max-xl:justify-between">
            <label className="provider-switch-label">
              <input
                type="checkbox"
                data-testid="setup-provider-free-lock"
                checked={freeOnly}
                onChange={(event) => onFreeLockChange(event.target.checked)}
                className="sr-only"
              />
              <span className="provider-switch" aria-hidden="true">
                <span />
              </span>
              <span className="text-[12.5px] font-medium text-ink">Free-only lock</span>
            </label>
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={applyFreePreset}
              data-testid="setup-provider-free-preset"
              aria-label={`Apply free-only OpenRouter preset with ${FREE_ONLY_MODELS.length} :free models`}
            >
              {freeOnly ? (
                <RotateCcw className="size-3.5" aria-hidden />
              ) : (
                <Lock className="size-3.5" aria-hidden />
              )}
              {freeOnly ? "Reset free-only preset" : "Apply free-only preset"}
            </Button>
          </div>
        </div>

        {legacyConverted ? (
          <p className="provider-legacy-note" data-testid="setup-legacy-note">
            <Info className="mt-0.5 size-3.5 shrink-0 text-ink-subtle" aria-hidden />
            <span>
              Loaded from the legacy fallback list. They appear as ordered child routes; saving writes the tree instead.
            </span>
          </p>
        ) : null}

        <div className="grid min-w-0 grid-cols-1 items-start gap-4 xl:grid-cols-[minmax(0,1fr)_350px]">
          <div className="provider-tree-canvas" data-testid="setup-provider-tree">
            <div className="mb-3 flex flex-wrap items-end justify-between gap-x-4 gap-y-1">
              <div className="min-w-0">
                <h3 className="text-[13px] font-semibold text-ink">Route tree</h3>
                <p className="max-w-[72ch] text-[12.5px] leading-relaxed text-ink-subtle">
                  Numbers show the depth-first failover order. A route tries before its children, and a whole branch
                  moves together when you change its parent.
                </p>
              </div>
              <p
                className="shrink-0 font-mono text-[11.5px] text-ink-subtle"
                data-testid="setup-tree-count"
              >
                {modelCount > 0 ? `${modelCount} model${modelCount === 1 ? "" : "s"}` : "Not configured"}
              </p>
            </div>

            {validation.global.length > 0 ? (
              <div className="provider-issues" role="alert" data-testid="setup-tree-issues">
                <div className="flex items-start gap-2">
                  <AlertCircle className="mt-0.5 size-4 shrink-0 text-danger" aria-hidden />
                  <p className="text-[12.5px] font-semibold text-ink">
                    Some routes are not connected to the primary tree.
                  </p>
                </div>
                <ul>
                  {validation.global.map((message) => (
                    <li key={message}>{message}</li>
                  ))}
                </ul>
                <div>
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={repairTree}
                    data-testid="setup-tree-repair"
                  >
                    Keep reachable routes only
                  </Button>
                </div>
              </div>
            ) : null}

            {renderCard(root)}

            {root.children.length > 0 ? (
              <ol
                className="provider-children provider-root-children"
                aria-label="Fallback routes in depth-first order"
              >
                {root.children.map(renderBranch)}
              </ol>
            ) : (
              <div className="provider-empty" data-testid="setup-provider-tree-empty">
                <span className="provider-empty-mark" aria-hidden="true">
                  <GitBranch className="size-4" />
                </span>
                <div className="min-w-0 flex-1">
                  <p className="text-[13px] font-medium text-ink">No fallback routes</p>
                  <p className="text-[12px] leading-relaxed text-ink-subtle">
                    The primary route is the only attempt. Add a child to give DiffOtter a fallback.
                  </p>
                </div>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  onClick={() => addChild(root)}
                  data-testid="setup-route-add-primary-empty"
                >
                  <Plus className="size-3.5" aria-hidden />
                  Add fallback
                </Button>
              </div>
            )}

            <p className="provider-tree-hint">
              Keyboard: focus a route button, then Alt+ArrowUp or Alt+ArrowDown to move it among its siblings.
              Change Parent route to move a whole branch. Escape stops the simulation or cancels a removal.
            </p>
          </div>

          <aside className="provider-sim" data-testid="setup-simulate-panel" aria-labelledby="provider-sim-title">
            <div className="flex flex-wrap items-start justify-between gap-x-3 gap-y-2">
              <div className="min-w-0">
                <h3 id="provider-sim-title" className="text-[13px] font-semibold text-ink">
                  Offline failover simulation
                </h3>
                <p className="text-[11.5px] text-ink-subtle">Depth-first walkthrough</p>
              </div>
              <span className="provider-offline-badge">Offline only</span>
            </div>
            <p className="text-[12.5px] leading-relaxed text-ink-muted">
              Steps through the depth-first order DiffOtter would try if each earlier route fails. It sends no requests
              and reports no live availability, latency, or model results.
            </p>
            <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
              <Button
                type="button"
                size="sm"
                variant={activeSim.playing ? "outline" : "default"}
                onClick={runSimulation}
                disabled={!activeSim.playing && Boolean(simBlocker)}
                data-testid="setup-simulate"
              >
                {activeSim.playing ? (
                  <Square className="size-3.5" aria-hidden />
                ) : activeSim.complete ? (
                  <RotateCcw className="size-3.5" aria-hidden />
                ) : (
                  <Play className="size-3.5" aria-hidden />
                )}
                {activeSim.playing
                  ? "Stop simulation"
                  : activeSim.complete
                    ? "Replay simulation"
                    : "Run offline simulation"}
              </Button>
              {activeSim.index !== null ? (
                <span
                  className="text-[12px] tabular-nums text-ink-subtle"
                  data-testid="setup-simulate-progress"
                >
                  {activeSim.complete
                    ? `Complete: ${order.length} of ${order.length}`
                    : `Step ${activeSim.index + 1} of ${order.length}`}
                </span>
              ) : null}
            </div>
            {simBlocker ? (
              <p className="text-[12px] leading-relaxed text-ink-subtle" data-testid="setup-simulate-blocker">
                {simBlocker}
              </p>
            ) : null}
            {reducedMotion ? (
              <p className="text-[12px] leading-relaxed text-ink-subtle">
                Reduced motion is on. The walkthrough appears as a complete trace with no animation.
              </p>
            ) : null}

            <ol
              className="provider-trace"
              data-testid="setup-simulate-trace"
              aria-label="Offline depth-first failover order"
            >
              {order.map((node, index) => {
                const state = traceState(index);
                const isCurrent = activeSim.index === index && activeSim.index !== null;
                return (
                  <li
                    key={node.id}
                    className="provider-trace-step"
                    data-state={state}
                    data-testid="setup-simulate-step"
                    aria-current={isCurrent ? "step" : undefined}
                  >
                    <span className="provider-trace-order" aria-hidden="true">
                      {node.order}
                    </span>
                    <div className="min-w-0 flex-1">
                      <p className="break-all text-[12.5px] font-medium leading-snug text-ink">{routeTitle(node)}</p>
                      <p className="mt-0.5 text-[11.5px] leading-snug text-ink-subtle">
                        {nodeTraceDetail(node)}
                      </p>
                    </div>
                    <span className="provider-trace-state" data-state={state}>
                      {traceStateLabel(state)}
                    </span>
                  </li>
                );
              })}
            </ol>

            <div className="provider-sim-foot">
              <p>
                {order.length} route{order.length === 1 ? "" : "s"} in depth-first order, {fallbackCount} fallback
                {fallbackCount === 1 ? "" : "s"}, deepest branch depth {deepestDepth}.
              </p>
              <p>
                {freeOnly
                  ? "Free-only lock on: save removes supporting decision model settings."
                  : "Free-only lock off: other endpoints and models are allowed."}
              </p>
            </div>
          </aside>
        </div>
      </div>

      <p className="sr-only" role="status" aria-live="polite">
        {announcement}
      </p>
    </section>
  );
}
