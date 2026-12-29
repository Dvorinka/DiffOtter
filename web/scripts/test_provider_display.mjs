import assert from "node:assert/strict";
import test from "node:test";
import fs from "node:fs";
import path from "node:path";

import {
  formatProviderLatency,
  formatProviderPercent,
  formatProviderTokens,
  formatProviderUsd,
  providerHealthLabel,
  providerLogoSlug,
  providerTone,
} from "../src/lib/providerDisplay.ts";
import { PROVIDER_PRESETS } from "../src/lib/providerPresets.ts";

test("maps provider names and URLs to bundled logos", () => {
  assert.equal(providerLogoSlug({ name: "OpenRouter (x:free)", baseUrl: "https://openrouter.ai/api/v1/chat/completions" }), "openrouter");
  assert.equal(providerLogoSlug({ name: "Primary OpenAI-compatible", baseUrl: "https://api.example.com/v1/chat/completions" }), "openai");
  assert.equal(providerLogoSlug({ name: "Anthropic fallback", baseUrl: "https://api.anthropic.com/v1/messages" }), "anthropic");
  assert.equal(providerLogoSlug({ name: "Local Ollama", baseUrl: "http://127.0.0.1:11434" }), "ollama");
  assert.equal(providerLogoSlug({ name: "LM Studio", baseUrl: "http://127.0.0.1:1234/v1/chat/completions" }), "lmstudio");
  assert.equal(providerLogoSlug({ name: "Local command", protocol: "local_command" }), "local-command");
  assert.equal(providerLogoSlug({ name: "My gateway", baseUrl: "https://gateway.example.com/v1" }), "custom");
  assert.equal(providerTone({ name: "OpenRouter" }), "ink");
  assert.equal(providerTone({ name: "Ollama" }), "ok");
});

test("every preset logo has a local self-hosted SVG mark", () => {
  const dir = path.resolve(process.cwd(), "web/public/brand/providers");
  for (const preset of PROVIDER_PRESETS) {
    assert.ok(preset.logo, `${preset.id} missing logo`);
    const file = path.join(dir, `${preset.logo}.svg`);
    assert.ok(fs.existsSync(file), `missing ${file}`);
    const svg = fs.readFileSync(file, "utf8");
    assert.ok(svg.includes("<svg") && svg.includes("viewBox=\"0 0 24 24\""), `${file} is not a 24x24 SVG`);
  }
  assert.ok(PROVIDER_PRESETS.some((p) => p.id === "openrouter" && p.logo === "openrouter"));
  assert.equal(PROVIDER_PRESETS.filter((p) => p.category === "cloud").length >= 8, true);
  assert.equal(PROVIDER_PRESETS.filter((p) => p.category === "local").length >= 2, true);
});

test("formats provider cost, token, latency and health labels", () => {
  assert.equal(formatProviderUsd(0), "$0.00");
  assert.equal(formatProviderUsd(0.0042), "$0.0042");
  assert.equal(formatProviderUsd(0.542), "$0.542");
  assert.equal(formatProviderUsd(12.5), "$12.50");
  assert.equal(formatProviderTokens(1234), "1.2k");
  assert.equal(formatProviderTokens(2_500_000), "2.50M");
  assert.equal(formatProviderLatency(412), "412 ms");
  assert.equal(formatProviderLatency(3120), "3.1 s");
  assert.equal(formatProviderPercent(100), "100%");
  assert.equal(formatProviderPercent(66.666), "67%");
  assert.equal(providerHealthLabel({ enabled: false }).label, "Disabled");
  assert.equal(providerHealthLabel({ enabled: true }).label, "Ready");
  assert.equal(providerHealthLabel({ enabled: true, lastCheckAt: "2026-12-29T00:00:00Z", lastCheckMs: 412 }).label, "Healthy, 412 ms");
  assert.equal(providerHealthLabel({ enabled: true, lastError: "rate_limited" }).tone, "danger");
});
