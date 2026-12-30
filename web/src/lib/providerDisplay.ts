export interface ProviderIdentity {
  name?: string;
  baseUrl?: string;
  protocol?: string;
  freeOnly?: boolean;
}

export function providerLogoSlug(provider: ProviderIdentity): string {
  const hay = `${provider.name ?? ""} ${provider.baseUrl ?? ""} ${provider.protocol ?? ""}`.toLowerCase();
  if (hay.includes("openrouter")) return "openrouter";
  if (hay.includes("anthropic")) return "anthropic";
  if (hay.includes("gemini") || hay.includes("generativelanguage")) return "gemini";
  if (hay.includes("vertex") || hay.includes("googlecloud")) return "vertex";
  if (hay.includes("bedrock") || hay.includes("amazonaws")) return "bedrock";
  if (hay.includes("azure")) return "azure";
  if (hay.includes("ollama") || hay.includes("11434")) return "ollama";
  if (hay.includes("lm studio") || hay.includes("lmstudio") || hay.includes("1234")) return "lmstudio";
  if (hay.includes("groq")) return "groq";
  if (hay.includes("mistral")) return "mistral";
  if (hay.includes("deepseek")) return "deepseek";
  if (hay.includes("xai") || hay.includes("x.ai")) return "xai";
  if (hay.includes("openai") || hay.includes("api.openai")) return "openai";
  if (provider.protocol === "local_command") return "local-command";
  return "custom";
}

/** Maps an OpenRouter/model id to a bundled model-family icon slug. */
export function modelLogoSlug(model: string): string {
  const raw = (model ?? "").trim().replace(/^~/, "").toLowerCase();
  const vendor = raw.includes("/") ? raw.slice(0, raw.indexOf("/")) : "";
  const hay = `${vendor} ${raw}`;
  if (hay.includes("gemma")) return "gemma";
  if (hay.includes("gemini")) return "gemini";
  if (hay.includes("glm") || hay.includes("zhipu") || vendor === "z-ai") return "glmv";
  if (hay.includes("nemotron") || vendor === "nvidia" || vendor === "nvidia-ai") return "nvidia";
  if (hay.includes("liquid") || /(^|[/-])lfm([/-]|$)/.test(hay) || vendor === "liquid") return "liquid";
  if (hay.includes("claude") || vendor === "anthropic") return "claude";
  if (hay.includes("gpt") || vendor === "openai") return "openai";
  if (hay.includes("grok") || vendor === "xai" || vendor === "x-ai") return "grok";
  if (hay.includes("qwen")) return "qwen";
  if (hay.includes("llama") || vendor === "meta" || vendor === "meta-llama") return "meta";
  if (hay.includes("deepseek")) return "deepseek";
  if (hay.includes("mistral")) return "mistral";
  if (hay.includes("groq")) return "groq";
  if (hay.includes("google")) return "google";
  if (hay.includes("openrouter")) return "openrouter";
  if (hay.includes("ollama")) return "ollama";
  if (hay.includes("lmstudio") || hay.includes("lm studio")) return "lmstudio";
  if (hay.includes("azure")) return "azure";
  if (hay.includes("bedrock")) return "bedrock";
  if (hay.includes("vertex")) return "vertex";
  return "custom";
}

export function modelDisplayName(model: string): string {
  return (model ?? "").trim().replace(/^~/, "").replace(/:free$/i, "");
}

export function modelVendor(model: string): string {
  const clean = (model ?? "").trim().replace(/^~/, "");
  const idx = clean.indexOf("/");
  if (idx <= 0) return "";
  const vendor = clean.slice(0, idx);
  if (vendor === "z-ai") return "Z.ai";
  if (vendor === "x-ai") return "xAI";
  if (vendor === "nvidia-ai") return "NVIDIA";
  return vendor;
}

export function providerTone(provider: ProviderIdentity): "ok" | "amber" | "info" | "ink" {
  const slug = providerLogoSlug(provider);
  switch (slug) {
    case "openrouter":
    case "xai":
    case "bedrock":
      return "ink";
    case "anthropic":
    case "mistral":
    case "groq":
      return "amber";
    case "gemini":
    case "deepseek":
    case "vertex":
    case "azure":
    case "openai":
      return "info";
    case "ollama":
    case "lmstudio":
    case "local-command":
      return "ok";
    default:
      return "amber";
  }
}

export function formatProviderUsd(value: number): string {
  if (!Number.isFinite(value) || value === 0) return "$0.00";
  if (Math.abs(value) < 0.01) return `$${value.toFixed(4)}`;
  if (Math.abs(value) < 1) return `$${value.toFixed(3)}`;
  return `$${value.toFixed(2)}`;
}

export function formatProviderTokens(value: number): string {
  if (!Number.isFinite(value)) return "0";
  if (value >= 1_000_000) return `${(value / 1_000_000).toFixed(2)}M`;
  if (value >= 1_000) return `${(value / 1_000).toFixed(1)}k`;
  return String(Math.max(0, Math.round(value)));
}

export function formatProviderLatency(ms: number): string {
  if (!Number.isFinite(ms) || ms <= 0) return "0 ms";
  if (ms >= 1000) return `${(ms / 1000).toFixed(ms >= 10_000 ? 0 : 1)} s`;
  return `${Math.round(ms)} ms`;
}

export function formatProviderPercent(value: number): string {
  if (!Number.isFinite(value)) return "0%";
  return `${value.toFixed(value >= 10 ? 0 : 1)}%`;
}

export function providerHealthLabel(provider: {
  enabled: boolean;
  cooldownUntil?: string;
  lastError?: string;
  lastCheckAt?: string;
  lastCheckMs?: number;
}): { label: string; tone: "ok" | "amber" | "info" | "muted" | "danger" } {
  if (!provider.enabled) return { label: "Disabled", tone: "muted" };
  if (provider.cooldownUntil && Date.parse(provider.cooldownUntil) > Date.now()) {
    return { label: "Cooling down", tone: "amber" };
  }
  if (provider.lastError) return { label: provider.lastError, tone: "danger" };
  if (provider.lastCheckAt) {
    const ms = provider.lastCheckMs ? `, ${formatProviderLatency(provider.lastCheckMs)}` : "";
    return { label: `Healthy${ms}`, tone: "ok" };
  }
  return { label: "Ready", tone: "info" };
}
