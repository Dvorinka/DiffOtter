import assert from "node:assert/strict";
import test from "node:test";

import {
  FREE_ONLY_ENDPOINT,
  FREE_ONLY_MODELS,
  PRIMARY_ROUTE_ID,
  addChildRoute,
  canonicalizeRoutes,
  credentialKeyOrigin,
  freePresetRoutes,
  isFreeModelId,
  nextRouteId,
  normalizeLoadedRoutes,
  prepareRoutesForWire,
  providerEndpointOrigin,
  removeRouteBranch,
  reorderSiblingRoute,
  reparentRoute,
  resolveProviderTree,
  routesFromLegacyFallbacks,
  siblingState,
  validateProviderSetup,
} from "../src/lib/providerTree.ts";

const primarySource = {
  providerUrl: "https://openrouter.ai/api/v1/chat/completions",
  providerModel: FREE_ONLY_MODELS[0],
  providerRoutes: freePresetRoutes(),
  providerFreeOnly: true,
};

test("free preset yields every :free model in depth-first order on the exact endpoint", () => {
  const routes = freePresetRoutes();
  const resolved = resolveProviderTree({ ...primarySource, providerRoutes: routes });
  assert.deepEqual(
    resolved.nodes.map((node) => node.model),
    [...FREE_ONLY_MODELS],
  );
  assert.equal(FREE_ONLY_MODELS.length >= 4, true);
  assert.equal(resolved.nodes.every((node) => isFreeModelId(node.model)), true);
  assert.equal(resolved.nodes.every((node) => node.endpoint === FREE_ONLY_ENDPOINT), true);
  assert.equal(resolved.nodes.every((node) => node.credential === "primary"), true);
  assert.equal(routes.length, FREE_ONLY_MODELS.length - 1);
  assert.deepEqual(validateProviderSetup(primarySource).all, []);
});

test("DFS walks nested branches before later siblings and preserves sibling order", () => {
  const routes = [
    { id: "a", parentId: PRIMARY_ROUTE_ID, model: "a" },
    { id: "a1", parentId: "a", model: "a1" },
    { id: "a2", parentId: "a", model: "a2" },
    { id: "b", parentId: PRIMARY_ROUTE_ID, model: "b" },
  ];
  const resolved = resolveProviderTree({ providerUrl: "https://example.test/v1", providerModel: "root", providerRoutes: routes });
  assert.deepEqual(
    resolved.nodes.map((node) => node.id),
    ["primary", "a", "a1", "a2", "b"],
  );
  assert.deepEqual(resolved.nodes.map((node) => node.order), [1, 2, 3, 4, 5]);
  assert.deepEqual(resolved.root.children.map((node) => node.id), ["a", "b"]);
});

test("blank endpoint inherits the parent and explicit endpoint overrides it", () => {
  const resolved = resolveProviderTree({
    providerUrl: "https://primary.test/v1/chat/completions",
    providerModel: "root",
    providerRoutes: [
      { id: "child", parentId: "primary", model: "child", endpoint: "  " },
      { id: "grand", parentId: "child", model: "grand", endpoint: "https://other.test/v1/chat/completions" },
      { id: "heir", parentId: "grand", model: "heir" },
    ],
  });
  const byId = Object.fromEntries(resolved.nodes.map((node) => [node.id, node]));
  assert.equal(byId.child.endpoint, "https://primary.test/v1/chat/completions");
  assert.equal(byId.child.inheritedEndpoint, true);
  assert.equal(byId.grand.endpoint, "https://other.test/v1/chat/completions");
  assert.equal(byId.grand.inheritedEndpoint, false);
  assert.equal(byId.heir.endpoint, "https://other.test/v1/chat/completions");
  assert.equal(byId.heir.inheritedEndpoint, true);
});

test("credentials inherit only on the same origin and drop to none across origins", () => {
  const resolved = resolveProviderTree({
    providerUrl: "https://primary.test/v1/chat/completions",
    providerModel: "root",
    providerRoutes: [
      { id: "same", parentId: "primary", model: "same" },
      { id: "other", parentId: "same", model: "other", endpoint: "https://other.test/v1/chat/completions" },
      { id: "under-other", parentId: "other", model: "under" },
      { id: "explicit-primary", parentId: "other", model: "exp", endpoint: "https://primary.test/v1/chat/completions", credential: "primary" },
      { id: "explicit-none", parentId: "same", model: "none", credential: "none" },
    ],
  });
  const byId = Object.fromEntries(resolved.nodes.map((node) => [node.id, node]));
  assert.equal(byId.same.credential, "primary");
  assert.equal(byId.same.inheritedCredential, true);
  assert.equal(byId.other.credential, "none");
  assert.equal(byId.other.droppedCredential, true);
  assert.equal(byId["under-other"].credential, "none");
  assert.equal(byId["under-other"].droppedCredential, false);
  assert.equal(byId["explicit-primary"].credential, "primary");
  assert.equal(byId["explicit-primary"].inheritedCredential, false);
  assert.equal(byId["explicit-none"].credential, "none");
  assert.equal(byId["explicit-none"].droppedCredential, false);
});

test("fallback key origin follows the fallback endpoint, or primary when blank", () => {
  assert.equal(credentialKeyOrigin("fallback", "https://primary.test/v1", ""), "https://primary.test");
  assert.equal(credentialKeyOrigin("fallback", "https://primary.test/v1", "https://fallback.test/v1"), "https://fallback.test");
  assert.equal(credentialKeyOrigin("primary", "https://primary.test/v1", "https://fallback.test/v1"), "https://primary.test");
  assert.equal(credentialKeyOrigin("none", "https://primary.test/v1", "https://fallback.test/v1"), null);
});

test("rejects explicit cross-origin key use but allows keyless cross-origin routes", () => {
  const bad = validateProviderSetup({
    providerUrl: "https://primary.test/v1/chat/completions",
    providerModel: "root",
    providerRoutes: [
      { id: "leak", parentId: "primary", model: "m", endpoint: "https://other.test/v1/chat/completions", credential: "primary" },
    ],
  });
  assert.equal(bad.valid, false);
  assert.match(bad.routes.leak?.credential ?? "", /belongs to https:\/\/primary\.test/);

  const none = validateProviderSetup({
    providerUrl: "https://primary.test/v1/chat/completions",
    providerModel: "root",
    providerRoutes: [
      { id: "safe", parentId: "primary", model: "m", endpoint: "https://other.test/v1/chat/completions", credential: "none" },
    ],
  });
  assert.equal(none.valid, true);

  const fallbackOk = validateProviderSetup({
    providerUrl: "https://primary.test/v1/chat/completions",
    providerModel: "root",
    fallbackProviderUrl: "https://fallback.test/v1/chat/completions",
    providerRoutes: [
      { id: "fb", parentId: "primary", model: "m", endpoint: "https://fallback.test/v1/chat/completions", credential: "fallback" },
      { id: "fb-bad", parentId: "fb", model: "m2", endpoint: "https://primary.test/v1/chat/completions", credential: "fallback" },
    ],
  });
  assert.equal(fallbackOk.routes.fb, undefined);
  assert.match(fallbackOk.routes["fb-bad"]?.credential ?? "", /belongs to https:\/\/fallback\.test/);
});

test("structural helpers add, reorder siblings, reparent subtrees, and remove branches", () => {
  let routes = [];
  routes = addChildRoute(routes, PRIMARY_ROUTE_ID, { id: "a", parentId: "", model: "a" });
  routes = addChildRoute(routes, PRIMARY_ROUTE_ID, { id: "b", parentId: "", model: "b" });
  routes = addChildRoute(routes, "a", { id: "a1", parentId: "", model: "a1" });
  assert.deepEqual(routes.map((route) => route.id), ["a", "a1", "b"]);

  assert.deepEqual(siblingState(routes, "a"), { index: 0, count: 2, canMoveUp: false, canMoveDown: true });
  assert.deepEqual(siblingState(routes, "a1"), { index: 0, count: 1, canMoveUp: false, canMoveDown: false });

  const reordered = reorderSiblingRoute(routes, "b", -1);
  assert.deepEqual(reordered.map((route) => route.id), ["b", "a", "a1"]);
  assert.deepEqual(reorderSiblingRoute(reordered, "a", 1).map((route) => route.id), ["b", "a", "a1"]);
  assert.deepEqual(reorderSiblingRoute(routes, "a1", -1).map((route) => route.id), ["a", "a1", "b"]);

  const moved = reparentRoute(routes, "a", "b");
  assert.deepEqual(moved.map((route) => route.id), ["b", "a", "a1"]);
  assert.equal(moved[0]?.id, "b");
  assert.equal(moved[1]?.parentId, "b");
  assert.equal(moved[2]?.parentId, "a");

  // Reparenting a node under its own descendant is refused.
  assert.deepEqual(reparentRoute(routes, "a", "a1").map((route) => route.id), routes.map((route) => route.id));
  assert.deepEqual(removeRouteBranch(routes, "a").map((route) => route.id), ["b"]);
  assert.equal(nextRouteId(routes), "route-1");
  assert.equal(nextRouteId([{ id: "route-1", parentId: "primary", model: "x" }]), "route-2");
});

test("legacy fallbackModels convert to ordered sibling routes, then project back in DFS order", () => {
  const legacy = routesFromLegacyFallbacks({
    fallbackModels: ["llama3.3:70b", " qwen2.5-coder:14b ", ""],
    fallbackProviderUrl: "https://fallback.test/v1/chat/completions",
    fallbackProviderApiKeySet: true,
  });
  assert.deepEqual(legacy, [
    { id: "fallback-1", parentId: "primary", model: "llama3.3:70b", endpoint: "https://fallback.test/v1/chat/completions", credential: "fallback" },
    { id: "fallback-2", parentId: "primary", model: "qwen2.5-coder:14b", endpoint: "https://fallback.test/v1/chat/completions", credential: "fallback" },
  ]);
  const resolved = resolveProviderTree({
    providerUrl: "http://127.0.0.1:11434/v1/chat/completions",
    providerModel: "primary",
    fallbackProviderUrl: "https://fallback.test/v1/chat/completions",
    providerRoutes: legacy,
  });
  assert.equal(resolved.nodes[1]?.credential, "fallback");
  assert.equal(resolved.nodes[1]?.endpointOrigin, "https://fallback.test");
  assert.deepEqual(prepareRoutesForWire(legacy).map((route) => route.model), ["llama3.3:70b", "qwen2.5-coder:14b"]);
});

test("validation enforces the free-only lock rules", () => {
  const paidRoot = validateProviderSetup({ ...primarySource, providerModel: "openrouter/auto" });
  assert.match(paidRoot.root.model ?? "", /:free/);

  const wrongEndpoint = validateProviderSetup({ ...primarySource, providerUrl: "https://openrouter.ai/api/v1/chat/completions/" });
  assert.match(wrongEndpoint.root.url ?? "", /exactly/);

  const paidRoute = validateProviderSetup({
    ...primarySource,
    providerRoutes: [{ id: "r", parentId: "primary", model: "openai/gpt-5" }],
  });
  assert.match(paidRoute.routes.r?.model ?? "", /:free/);

  const customRouteEndpoint = validateProviderSetup({
    ...primarySource,
    providerRoutes: [{ id: "r", parentId: "primary", model: "vendor/model:free", endpoint: "https://other.test/v1/chat/completions" }],
  });
  assert.match(customRouteEndpoint.routes.r?.endpoint ?? "", /exactly/);

  const explicitFreeEndpoint = validateProviderSetup({
    ...primarySource,
    providerRoutes: [{ id: "r", parentId: "primary", model: "vendor/model:free", endpoint: FREE_ONLY_ENDPOINT }],
  });
  assert.equal(explicitFreeEndpoint.valid, true);

  const legacyFallbackUrl = validateProviderSetup({ ...primarySource, fallbackProviderUrl: "https://other.test/v1/chat/completions" });
  assert.match(legacyFallbackUrl.fallbackUrl ?? "", /blank fallback URL/);
});

test("resolve reports orphans, cycles, duplicate ids, and rejects them in validation", () => {
  const source = {
    providerUrl: "https://example.test/v1/chat/completions",
    providerModel: "root",
    providerRoutes: [
      { id: "ok", parentId: "primary", model: "ok" },
      { id: "orphan", parentId: "missing", model: "orphan" },
      { id: "loop-a", parentId: "loop-b", model: "loop-a" },
      { id: "loop-b", parentId: "loop-a", model: "loop-b" },
      { id: "ok", parentId: "primary", model: "duplicate" },
      { id: "primary", parentId: "primary", model: "reserved" },
    ],
  };
  const resolved = resolveProviderTree(source);
  assert.deepEqual(resolved.nodes.map((node) => node.id), ["primary", "ok"]);
  assert.deepEqual(resolved.orphanIds, ["orphan"]);
  assert.deepEqual(resolved.cycleIds, ["loop-a", "loop-b"]);
  assert.deepEqual(resolved.duplicateIds, ["ok", "primary"]);
  const validation = validateProviderSetup(source);
  assert.equal(validation.valid, false);
  assert.equal(validation.global.length, 3);
  assert.equal(canonicalizeRoutes([{ id: "orphan", parentId: "missing", model: "o" }]).length, 1);
});

test("origin keys keep explicit default ports distinct like the backend host key", () => {
  assert.equal(
    providerEndpointOrigin("https://OpenRouter.AI:443/api/v1/chat/completions"),
    "https://openrouter.ai:443",
  );
  assert.equal(providerEndpointOrigin("http://127.0.0.1:11434/v1/chat/completions"), "http://127.0.0.1:11434");
  const explicitPort = validateProviderSetup({
    providerUrl: "https://primary.test:443/v1/chat/completions",
    providerModel: "root",
    providerRoutes: [
      { id: "r", parentId: "primary", model: "m", endpoint: "https://primary.test/v1/chat/completions", credential: "primary" },
    ],
  });
  assert.match(explicitPort.routes.r?.credential ?? "", /https:\/\/primary\.test:443/);
});

test("validation mirrors backend bounds for models, endpoints, route ids, and route count", () => {
  const spacedModel = validateProviderSetup({ providerUrl: "https://example.test/v1", providerModel: "bad model" });
  assert.match(spacedModel.root.model ?? "", /spaces or control/);
  const spacedRoute = validateProviderSetup({
    providerUrl: "https://example.test/v1",
    providerModel: "root",
    providerRoutes: [{ id: "r", parentId: "primary", model: "bad\tmodel" }],
  });
  assert.match(spacedRoute.routes.r?.model ?? "", /spaces or control/);

  const longEndpoint = `https://example.test/${"a".repeat(2049)}`;
  const tooLong = validateProviderSetup({ providerUrl: longEndpoint, providerModel: "root" });
  assert.match(tooLong.root.url ?? "", /too long/);

  const badId = resolveProviderTree({
    providerUrl: "https://example.test/v1",
    providerModel: "root",
    providerRoutes: [{ id: "Bad ID!", parentId: "primary", model: "m" }],
  });
  assert.deepEqual(badId.invalidIdIds, ["Bad ID!"]);
  const badIdValidation = validateProviderSetup({
    providerUrl: "https://example.test/v1",
    providerModel: "root",
    providerRoutes: [{ id: "Bad ID!", parentId: "primary", model: "m" }],
  });
  assert.equal(badIdValidation.global.some((message) => message.includes("must match")), true);

  const many = Array.from({ length: 257 }, (_, index) => ({
    id: `r${index}`,
    parentId: "primary",
    model: "m",
  }));
  const tooMany = validateProviderSetup({ providerUrl: "https://example.test/v1", providerModel: "root", providerRoutes: many });
  assert.equal(tooMany.global.some((message) => message.includes("limited to 256")), true);
});

test("normalizeLoadedRoutes trims ids and keeps explicit values for the editor", () => {
  const normalized = normalizeLoadedRoutes([
    { id: "  a  ", parentId: " primary ", model: "m", endpoint: " https://x.test/v1 ", credential: "fallback" },
    { id: "b", parentId: "a", model: " n " },
  ]);
  assert.deepEqual(normalized, [
    { id: "a", parentId: "primary", model: "m", endpoint: " https://x.test/v1 ", credential: "fallback" },
    { id: "b", parentId: "a", model: " n " },
  ]);
});

test("empty offline configuration is valid, but an incomplete provider is not", () => {
  assert.equal(
    validateProviderSetup({ providerUrl: "", providerModel: "", fallbackProviderUrl: "", providerRoutes: [], providerFreeOnly: false }).valid,
    true,
  );
  const incomplete = validateProviderSetup({ providerUrl: "https://example.test/v1/chat/completions", providerModel: "" });
  assert.match(incomplete.root.model ?? "", /required/);
  const badUrl = validateProviderSetup({ providerUrl: "ftp://example.test/v1", providerModel: "m" });
  assert.match(badUrl.root.url ?? "", /http/);
});
