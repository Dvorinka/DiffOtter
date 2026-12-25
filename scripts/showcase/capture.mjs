// Captures live 2x screenshots of DiffOtter's embedded UI via Chrome CDP.
// Uses only Node built-ins (no npm dependencies) and expects the servers to
// already be listening on DEMO_URL and AUTH_URL.
import { spawn } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

const DEMO_URL = process.env.DEMO_URL || "http://127.0.0.1:18088";
const AUTH_URL = process.env.AUTH_URL || "http://127.0.0.1:18089";
const OUT_DIR = process.env.RAW_DIR || path.resolve(".cache/showcase-raw");
const CHROME = process.env.CHROME_BIN || "google-chrome";

fs.mkdirSync(OUT_DIR, { recursive: true });

async function sleep(ms) {
  return new Promise((r) => setTimeout(r, ms));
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
    "--mute-audio",
    "--remote-debugging-port=0",
    `--user-data-dir=${userDataDir}`,
    "about:blank",
  ];
  const proc = spawn(CHROME, args, { stdio: ["ignore", "ignore", "pipe"] });
  return new Promise((resolve, reject) => {
    let stderr = "";
    const timer = setTimeout(() => {
      proc.kill("SIGKILL");
      reject(new Error(`Chrome did not print DevTools URL within 15s:\n${stderr}`));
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
      reject(new Error(`Chrome exited early (${code}):\n${stderr}`));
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

async function openTab(cdp, width, height, deviceScaleFactor, mobile, dark) {
  const { targetId } = await cdp.send("Target.createTarget", { url: "about:blank" });
  const { sessionId } = await cdp.send("Target.attachToTarget", { targetId, flatten: true });
  await cdp.send("Page.enable", {}, sessionId);
  await cdp.send("Runtime.enable", {}, sessionId);
  await cdp.send(
    "Emulation.setDeviceMetricsOverride",
    { width, height, deviceScaleFactor, mobile },
    sessionId,
  );
  await cdp.send(
    "Emulation.setEmulatedMedia",
    {
      features: [
        { name: "prefers-color-scheme", value: dark ? "dark" : "light" },
        { name: "prefers-reduced-motion", value: "reduce" },
      ],
    },
    sessionId,
  );
  await cdp.send(
    "Page.addScriptToEvaluateOnNewDocument",
    {
      source: `
        try {
          localStorage.setItem("diffotter-theme", ${JSON.stringify(dark ? "dark" : "light")});
        } catch {}
      `,
    },
    sessionId,
  );
  return { targetId, sessionId };
}

async function evalJS(cdp, sessionId, expression) {
  const res = await cdp.send(
    "Runtime.evaluate",
    { expression, awaitPromise: true, returnByValue: true },
    sessionId,
  );
  if (res.exceptionDetails) {
    throw new Error(`JS error: ${res.exceptionDetails.text} ${JSON.stringify(res.exceptionDetails.exception || {})}`);
  }
  return res.result?.value;
}

async function waitForSelector(cdp, sessionId, selector, timeoutMs = 12000) {
  const start = Date.now();
  while (Date.now() - start < timeoutMs) {
    const ok = await evalJS(
      cdp,
      sessionId,
      `Boolean(document.querySelector(${JSON.stringify(selector)}))`,
    );
    if (ok) return;
    await sleep(100);
  }
  throw new Error(`Timed out waiting for selector: ${selector}`);
}

async function click(cdp, sessionId, selector) {
  await waitForSelector(cdp, sessionId, selector);
  await evalJS(
    cdp,
    sessionId,
    `(() => {
      const el = document.querySelector(${JSON.stringify(selector)});
      if (!el) throw new Error('missing ' + ${JSON.stringify(selector)});
      el.scrollIntoView({ block: 'center', behavior: 'instant' });
      el.click();
    })()`,
  );
}

async function navigateAndSettle(cdp, sessionId, url, waitSel) {
  await cdp.send("Page.navigate", { url }, sessionId);
  await sleep(300);
  if (waitSel) await waitForSelector(cdp, sessionId, waitSel);
  await evalJS(cdp, sessionId, `document.fonts?.ready?.then(() => true) ?? true`);
  await sleep(350);
}

async function shot(cdp, sessionId, filename, fullPage = false) {
  const params = { format: "png" };
  if (fullPage) {
    const metrics = await cdp.send("Page.getLayoutMetrics", {}, sessionId);
    const w = Math.ceil(metrics.cssContentSize?.width || 1440);
    const h = Math.min(Math.ceil(metrics.cssContentSize?.height || 900), 1800);
    params.clip = { x: 0, y: 0, width: w, height: h, scale: 1 };
    params.captureBeyondViewport = true;
  }
  const { data } = await cdp.send("Page.captureScreenshot", params, sessionId);
  const out = path.join(OUT_DIR, filename);
  fs.writeFileSync(out, Buffer.from(data, "base64"));
  process.stdout.write(`captured ${filename}\n`);
}

async function captureTheme(cdp, theme) {
  const dark = theme === "dark";

  // 1. Desktop 1440x900 @ 2x
  const desk = await openTab(cdp, 1440, 900, 2, false, dark);
  try {
    // Reset display prefs so both light and dark capture identical unified/split views.
    await navigateAndSettle(cdp, desk.sessionId, `${DEMO_URL}/#/inbox`, '[data-testid="revision-row-snap_pr42_head"]');
    await evalJS(cdp, desk.sessionId, `localStorage.removeItem("diffotter:prefs:v1"); localStorage.setItem("diffotter-theme", ${JSON.stringify(theme)}); true`);
    await navigateAndSettle(cdp, desk.sessionId, `${DEMO_URL}/#/inbox`, '[data-testid="revision-row-snap_pr42_head"]');
    await shot(cdp, desk.sessionId, `inbox-${theme}.png`);

    // Review Desk (unified, click first finding card to show evidence clearly)
    await navigateAndSettle(cdp, desk.sessionId, `${DEMO_URL}/#/desk/snap_pr42_head`, '[data-testid="diff-mode-split"]');
    await sleep(300);
    await shot(cdp, desk.sessionId, `desk-unified-${theme}.png`);

    // Change Stack navigator and Explain Change (R30-12)
    await click(cdp, desk.sessionId, '[data-testid="walkthrough-tab-stack"]');
    await waitForSelector(cdp, desk.sessionId, '[data-testid="change-stack-panel"]');
    await sleep(400);
    await shot(cdp, desk.sessionId, `desk-stack-${theme}.png`);

    // Grounded Q&A ask drawer (R30-16)
    await click(cdp, desk.sessionId, '[data-testid="ask-open-btn"]');
    await waitForSelector(cdp, desk.sessionId, '[data-testid="ask-drawer"]');
    await sleep(250);
    await click(cdp, desk.sessionId, '[data-testid="ask-chip-summary"]');
    await waitForSelector(cdp, desk.sessionId, '[data-testid="ask-answer"]');
    await sleep(350);
    await shot(cdp, desk.sessionId, `desk-ask-${theme}.png`);
    await cdp.send("Input.dispatchKeyEvent", { type: "keyDown", key: "Escape", code: "Escape", windowsVirtualKeyCode: 27 }, desk.sessionId);
    await cdp.send("Input.dispatchKeyEvent", { type: "keyUp", key: "Escape", code: "Escape", windowsVirtualKeyCode: 27 }, desk.sessionId);
    await sleep(250);

    // Review Desk (split)
    await click(cdp, desk.sessionId, '[data-testid="diff-mode-split"]');
    await sleep(350);
    await shot(cdp, desk.sessionId, `desk-split-${theme}.png`);

    // Reset split back to unified and capture clean Workbench and Setup BEFORE opening publish preview (avoids stray toast).
    await evalJS(cdp, desk.sessionId, `localStorage.removeItem("diffotter:prefs:v1"); true`);

    // Workbench (Go service preset)
    await navigateAndSettle(cdp, desk.sessionId, `${DEMO_URL}/#/workbench`, '[data-testid="preset-infra"]');
    await sleep(500);
    await shot(cdp, desk.sessionId, `workbench-${theme}.png`);

    // Setup
    await navigateAndSettle(cdp, desk.sessionId, `${DEMO_URL}/#/setup`, '[data-testid="setup-verify"]');
    await sleep(300);
    await shot(cdp, desk.sessionId, `setup-${theme}.png`);

    // Triage and risk queue (R30-19)
    await navigateAndSettle(cdp, desk.sessionId, `${DEMO_URL}/#/queue`, '[data-testid="queue-page"]');
    await waitForSelector(cdp, desk.sessionId, '[data-testid="queue-item"]');
    await sleep(450);
    await shot(cdp, desk.sessionId, `queue-${theme}.png`);

    // Codebase security posture dashboard (R30-13)
    await navigateAndSettle(cdp, desk.sessionId, `${DEMO_URL}/#/posture`, '[data-testid="posture-page"]');
    await waitForSelector(cdp, desk.sessionId, '[data-testid="posture-severity-table"]');
    await sleep(550);
    await shot(cdp, desk.sessionId, `posture-${theme}.png`);

    // Review settings studio (R30-18)
    await navigateAndSettle(cdp, desk.sessionId, `${DEMO_URL}/#/studio`, '[data-testid="studio-page"]');
    await waitForSelector(cdp, desk.sessionId, '[data-testid="studio-effective-table"]');
    await sleep(550);
    await shot(cdp, desk.sessionId, `studio-${theme}.png`);

    // Merge risk and pre-merge checks panel (R30-11)
    await navigateAndSettle(cdp, desk.sessionId, `${DEMO_URL}/#/desk/snap_pr42_head`, '[data-testid="walkthrough-tab-summary"]');
    await click(cdp, desk.sessionId, '[data-testid="walkthrough-tab-summary"]');
    await waitForSelector(cdp, desk.sessionId, '[data-testid="pre-review-panel"]');
    await evalJS(cdp, desk.sessionId, `document.querySelector('[data-testid="pre-review-panel"]').scrollIntoView({ block: 'center', behavior: 'instant' }); true`);
    await sleep(350);
    await shot(cdp, desk.sessionId, `desk-prereview-${theme}.png`);

    // Change Flow tab + Publish preview sheet (exact markdown)
    await navigateAndSettle(cdp, desk.sessionId, `${DEMO_URL}/#/desk/snap_pr42_head`, '[data-testid="walkthrough-tab-flow"]');
    await click(cdp, desk.sessionId, '[data-testid="walkthrough-tab-flow"]');
    await sleep(350);
    await shot(cdp, desk.sessionId, `desk-flow-${theme}.png`);

    await click(cdp, desk.sessionId, '[data-testid="publish-preview-btn"]');
    await sleep(350);
    const hasGen = await evalJS(cdp, desk.sessionId, `Boolean(document.querySelector('[data-testid="generate-preview-btn"]'))`);
    if (hasGen) {
      await click(cdp, desk.sessionId, '[data-testid="generate-preview-btn"]');
      await sleep(500);
    }
    await shot(cdp, desk.sessionId, `publish-preview-${theme}.png`);
  } finally {
    await cdp.send("Target.closeTarget", { targetId: desk.targetId });
  }

  // 1b. Dedicated hero desk capture (1440x760 @ 2x) so nothing important crops inside hero frame
  const heroTab = await openTab(cdp, 1440, 760, 2, false, dark);
  try {
    await navigateAndSettle(cdp, heroTab.sessionId, `${DEMO_URL}/#/desk/snap_pr42_head`, '[data-testid="diff-mode-split"]');
    await evalJS(cdp, heroTab.sessionId, `localStorage.removeItem("diffotter:prefs:v1"); true`);
    await navigateAndSettle(cdp, heroTab.sessionId, `${DEMO_URL}/#/desk/snap_pr42_head`, '[data-testid="diff-mode-split"]');
    await sleep(300);
    await shot(cdp, heroTab.sessionId, `desk-hero-${theme}.png`);
  } finally {
    await cdp.send("Target.closeTarget", { targetId: heroTab.targetId });
  }

  // 2. Landing page (auth-enabled server, 1440x920 @ 2x)
  const land = await openTab(cdp, 1440, 920, 2, false, dark);
  try {
    await navigateAndSettle(cdp, land.sessionId, `${AUTH_URL}/`, 'input[type="password"]');
    await sleep(250);
    await shot(cdp, land.sessionId, `landing-${theme}.png`);
  } finally {
    await cdp.send("Target.closeTarget", { targetId: land.targetId });
  }

  // 3. Mobile 390x844 @ 2x
  const mob = await openTab(cdp, 390, 844, 2, true, dark);
  try {
    await navigateAndSettle(cdp, mob.sessionId, `${DEMO_URL}/#/desk/snap_pr42_head`, '[data-testid="dock-decide"]');
    await sleep(300);
    await shot(cdp, mob.sessionId, `mobile-desk-${theme}.png`);

    await click(cdp, mob.sessionId, '[data-testid="dock-files"]');
    await sleep(350);
    await shot(cdp, mob.sessionId, `mobile-files-${theme}.png`);

    // Close files sheet via Escape, then open Decide deck
    await cdp.send("Input.dispatchKeyEvent", { type: "keyDown", key: "Escape", code: "Escape", windowsVirtualKeyCode: 27 }, mob.sessionId);
    await cdp.send("Input.dispatchKeyEvent", { type: "keyUp", key: "Escape", code: "Escape", windowsVirtualKeyCode: 27 }, mob.sessionId);
    await sleep(300);
    await click(cdp, mob.sessionId, '[data-testid="dock-decide"]');
    await sleep(350);
    await shot(cdp, mob.sessionId, `mobile-deck-${theme}.png`);
  } finally {
    await cdp.send("Target.closeTarget", { targetId: mob.targetId });
  }
}

async function main() {
  const userDataDir = fs.mkdtempSync(path.join(os.tmpdir(), "diffotter-chrome-"));
  const { proc, wsUrl } = await launchChrome(userDataDir);
  const cdp = new CDP(wsUrl);
  try {
    await captureTheme(cdp, "light");
    await captureTheme(cdp, "dark");
  } finally {
    cdp.close();
    proc.kill("SIGTERM");
    await sleep(300);
    fs.rmSync(userDataDir, { recursive: true, force: true });
  }
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
