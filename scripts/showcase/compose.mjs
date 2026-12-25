// Renders 9 light + 9 dark Riverbed editorial showcase PNGs into docs/screenshots/
// using local raw captures from .cache/showcase-raw/ and offline SVG/HTML templates.
import { spawn } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

const ROOT = path.resolve(path.dirname(new URL(import.meta.url).pathname), "../..");
const RAW_DIR = process.env.RAW_DIR || path.join(ROOT, ".cache/showcase-raw");
const OUT_DIR = process.env.OUT_DIR || path.join(ROOT, "docs/screenshots");
const STYLES_PATH = path.join(ROOT, "scripts/showcase/styles.css");
const CHROME = process.env.CHROME_BIN || "google-chrome";

fs.mkdirSync(OUT_DIR, { recursive: true });

function readLogo(dark) {
  const file = dark ? "assets/diffotter-logo-dark.svg" : "assets/diffotter-logo.svg";
  return fs.readFileSync(path.join(ROOT, file), "utf8");
}

function readMark(dark) {
  const file = dark ? "assets/diffotter-mark-dark.svg" : "assets/diffotter-mark.svg";
  return fs.readFileSync(path.join(ROOT, file), "utf8");
}

function rawUri(name) {
  const full = path.join(RAW_DIR, name);
  if (!fs.existsSync(full)) {
    throw new Error(`Missing raw screenshot: ${full}`);
  }
  const b64 = fs.readFileSync(full).toString("base64");
  return `data:image/png;base64,${b64}`;
}

function riverRule() {
  return `<div class="river-rule"><span></span><span></span><span></span><span></span></div>`;
}

function browserFrame({ url, tag, imgName, cls = "", pos = "top left" }) {
  return `
    <div class="window ${cls}">
      <div class="win-bar">
        <div class="win-dots"><span></span><span></span><span></span></div>
        <div class="win-url mono">${url}</div>
        <div class="win-tag">${tag || ""}</div>
      </div>
      <div class="win-body">
        <img src="${rawUri(imgName)}" alt="" style="object-position: ${pos};" />
      </div>
    </div>
  `;
}

function phoneFrame({ imgName }) {
  return `
    <div class="phone">
      <div class="phone-screen">
        <div class="phone-notch"></div>
        <img src="${rawUri(imgName)}" alt="" />
      </div>
    </div>
  `;
}

function wrapDoc({ theme, css, body }) {
  const cls = theme === "dark" ? "dark" : "";
  return `<!doctype html>
<html lang="en" class="${cls}">
<head>
<meta charset="utf-8" />
<style>${css}</style>
</head>
<body>
  <div class="board">
    ${riverRule()}
    ${body}
  </div>
</body>
</html>`;
}

function buildHero(theme) {
  const dark = theme === "dark";
  return {
    name: `showcase-hero-${theme}.png`,
    width: 1600,
    height: 1020,
    body: `
      <div class="head" style="margin-bottom:18px;">
        <div class="head-left">
          <div class="brand-row">
            <div style="width:136px;height:42px;display:flex;align-items:center;">${readLogo(dark)}</div>
            <div class="brand-sep"></div>
            <div class="kicker">Open-source CodeRabbit alternative</div>
          </div>
          <h1 class="headline">Every finding points at a line. Every verdict shows its proof.</h1>
          <p class="sub">Local Git triage, 28 offline checks, multi-forge shadow reviews, and a Riverbed Review Desk inside one self-hosted Go binary.</p>
        </div>
        <div class="head-specs">
          <span class="chip">Apache-2.0</span>
          <span class="chip">Single Go binary</span>
          <span class="chip chip-ok">Zero egress by default</span>
          <span class="chip chip-amber"><span class="chip-dot"></span>Shadow-safe publishing off</span>
        </div>
      </div>

      <div class="hero-stage">
        <div class="hero-desk">
          ${browserFrame({
            url: "http://127.0.0.1:8080/#/desk/snap_pr42_head",
            tag: "Review Desk",
            imgName: `desk-hero-${theme}.png`,
          })}
        </div>
        <div class="hero-phone">
          ${phoneFrame({ imgName: `mobile-deck-${theme}.png` })}
        </div>
      </div>

      <div class="callout-strip">
        <div class="callout-card">
          <div class="callout-bar"></div>
          <div>
            <div class="callout-title">The current file ribbon</div>
            <div class="callout-desc">Every file sized by change, filled as you read, hatched where unanalysed.</div>
          </div>
        </div>
        <div class="callout-card">
          <div class="callout-bar ink"></div>
          <div>
            <div class="callout-title">Stitched evidence and fix suggestions</div>
            <div class="callout-desc">Anchored to exact visible lines with copyable, validated unified diff hunks.</div>
          </div>
        </div>
        <div class="callout-card">
          <div class="callout-bar ok"></div>
          <div>
            <div class="callout-title">Decide deck for desktop and phone</div>
            <div class="callout-desc">Swipe or press arrow keys to Accept, Dismiss, or Resolve with instant undo.</div>
          </div>
        </div>
      </div>

      <div class="foot">
        <div class="foot-group">
          <span class="foot-item"><span class="foot-mark"></span>28 offline analyzers</span>
          <span class="foot-item"><span class="foot-mark amber"></span>GitHub, GHES, GitLab, Forgejo, Bitbucket, Azure DevOps</span>
          <span class="foot-item"><span class="foot-mark ok"></span>Opt-in Ollama / vLLM / llama.cpp</span>
        </div>
        <div class="mono" style="font-size:12px;">github.com/Dvorinka/DiffOtter</div>
      </div>
    `,
  };
}

function buildInboxWorkbench(theme) {
  const dark = theme === "dark";
  return {
    name: `showcase-inbox-workbench-${theme}.png`,
    width: 1600,
    height: 920,
    body: `
      <div class="head" style="margin-bottom:20px;">
        <div class="head-left">
          <div class="brand-row">
            <div style="width:28px;height:28px;">${readMark(dark)}</div>
            <div class="kicker">Triage and offline analysis</div>
          </div>
          <h1 class="headline compact">Act on what matters next. Test any patch offline.</h1>
          <p class="sub compact">The Inbox separates human decisions from machine waits. Patch Workbench runs every deterministic and Go AST rule with zero network calls.</p>
        </div>
        <div class="head-specs">
          <span class="chip">Keyboard j/k/Enter/r</span>
          <span class="chip">SARIF 2.1.0 export</span>
        </div>
      </div>

      <div class="dual-stage">
        <div class="panel-col">
          <div class="col-caption">
            <span class="col-title">Review Inbox</span>
            <span class="col-note">Grouped by Needs you, Waiting, and Settled</span>
          </div>
          ${browserFrame({
            url: "http://127.0.0.1:8080/#/inbox",
            tag: "Action lanes",
            imgName: `inbox-${theme}.png`,
            cls: "secondary",
          })}
        </div>
        <div class="panel-col">
          <div class="col-caption">
            <span class="col-title">Offline Patch Workbench</span>
            <span class="col-note">4 presets, .patch upload, inline policy JSON</span>
          </div>
          ${browserFrame({
            url: "http://127.0.0.1:8080/#/workbench",
            tag: "Zero egress",
            imgName: `workbench-${theme}.png`,
            cls: "secondary",
          })}
        </div>
      </div>

      <div class="callout-strip" style="margin-top:0;">
        <div class="callout-card">
          <div class="callout-bar ink"></div>
          <div>
            <div class="callout-title">Action-lane grouping</div>
            <div class="callout-desc">Incomplete and failed runs stay visible in Needs you instead of hiding as clean.</div>
          </div>
        </div>
        <div class="callout-card">
          <div class="callout-bar"></div>
          <div>
            <div class="callout-title">Silent polling and quick peek</div>
            <div class="callout-desc">Pending runs refresh every 4s without flashing; press Space to preview any snapshot.</div>
          </div>
        </div>
        <div class="callout-card">
          <div class="callout-bar ok"></div>
          <div>
            <div class="callout-title">Stateless patch playground</div>
            <div class="callout-desc">Drop any .diff or .patch file to inspect findings, change flow, and SARIF output locally.</div>
          </div>
        </div>
      </div>

      <div class="foot">
        <div class="foot-group">
          <span class="foot-item"><span class="foot-mark"></span>Mini-ribbons loaded in one batch</span>
          <span class="foot-item"><span class="foot-mark amber"></span>Quick peek (Space) + jump palette (Cmd+K)</span>
          <span class="foot-item"><span class="foot-mark ok"></span>Go AST, SQL, Dockerfile, K8s, JS/TS, Rust, Python</span>
        </div>
        <div class="mono" style="font-size:12px;">diffotter review --format sarif</div>
      </div>
    `,
  };
}

function buildDeskDeepDive(theme) {
  const dark = theme === "dark";
  return {
    name: `showcase-desk-deepdive-${theme}.png`,
    width: 1600,
    height: 940,
    body: `
      <div class="head" style="margin-bottom:20px;">
        <div class="head-left">
          <div class="brand-row">
            <div style="width:28px;height:28px;">${readMark(dark)}</div>
            <div class="kicker">Diff clarity and publish safety</div>
          </div>
          <h1 class="headline compact">Split diffs, change flow, and exact-markdown preview.</h1>
          <p class="sub compact">Inspect side-by-side hunks with intraline emphasis, then verify the exact byte-identical PR body before any publication gate opens.</p>
        </div>
        <div class="head-specs">
          <span class="chip">R30-02 shared renderer</span>
          <span class="chip chip-ok">One reconciliation marker</span>
        </div>
      </div>

      <div class="deep-stage">
        <div class="deep-left">
          ${browserFrame({
            url: "http://127.0.0.1:8080/#/desk/snap_pr42_head?mode=split",
            tag: "Split diff",
            imgName: `desk-split-${theme}.png`,
          })}
        </div>
        <div class="deep-right">
          ${browserFrame({
            url: "http://127.0.0.1:8080/#/desk/snap_pr42_head#publish-preview",
            tag: "4-Gate Preview",
            imgName: `publish-preview-${theme}.png`,
            pos: "top right",
          })}
        </div>
      </div>

      <div class="callout-strip" style="margin-top:0;">
        <div class="callout-card">
          <div class="callout-bar ink"></div>
          <div>
            <div class="callout-title">Intraline split view</div>
            <div class="callout-desc">Exact token-level emphasis, large-file render guards, search match nav, and collapse-all hunks.</div>
          </div>
        </div>
        <div class="callout-card">
          <div class="callout-bar"></div>
          <div>
            <div class="callout-title">Byte-identical preview and publish</div>
            <div class="callout-desc">Both surfaces call publish.BuildReviewBody with escaped text and bounded sections.</div>
          </div>
        </div>
        <div class="callout-card">
          <div class="callout-bar ok"></div>
          <div>
            <div class="callout-title">Four fail-closed publish gates</div>
            <div class="callout-desc">Requires global opt-in, repo opt-in, write scopes, and a complete matched head snapshot.</div>
          </div>
        </div>
      </div>

      <div class="foot">
        <div class="foot-group">
          <span class="foot-item"><span class="foot-mark"></span>Summary, walkthrough, coverage, test gaps</span>
          <span class="foot-item"><span class="foot-mark amber"></span>Incomplete captures never render clean</span>
          <span class="foot-item"><span class="foot-mark ok"></span>Fenced durable publish claims</span>
        </div>
        <div class="mono" style="font-size:12px;">repositories.publish_enabled = false</div>
      </div>
    `,
  };
}

function buildMobileSpread(theme) {
  const dark = theme === "dark";
  return {
    name: `showcase-mobile-decide-${theme}.png`,
    width: 1600,
    height: 920,
    body: `
      <div class="head" style="margin-bottom:10px;">
        <div class="head-left">
          <div class="brand-row">
            <div style="width:28px;height:28px;">${readMark(dark)}</div>
            <div class="kicker">Mobile-native Review Desk</div>
          </div>
          <h1 class="headline compact">Built for one thumb, not shrunk down from desktop.</h1>
          <p class="sub compact">Bottom dock actions, drag-along river lens, vertical RiverBank file sheet, and swipeable finding cards with zero horizontal overflow at 320px.</p>
        </div>
        <div class="head-specs">
          <span class="chip">320px - 1440px+</span>
          <span class="chip">axe-core scanned</span>
        </div>
      </div>

      <div class="mobile-stage">
        <div class="device-slot">
          ${phoneFrame({ imgName: `mobile-desk-${theme}.png` })}
          <div class="device-caption">
            <strong>River lens and bottom dock</strong>
            <span>Drag across segments to inspect any file</span>
          </div>
        </div>
        <div class="device-slot center">
          ${phoneFrame({ imgName: `mobile-deck-${theme}.png` })}
          <div class="device-caption">
            <strong>Decide swipe deck</strong>
            <span>Accept, dismiss, resolve, or undo in place</span>
          </div>
        </div>
        <div class="device-slot">
          ${phoneFrame({ imgName: `mobile-files-${theme}.png` })}
          <div class="device-caption">
            <strong>RiverBank file sheet</strong>
            <span>Proportional heights with finding markers</span>
          </div>
        </div>
      </div>

      <div class="foot">
        <div class="foot-group">
          <span class="foot-item"><span class="foot-mark"></span>40px minimum touch targets</span>
          <span class="foot-item"><span class="foot-mark amber"></span>Every swipe has a button equivalent</span>
          <span class="foot-item"><span class="foot-mark ok"></span>Reduced motion honored</span>
        </div>
        <div class="mono" style="font-size:12px;">diffotter ui --local</div>
      </div>
    `,
  };
}

function buildLandingSetup(theme) {
  const dark = theme === "dark";
  return {
    name: `showcase-landing-setup-${theme}.png`,
    width: 1600,
    height: 920,
    body: `
      <div class="head" style="margin-bottom:20px;">
        <div class="head-left">
          <div class="brand-row">
            <div style="width:28px;height:28px;">${readMark(dark)}</div>
            <div class="kicker">Self-hosting and protected workspaces</div>
          </div>
          <h1 class="headline compact">Protected sign-in and guided instance setup.</h1>
          <p class="sub compact">Interactive entry screen when bearer auth or OIDC SSO is enabled, paired with live setup diagnostics, retention hygiene, and multi-forge wiring.</p>
        </div>
        <div class="head-specs">
          <span class="chip">OIDC PKCE S256</span>
          <span class="chip">SCIM 2.0 isolated</span>
          <span class="chip">Append-only audit</span>
        </div>
      </div>

      <div class="dual-stage">
        <div class="panel-col">
          <div class="col-caption">
            <span class="col-title">Landing and Workspace Sign-In</span>
            <span class="col-note">Interactive Inbox, Desk, and Proof preview</span>
          </div>
          ${browserFrame({
            url: "http://127.0.0.1:8080/",
            tag: "Auth-enabled",
            imgName: `landing-${theme}.png`,
            cls: "secondary",
          })}
        </div>
        <div class="panel-col">
          <div class="col-caption">
            <span class="col-title">Guided Setup and Hygiene</span>
            <span class="col-note">Live verify, secret-preserving config, retention</span>
          </div>
          ${browserFrame({
            url: "http://127.0.0.1:8080/#/setup",
            tag: "Operator",
            imgName: `setup-${theme}.png`,
            cls: "secondary",
          })}
        </div>
      </div>

      <div class="callout-strip" style="margin-top:0;">
        <div class="callout-card">
          <div class="callout-bar ink"></div>
          <div>
            <div class="callout-title">Team access and SSO</div>
            <div class="callout-desc">Scoped read/review/operate principals, OIDC PKCE S256, and isolated SCIM 2.0 provisioning.</div>
          </div>
        </div>
        <div class="callout-card">
          <div class="callout-bar"></div>
          <div>
            <div class="callout-title">Secret-preserving config</div>
            <div class="callout-desc">Live setup verification and redaction share one config file across CLI, API, and worker.</div>
          </div>
        </div>
        <div class="callout-card">
          <div class="callout-bar ok"></div>
          <div>
            <div class="callout-title">Air-gap and residency</div>
            <div class="callout-desc">Zero outbound egress unless opted in; audited by doctor --offline and CI transport guards.</div>
          </div>
        </div>
      </div>

      <div class="foot">
        <div class="foot-group">
          <span class="foot-item"><span class="foot-mark"></span>Strict script-src 'self' CSP</span>
          <span class="foot-item"><span class="foot-mark amber"></span>Session-scoped tokens, never leaked</span>
          <span class="foot-item"><span class="foot-mark ok"></span>Per-workspace retention windows</span>
        </div>
        <div class="mono" style="font-size:12px;">diffotter doctor --offline</div>
      </div>
    `,
  };
}

function arrowSVG(stroke) {
  return `<svg viewBox="0 0 60 120" fill="none">
    <path d="M8 60 H48" stroke="${stroke}" stroke-width="2" />
    <path d="M40 50 L50 60 L40 70" stroke="${stroke}" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" />
    <circle cx="8" cy="60" r="3.5" fill="#ffb24e" stroke="${stroke}" stroke-width="1.5" />
  </svg>`;
}

function buildArchitecture(theme) {
  const dark = theme === "dark";
  const stroke = dark ? "#c8cabd" : "#474c41";
  return {
    name: `showcase-architecture-${theme}.png`,
    width: 1600,
    height: 820,
    body: `
      <div class="head" style="margin-bottom:22px;">
        <div class="head-left">
          <div class="brand-row">
            <div style="width:28px;height:28px;">${readMark(dark)}</div>
            <div class="kicker">System architecture</div>
          </div>
          <h1 class="headline compact">One Go binary. Explicit trust boundaries. Zero required cloud.</h1>
          <p class="sub compact">Local Git and multi-forge webhooks feed the same deterministic review engine, anchored evidence contract, and opt-in publishing coordinator. No paid services, no runtime plugins.</p>
        </div>
        <div class="head-specs">
          <span class="chip">OpenAPI 3.0.3</span>
          <span class="chip chip-ok">No runtime plugins</span>
          <span class="chip">Postgres 17/18</span>
        </div>
      </div>

      <div class="arch-grid">
        <div class="arch-col">
          <div class="arch-col-label">1. Untrusted Inputs</div>
          <div class="arch-card">
            <div class="arch-card-title">Local Git checkout</div>
            <div class="arch-card-sub">Staged, working tree, or merge-base capture. Checkout and index are never modified.</div>
            <div class="arch-list"><span class="mono mini-tag">diffotter review</span><span class="mono mini-tag">impact</span></div>
          </div>
          <div class="arch-card">
            <div class="arch-card-title">Multi-forge webhooks</div>
            <div class="arch-card-sub">Constant-time HMAC or token verification with body caps and dedupe before 202.</div>
            <div class="arch-list">
              <span class="mini-tag">GitHub</span>
              <span class="mini-tag">GHES</span>
              <span class="mini-tag">GitLab</span>
              <span class="mini-tag">Forgejo</span>
              <span class="mini-tag">Bitbucket</span>
              <span class="mini-tag">Azure DevOps</span>
            </div>
          </div>
          <div class="arch-card">
            <div class="arch-card-title">PR comment commands</div>
            <div class="arch-card-sub">Authorized <span class="mono">review</span>, <span class="mono">rerun</span>, <span class="mono">explain</span>, <span class="mono">summarize</span>, and <span class="mono">why</span> from stored evidence only.</div>
          </div>
        </div>

        <div class="arch-arrow">${arrowSVG(stroke)}</div>

        <div class="arch-col">
          <div class="arch-col-label amber">2. Single Go Binary Core</div>
          <div class="arch-card core">
            <div>
              <div class="arch-card-title">
                <span>Deterministic Engine + Policy v1</span>
                <span class="mini-tag amber">Exact SHA</span>
              </div>
              <div class="arch-card-sub" style="margin-top:6px;">Fenced worker claims, patch normalization, mid-fetch freshness recheck, and line-anchored evidence validation. Incomplete captures never render clean.</div>
              <div class="arch-list" style="margin-top:12px;">
                <span class="mini-tag">28 offline analyzers</span>
                <span class="mini-tag">Go AST</span>
                <span class="mini-tag">SQL / K8s / Docker</span>
                <span class="mini-tag">JS/TS / Rust / Python</span>
                <span class="mini-tag">Fix suggestions (opt-in)</span>
                <span class="mini-tag">Merge risk + checks</span>
                <span class="mini-tag">Change stack</span>
                <span class="mini-tag">Grounded Q&amp;A</span>
                <span class="mini-tag">Finishing touches</span>
              </div>
            </div>
            <div style="border-top:1px solid var(--line);padding-top:12px;margin-top:12px;">
              <div class="arch-card-title" style="font-size:14px;">
                <span>Optional Open-Weight Provider</span>
                <span class="mini-tag ok">Off by default</span>
              </div>
              <div class="arch-card-sub" style="margin-top:3px;">Self-hosted Ollama, vLLM, or llama.cpp over OpenAI-compatible HTTP. Ordered fallback chain with explicit unknown usage tracking.</div>
            </div>
            <div style="border-top:1px solid var(--line);padding-top:12px;margin-top:12px;">
              <div class="arch-card-title" style="font-size:14px;">
                <span>Shared Postgres Store (0001..0028)</span>
                <span class="mini-tag">Team / Audit</span>
              </div>
              <div class="arch-card-sub" style="margin-top:3px;">Forge-scoped tables, OIDC PKCE principals, isolated SCIM 2.0 provisioning, append-only audit log, per-workspace retention, scoped policy overrides and queue views.</div>
            </div>
          </div>
        </div>

        <div class="arch-arrow">${arrowSVG(stroke)}</div>

        <div class="arch-col">
          <div class="arch-col-label ok">3. Evidence-Linked Outputs</div>
          <div class="arch-card ok-edge">
            <div class="arch-card-title">Embedded Review Desk</div>
            <div class="arch-card-sub">React 19 Riverbed UI compiled directly into the binary. Inbox, Queue, Desk, Workbench, Digest, Posture, Studio, Policy, Setup and Pilot Lab.</div>
          </div>
          <div class="arch-card">
            <div class="arch-card-title">CLI, CI and Exports</div>
            <div class="arch-card-sub">Machine-readable stdout and authenticated downloads with exact snapshot identity.</div>
            <div class="arch-list">
              <span class="mono mini-tag">JSON</span>
              <span class="mono mini-tag">SARIF 2.1.0</span>
              <span class="mono mini-tag">Markdown</span>
              <span class="mono mini-tag">Handoff bundle</span>
              <span class="mono mini-tag">Usage CSV</span>
            </div>
          </div>
          <div class="arch-card amber-edge">
            <div class="arch-card-title">
              <span>Gated Publish Coordinator</span>
              <span class="mini-tag amber">Default off</span>
            </div>
            <div class="arch-card-sub">Shared <span class="mono">publish.BuildReviewBody</span>, durable claim leases, paginated marker reconciliation, and stale-head refusal.</div>
          </div>
        </div>
      </div>

      <div class="trust-bar">
        <div class="trust-cell"><strong>Zero egress by default</strong><span>Verified by doctor --offline and CI transport guard.</span></div>
        <div class="trust-cell"><strong>Shadow-mode safe</strong><span>Read-only until a repo is explicitly opted in.</span></div>
        <div class="trust-cell"><strong>No SaaS lock-in</strong><span>Apache-2.0, Docker Compose, and plain k8s manifests.</span></div>
        <div class="trust-cell"><strong>Fail-closed evidence</strong><span>Truncated, collapsed, or stale diffs never pass clean.</span></div>
      </div>

      <div class="foot">
        <div class="foot-group">
          <span class="foot-item"><span class="foot-mark"></span>docs/ARCHITECTURE.md</span>
          <span class="foot-item"><span class="foot-mark amber"></span>docs/ADAPTERS.md</span>
          <span class="foot-item"><span class="foot-mark ok"></span>deploy/k8s/ + docker-compose.yml</span>
        </div>
        <div class="mono" style="font-size:12px;">CGO_ENABLED=0 single binary</div>
      </div>
    `,
  };
}

function buildQueuePosture(theme) {
  const dark = theme === "dark";
  return {
    name: `showcase-queue-posture-${theme}.png`,
    width: 1600,
    height: 940,
    body: `
      <div class="head" style="margin-bottom:20px;">
        <div class="head-left">
          <div class="brand-row">
            <div style="width:28px;height:28px;">${readMark(dark)}</div>
            <div class="kicker">Triage and security posture</div>
          </div>
          <h1 class="headline compact">Rank what needs attention. Measure posture without ranking people.</h1>
          <p class="sub compact">The deterministic triage queue orders pull requests by merge risk, pre-merge checks, coverage, stale heads and age with weighted why-this-rank reasons. Security Posture aggregates active findings, SARIF inputs and scan coverage with explicit unscanned state.</p>
        </div>
        <div class="head-specs">
          <span class="chip">Read-only queue</span>
          <span class="chip">Saved filter views</span>
          <span class="chip chip-ok">No per-person rankings</span>
        </div>
      </div>

      <div class="dual-stage">
        <div class="panel-col">
          <div class="col-caption">
            <span class="col-title">Triage and Risk Queue</span>
            <span class="col-note">Weighted rank reasons, filters, saved views</span>
          </div>
          ${browserFrame({
            url: "http://127.0.0.1:8080/#/queue",
            tag: "R30-19",
            imgName: `queue-${theme}.png`,
            cls: "secondary",
          })}
        </div>
        <div class="panel-col">
          <div class="col-caption">
            <span class="col-title">Security Posture Dashboard</span>
            <span class="col-note">Severity, coverage, top rules and aging</span>
          </div>
          ${browserFrame({
            url: "http://127.0.0.1:8080/#/posture",
            tag: "R30-13",
            imgName: `posture-${theme}.png`,
            cls: "secondary",
          })}
        </div>
      </div>

      <div class="callout-strip" style="margin-top:0;">
        <div class="callout-card">
          <div class="callout-bar ink"></div>
          <div>
            <div class="callout-title">Why this rank</div>
            <div class="callout-desc">Weighted reasons sum to the priority score; incomplete and unknown evidence is never ready.</div>
          </div>
        </div>
        <div class="callout-card">
          <div class="callout-bar"></div>
          <div>
            <div class="callout-title">Aging against recorded facts</div>
            <div class="callout-desc">Explicit asOf or latest recorded timestamp, never wall-clock, with deterministic tie-breakers.</div>
          </div>
        </div>
        <div class="callout-card">
          <div class="callout-bar ok"></div>
          <div>
            <div class="callout-title">Unscanned never reads healthy</div>
            <div class="callout-desc">Coverage, SBOM and dependency state stay explicit; the queue never merges, approves or assigns.</div>
          </div>
        </div>
      </div>

      <div class="foot">
        <div class="foot-group">
          <span class="foot-item"><span class="foot-mark"></span>Bounded 200-item queue</span>
          <span class="foot-item"><span class="foot-mark amber"></span>Saved views in migration 0028</span>
          <span class="foot-item"><span class="foot-mark ok"></span>Shared builders across Postgres and demo</span>
        </div>
        <div class="mono" style="font-size:12px;">GET /v1/workspace/queue</div>
      </div>
    `,
  };
}

function buildStudioAsk(theme) {
  const dark = theme === "dark";
  return {
    name: `showcase-studio-ask-${theme}.png`,
    width: 1600,
    height: 940,
    body: `
      <div class="head" style="margin-bottom:20px;">
        <div class="head-left">
          <div class="brand-row">
            <div style="width:28px;height:28px;">${readMark(dark)}</div>
            <div class="kicker">Settings and grounded answers</div>
          </div>
          <h1 class="headline compact">Configure review behavior. Ask the stored review why.</h1>
          <p class="sub compact">Settings Studio manages effective behavior with per-setting sources, scoped overrides, retention, redacted connected tools and an exact shared-renderer preview. The grounded Q&A drawer answers strictly from stored facts with clickable line citations and explicit refusals.</p>
        </div>
        <div class="head-specs">
          <span class="chip">Audited overrides</span>
          <span class="chip">Exact preview</span>
          <span class="chip chip-ok">Grounded answers only</span>
        </div>
      </div>

      <div class="dual-stage">
        <div class="panel-col">
          <div class="col-caption">
            <span class="col-title">Review Settings Studio</span>
            <span class="col-note">Behavior, overrides, retention, tools, preview</span>
          </div>
          ${browserFrame({
            url: "http://127.0.0.1:8080/#/studio",
            tag: "R30-18",
            imgName: `studio-${theme}.png`,
            cls: "secondary",
          })}
        </div>
        <div class="panel-col">
          <div class="col-caption">
            <span class="col-title">Grounded review Q&A</span>
            <span class="col-note">Exact head SHA, citations, explicit refusals</span>
          </div>
          ${browserFrame({
            url: "http://127.0.0.1:8080/#/desk/snap_pr42_head",
            tag: "R30-16",
            imgName: `desk-ask-${theme}.png`,
            cls: "secondary",
            pos: "top right",
          })}
        </div>
      </div>

      <div class="callout-strip" style="margin-top:0;">
        <div class="callout-card">
          <div class="callout-bar ink"></div>
          <div>
            <div class="callout-title">Strict validation, zero secret echo</div>
            <div class="callout-desc">Unknown keys and oversized policies return 400 with no writes; connected-tool status stays redacted.</div>
          </div>
        </div>
        <div class="callout-card">
          <div class="callout-bar"></div>
          <div>
            <div class="callout-title">Byte-identical preview</div>
            <div class="callout-desc">Studio preview and live publication share one deterministic renderer; no run means an explicit no-run state.</div>
          </div>
        </div>
        <div class="callout-card">
          <div class="callout-bar ok"></div>
          <div>
            <div class="callout-title">Evidence, not guesses</div>
            <div class="callout-desc">Unknown IDs, stale heads and unsupported questions refuse explicitly; stored text is bounded data only.</div>
          </div>
        </div>
      </div>

      <div class="foot">
        <div class="foot-group">
          <span class="foot-item"><span class="foot-mark"></span>Policy overrides in migration 0027</span>
          <span class="foot-item"><span class="foot-mark amber"></span>Bounded 2000-byte questions</span>
          <span class="foot-item"><span class="foot-mark ok"></span>Zero mutations on read endpoints</span>
        </div>
        <div class="mono" style="font-size:12px;">POST /v1/runs/{runId}/ask</div>
      </div>
    `,
  };
}

function buildStackRisk(theme) {
  const dark = theme === "dark";
  return {
    name: `showcase-stack-risk-${theme}.png`,
    width: 1600,
    height: 940,
    body: `
      <div class="head" style="margin-bottom:20px;">
        <div class="head-left">
          <div class="brand-row">
            <div style="width:28px;height:28px;">${readMark(dark)}</div>
            <div class="kicker">Change stack and merge risk</div>
          </div>
          <h1 class="headline compact">Every changed file grouped once. Every risk level explained.</h1>
          <p class="sub compact">The Change stack navigator groups files into ordered review layers with grounded impact analysis and honest not_analysed states. Merge risk rates changes Level 1-5 with reasons and configurable pre-merge checks; incomplete runs never read low or clean.</p>
        </div>
        <div class="head-specs">
          <span class="chip">Keyboard layer tablist</span>
          <span class="chip">Deterministic reasons</span>
          <span class="chip chip-amber">Incomplete never low</span>
        </div>
      </div>

      <div class="dual-stage">
        <div class="panel-col">
          <div class="col-caption">
            <span class="col-title">Change Stack Navigator</span>
            <span class="col-note">Layers, walkthrough, impact and Explain Change</span>
          </div>
          ${browserFrame({
            url: "http://127.0.0.1:8080/#/desk/snap_pr42_head",
            tag: "R30-12",
            imgName: `desk-stack-${theme}.png`,
            cls: "secondary",
          })}
        </div>
        <div class="panel-col">
          <div class="col-caption">
            <span class="col-title">Merge Risk and Pre-merge Checks</span>
            <span class="col-note">Ignored attribution, rerun and audit</span>
          </div>
          ${browserFrame({
            url: "http://127.0.0.1:8080/#/desk/snap_pr42_head",
            tag: "R30-11",
            imgName: `desk-prereview-${theme}.png`,
            cls: "secondary",
          })}
        </div>
      </div>

      <div class="callout-strip" style="margin-top:0;">
        <div class="callout-card">
          <div class="callout-bar ink"></div>
          <div>
            <div class="callout-title">Grouped exactly once</div>
            <div class="callout-desc">Ordered data, API, UI, runtime, tests and docs/config layers with per-file markers and walkthroughs.</div>
          </div>
        </div>
        <div class="callout-card">
          <div class="callout-bar"></div>
          <div>
            <div class="callout-title">Dependents only when analysis is real</div>
            <div class="callout-desc">Local checkouts scan bounded direct dependents; stored snapshots say not_analysed instead of inventing graphs.</div>
          </div>
        </div>
        <div class="callout-card">
          <div class="callout-bar ok"></div>
          <div>
            <div class="callout-title">Human-controlled checks</div>
            <div class="callout-desc">Ignores keep original status with verified actor audit; reruns recompute from stored facts only.</div>
          </div>
        </div>
      </div>

      <div class="foot">
        <div class="foot-group">
          <span class="foot-item"><span class="foot-mark"></span>Additive changeStack on every result</span>
          <span class="foot-item"><span class="foot-mark amber"></span>Merge risk Levels 1-5</span>
          <span class="foot-item"><span class="foot-mark ok"></span>Pre-merge checks in migration 0024</span>
        </div>
        <div class="mono" style="font-size:12px;">diffotter review --format json</div>
      </div>
    `,
  };
}

function launchChrome(userDataDir) {
  const args = [
    "--headless=new",
    "--disable-gpu",
    "--no-sandbox",
    "--disable-dev-shm-usage",
    "--disable-extensions",
    "--disable-background-networking",
    "--hide-scrollbars",
    "--remote-debugging-port=0",
    `--user-data-dir=${userDataDir}`,
    "about:blank",
  ];
  const proc = spawn(CHROME, args, { stdio: ["ignore", "ignore", "pipe"] });
  return new Promise((resolve, reject) => {
    let stderr = "";
    const timer = setTimeout(() => {
      proc.kill("SIGKILL");
      reject(new Error(`Chrome failed to start:\n${stderr}`));
    }, 15000);
    proc.stderr.setEncoding("utf8");
    proc.stderr.on("data", (chunk) => {
      stderr += chunk;
      const m = stderr.match(/DevTools listening on (ws:\/\/[^\s]+)/);
      if (m) {
        clearTimeout(timer);
        resolve({ proc, wsUrl: m[1] });
      }
    });
    proc.once("exit", (code) => {
      clearTimeout(timer);
      reject(new Error(`Chrome exited (${code}):\n${stderr}`));
    });
  });
}

class CDP {
  constructor(wsUrl) {
    this.ws = new WebSocket(wsUrl);
    this.nextId = 1;
    this.pending = new Map();
    this.ready = new Promise((resolve, reject) => {
      this.ws.addEventListener("open", resolve);
      this.ws.addEventListener("error", reject);
    });
    this.ws.addEventListener("message", (ev) => {
      const msg = JSON.parse(String(ev.data));
      if (msg.id && this.pending.has(msg.id)) {
        const { resolve, reject } = this.pending.get(msg.id);
        this.pending.delete(msg.id);
        if (msg.error) reject(new Error(`${msg.error.code}: ${msg.error.message}`));
        else resolve(msg.result);
      }
    });
  }
  async send(method, params = {}, sessionId) {
    await this.ready;
    const id = this.nextId++;
    const payload = sessionId ? { id, method, params, sessionId } : { id, method, params };
    return new Promise((resolve, reject) => {
      this.pending.set(id, { resolve, reject });
      this.ws.send(JSON.stringify(payload));
    });
  }
  close() {
    this.ws.close();
  }
}

async function renderCards() {
  const css = fs.readFileSync(STYLES_PATH, "utf8");
  const cards = [];
  for (const theme of ["light", "dark"]) {
    cards.push({ theme, ...buildHero(theme) });
    cards.push({ theme, ...buildInboxWorkbench(theme) });
    cards.push({ theme, ...buildDeskDeepDive(theme) });
    cards.push({ theme, ...buildMobileSpread(theme) });
    cards.push({ theme, ...buildLandingSetup(theme) });
    cards.push({ theme, ...buildArchitecture(theme) });
    cards.push({ theme, ...buildQueuePosture(theme) });
    cards.push({ theme, ...buildStudioAsk(theme) });
    cards.push({ theme, ...buildStackRisk(theme) });
  }

  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), "diffotter-compose-"));
  const { proc, wsUrl } = await launchChrome(tmpDir);
  const cdp = new CDP(wsUrl);
  try {
    for (const card of cards) {
      const htmlPath = path.join(tmpDir, card.name.replace(/\.png$/, ".html"));
      fs.writeFileSync(htmlPath, wrapDoc({ theme: card.theme, css, body: card.body }));
      const { targetId } = await cdp.send("Target.createTarget", { url: "about:blank" });
      const { sessionId } = await cdp.send("Target.attachToTarget", { targetId, flatten: true });
      await cdp.send("Page.enable", {}, sessionId);
      await cdp.send("Runtime.enable", {}, sessionId);
      await cdp.send(
        "Emulation.setDeviceMetricsOverride",
        { width: card.width, height: card.height, deviceScaleFactor: 1, mobile: false },
        sessionId,
      );
      await cdp.send("Page.navigate", { url: `file://${htmlPath}` }, sessionId);
      await new Promise((r) => setTimeout(r, 250));
      await cdp.send(
        "Runtime.evaluate",
        { expression: `document.fonts?.ready?.then(() => true) ?? true`, awaitPromise: true },
        sessionId,
      );
      await new Promise((r) => setTimeout(r, 150));
      const { data } = await cdp.send("Page.captureScreenshot", { format: "png" }, sessionId);
      const outPath = path.join(OUT_DIR, card.name);
      fs.writeFileSync(outPath, Buffer.from(data, "base64"));
      process.stdout.write(`rendered ${card.name} (${card.width}x${card.height})\n`);
      await cdp.send("Target.closeTarget", { targetId });
    }
  } finally {
    cdp.close();
    proc.kill("SIGTERM");
    await new Promise((r) => setTimeout(r, 250));
    fs.rmSync(tmpDir, { recursive: true, force: true });
  }
}

renderCards().catch((err) => {
  console.error(err);
  process.exit(1);
});
