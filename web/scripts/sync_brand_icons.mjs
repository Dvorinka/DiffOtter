#!/usr/bin/env node
// Vendors a curated set of real AI provider/model marks from the MIT-licensed
// @lobehub/icons-static-svg package into public/brand for self-hosted masks.
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const webRoot = path.resolve(here, "..");
const sourceDir = path.join(webRoot, "node_modules", "@lobehub", "icons-static-svg", "icons");
const providersDir = path.join(webRoot, "public", "brand", "providers");
const modelsDir = path.join(webRoot, "public", "brand", "models");

// Output slug -> LobeHub source icon filename.
const PROVIDER_ICONS = {
  openai: "openai.svg",
  anthropic: "anthropic.svg",
  gemini: "gemini.svg",
  openrouter: "openrouter.svg",
  ollama: "ollama.svg",
  lmstudio: "lmstudio.svg",
  groq: "groq.svg",
  mistral: "mistral.svg",
  deepseek: "deepseek.svg",
  xai: "xai.svg",
  vertex: "vertexai.svg",
  bedrock: "bedrock.svg",
  azure: "azure.svg",
  claude: "claude.svg",
};

// Model-family icons live under /brand/models/<slug>.svg.
const MODEL_ICONS = {
  openai: "openai.svg",
  claude: "claude.svg",
  anthropic: "anthropic.svg",
  gemini: "gemini.svg",
  gemma: "gemma.svg",
  google: "google.svg",
  openrouter: "openrouter.svg",
  nvidia: "nvidia.svg",
  glmv: "glmv.svg",
  zhipu: "zhipu.svg",
  liquid: "liquid.svg",
  deepseek: "deepseek.svg",
  mistral: "mistral.svg",
  groq: "groq.svg",
  xai: "xai.svg",
  grok: "grok.svg",
  ollama: "ollama.svg",
  lmstudio: "lmstudio.svg",
  azure: "azure.svg",
  bedrock: "bedrock.svg",
  vertex: "vertexai.svg",
  meta: "meta.svg",
  qwen: "qwen.svg",
};

function copyIcon(src, dest, label) {
  if (!fs.existsSync(src)) {
    throw new Error(`missing LobeHub icon ${src}`);
  }
  const svg = fs.readFileSync(src, "utf8");
  if (!svg.includes("<svg") || !svg.includes('viewBox="0 0 24 24"')) {
    throw new Error(`unexpected SVG shape for ${label}: ${src}`);
  }
  fs.writeFileSync(dest, svg);
}

fs.mkdirSync(providersDir, { recursive: true });
fs.mkdirSync(modelsDir, { recursive: true });
for (const [slug, source] of Object.entries(PROVIDER_ICONS)) {
  copyIcon(path.join(sourceDir, source), path.join(providersDir, `${slug}.svg`), `provider ${slug}`);
}
for (const [slug, source] of Object.entries(MODEL_ICONS)) {
  copyIcon(path.join(sourceDir, source), path.join(modelsDir, `${slug}.svg`), `model ${slug}`);
}
const custom = path.join(providersDir, "custom.svg");
if (fs.existsSync(custom)) {
  fs.copyFileSync(custom, path.join(modelsDir, "custom.svg"));
} else {
  throw new Error("missing custom provider mark used as the model-icon fallback");
}
console.log(
  `sync_brand_icons: ${Object.keys(PROVIDER_ICONS).length} provider icons, ${Object.keys(MODEL_ICONS).length + 1} model icons`,
);
